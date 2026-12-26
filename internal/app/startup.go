// Package app 是 textend 的应用控制器与原生 UI 宿主。
package app

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/hotexit"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/internal/text"
	"github.com/textend-dev/editor/internal/theme"
)

// defaultTabSize 是编辑器的缩进列数，与状态栏的 Spaces 显示一致。
const defaultTabSize = 2

// overlayKind 表示当前打开的窗口级浮层。
type overlayKind uint8

const (
	overlayNone overlayKind = iota
	overlayPalette
	overlayEOL
	overlayEncoding
)

// App 持有窗口所需的服务、主题和界面状态。
type App struct {
	extensions    *extensionHost
	session       *session
	activeContent ui.Element
	settings      *settings.Service
	theme         theme.Variant
	window        *mygo.Window
	dialogs       dialogs

	sessionStore     *hotexit.Store
	isSessionHandled bool
	isQuitting       bool

	isCheckingUpdates bool
	updateWindow      *mygo.Window

	documentRevision *ui.Signal[uint64]
	overlaySignal    *ui.Signal[overlayKind]

	watchers          map[*text.Document]*watchEntry
	directoryWatches  map[string]*directoryWatch
	watchFile         watchFunc
	readFile          func(string) ([]byte, error)
	addRecentDocument func(string) error

	windowHasFocus   func() bool
	isFileDialogOpen bool
}

// New 构造应用服务并完成初始配置。窗口由 Run 创建。
func New() *App {
	app := &App{
		dialogs:           nativeDialogs{},
		addRecentDocument: mygo.App.AddRecentDocument,
		theme:             theme.ByID(theme.DefaultID),
		documentRevision:  ui.NewSignal(uint64(0)),
		overlaySignal:     ui.NewSignal(overlayNone),
		watchers:          make(map[*text.Document]*watchEntry),
		directoryWatches:  make(map[string]*directoryWatch),
		readFile:          os.ReadFile,
		settings:          settings.New(theme.DefaultID, theme.IDs()),
	}
	app.windowHasFocus = func() bool { return app.window != nil && app.window.IsFocused() }

	app.session = &session{newEditor: app.newEditor}
	app.session.changed = func() {
		app.updateTitle()
		app.invalidateWindow()
		app.updateSaveMenu()
		app.checkActiveFile()
	}
	app.settings.OnChange(app.onSettingChanged)
	return app
}

// Run 创建窗口并运行应用。
func (app *App) Run() error {
	// 先取得单实例锁，避免两个进程同时恢复和覆盖同一份会话。
	// MyGo 无法创建私有目录或打开锁文件时仍会启动。等上游公开失败状态后再区分处理。
	// https://github.com/egoist/mygo/blob/beea32641a893b65b0b4091575ce8a3039fbfae2/single_instance.go#L103-L134
	if !mygo.App.RequestSingleInstanceLock() {
		return nil
	}
	if runtime.GOOS == "darwin" {
		// 关闭最后一个窗口后保留进程，便于从 Dock 重新打开。
		mygo.App.OnWindowAllClosed(func() {})
		// Finder 可能在启动完成前送达文件，等会话恢复后再打开。
		mygo.App.OnOpenFile(func(path string) {
			mygo.App.WhenReady(func() {
				app.focusWindow()
				app.openFiles("", path)
			})
		})
	}
	// 先在 OnReady 中建好窗口，再接收启动期间通过 WhenReady 排队的文件。
	mygo.App.OnReady(app.onReady)
	return mygo.App.Run()
}

// onReady 恢复设置和会话，再处理启动时传入的文件。
func (app *App) onReady() {
	dataDir, settingsErr := mygo.App.Path(mygo.PathUserData)
	app.initExtensions(dataDir)

	if settingsErr != nil {
		settingsErr = fmt.Errorf("settings: locate settings.json: %w", settingsErr)
	} else {
		app.settings.SetPath(filepath.Join(dataDir, "settings.json"))
		settingsErr = app.settings.Load()
	}
	if settingsErr != nil && !app.restoreStartupSettings(settingsErr) {
		mygo.App.Quit()
		return
	}

	if app.extensions != nil {
		mygo.App.OnQuit(app.extensions.start())
	}
	mygo.App.OnBeforeQuit(app.onBeforeQuit)
	mygo.App.OnQuitCanceled(func() {
		app.isSessionHandled = false
		app.isQuitting = false
	})
	app.sessionStore = hotexit.NewStore(filepath.Join(dataDir, "session"))
	restored, restoreErr := app.restoreSession()
	if restoreErr != nil {
		log.Printf("textend: %v", restoreErr)
		app.resetDocuments()
	}
	if !restored {
		app.ensureTab()
	}
	app.createWindow()
	if restoreErr != nil {
		_ = app.showError(app.window, "Could not Restore Session",
			fmt.Errorf("%w\n\nThe previous session was kept. Save any new changes before quitting.", restoreErr))
	}
	if runtime.GOOS == "darwin" {
		mygo.App.OnSecondInstance(func([]string, string) { app.focusWindow() })
		mygo.App.OnActivate(func(hasVisibleWindows bool) {
			if !hasVisibleWindows || app.window == nil {
				app.focusWindow()
			}
		})
		return
	}
	app.listenForFileOpens()
}

// listenForFileOpens 在 Windows 和 Linux 上区分最近文件菜单和启动参数。
// MyGo 会把启动参数中已关联的文件再发给 OnOpenFile。按原参数顺序只打开一次，
// 避免混合打开 .txt 和无扩展名文件时改变活动标签。
func (app *App) listenForFileOpens() {
	isOpeningArgs := false
	openArgs := func(args []string, workingDir string) {
		if len(args) == 0 {
			return
		}
		isOpeningArgs = true
		mygo.App.WhenReady(func() {
			isOpeningArgs = false
			app.openFiles(workingDir, args...)
		})
	}
	mygo.App.OnOpenFile(func(path string) {
		if !isOpeningArgs {
			app.openFiles("", path)
		}
	})
	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		app.focusWindow()
		openArgs(args, workingDir)
	})
	// 首次启动的文件事件在 OnReady 返回后入队。
	mygo.App.WhenReady(func() { openArgs(os.Args[1:], "") })
}

// newEditor 创建编辑器状态，文档服务负责关联缓冲区。
func (app *App) newEditor() *editor.State {
	state := &editor.State{
		NoIndentGuides: true,
		NoFolding:      true,
		// 光标可以贴边，末尾回车时不额外留白。是否允许继续滚动由设置决定。
		ScrollMargin: -1,
		TabSize:      defaultTabSize,
		Label:        "Textend editor",
	}
	app.configureEditor(state, app.settings.Current().Editor)
	return state
}

// resetDocuments 结束现有文件监听，再清空标签。
func (app *App) resetDocuments() {
	app.unwatchAllDocuments()
	app.session.reset()
}

// ensureTab 在没有标签时打开一个空白文档。
func (app *App) ensureTab() {
	if app.session.tabCount() == 0 {
		app.session.openUntitled()
	}
}
