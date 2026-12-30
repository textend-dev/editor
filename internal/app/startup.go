// Package app 管理 Textend 的窗口、会话和扩展。
package app

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/textend-dev/editor/internal/hotexit"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/internal/theme"
	"github.com/textend-dev/editor/locales"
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
	overlayLanguage
	overlayServers
)

// App 组装进程服务，窗口关闭后会话和扩展仍可继续运行。
type App struct {
	session                 *session
	window                  *window
	settings                *settings.Service
	hasPendingSettingsError bool
	isResolvingSettings     bool
	themes                  theme.List
	restoredThemeID         string
	dialogs                 dialogs
	sessionStore            *hotexit.Store
	isSessionHandled        bool
	isQuitting              bool
	extensions              *extensionHost
	isCheckingUpdates       bool
	updateWindow            *mygo.Window
	addRecentDocument       func(string) error
}

// New 创建进程服务，窗口控件在 Run 中挂载。
func New() *App {
	themes := theme.Builtins()
	app := &App{
		dialogs:           nativeDialogs{},
		addRecentDocument: mygo.App.AddRecentDocument,
		settings:          settings.New(theme.DefaultID),
		themes:            themes,
		window:            newWindow(themes.ByID(theme.DefaultID)),
	}
	app.session = &session{loadDocument: app.loadDocument, watcher: newFileWatcher(app.handleDiskChange)}
	app.session.services.Dispatch = mygo.App.WhenReady
	app.session.services.Changed = app.invalidateWindow
	app.session.services.Definition = app.goToDefinition
	app.session.services.IsVisible = app.session.isEditorVisible
	app.session.changed = func() {
		app.updateTitle()
		app.invalidateWindow()
		app.updateSaveMenu()
		app.checkActiveFile()
	}
	app.settings.OnChange = app.onSettingChanged
	return app
}

// Run 创建窗口并运行应用。
func (app *App) Run() error {
	// 先取得单实例锁，避免两个进程同时恢复和覆盖同一份会话。
	// MyGo 创建私有目录或打开锁文件失败时仍会启动，且未向应用暴露失败状态。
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

// setDataDir 在同一用户数据目录下分别定位配置和会话。
func (app *App) setDataDir(dir string) {
	app.settings.Path = filepath.Join(dir, "config", "settings.json")
	app.sessionStore = hotexit.NewStore(filepath.Join(dir, "session"))
}

// onReady 恢复设置、扩展和会话，再处理启动时传入的文件。
func (app *App) onReady() {
	app.session.files.dispatch = mygo.RunOnMain
	dataDir, settingsErr := mygo.App.Path(mygo.PathUserData)

	app.initExtensions(dataDir)

	if settingsErr != nil {
		settingsErr = fmt.Errorf("settings: locate settings.json: %w", settingsErr)
	} else {
		app.setDataDir(dataDir)
		app.watchSettings()
		settingsErr = app.settings.Load()
	}
	if !app.resolveSettingsError(settingsErr) {
		mygo.App.Quit()
		return
	}
	if app.extensions != nil {
		app.restoreTheme()
		mygo.App.OnQuit(app.extensions.stop)
		app.extensions.start()
	}

	mygo.App.OnLocaleChanged(func(string) {
		mygo.App.SetMenu(app.menu())
		app.updateTitle()
		app.invalidateWindow()
	})
	mygo.App.OnBeforeQuit(app.onBeforeQuit)
	mygo.App.OnQuit(func() {
		app.session.releaseServers()
		app.session.watcher.stopSettings()
		app.session.watcher.close()
		app.session.services.Wait()
	})
	mygo.App.OnQuitCanceled(func() {
		app.isSessionHandled = false
		app.isQuitting = false

		if app.isResolvingSettings {
			app.isResolvingSettings = false
			app.reloadSettings()
		}
	})
	restored, restoreErr := app.restoreSession()

	if restoreErr != nil {
		log.Printf("textend: %v", restoreErr)
		app.session.reset()
	}
	if !restored {
		app.ensureTab()
	}
	app.createWindow()

	if restoreErr != nil {
		_ = app.showError(app.window.native, locales.ErrorRestoreSession(),
			fmt.Errorf("%w\n\n%s", restoreErr, locales.DialogSessionKept()))
	}
	if runtime.GOOS == "darwin" {
		mygo.App.OnSecondInstance(func([]string, string) { app.focusWindow() })
		mygo.App.OnActivate(func(hasVisibleWindows bool) {
			if !hasVisibleWindows || app.window.native == nil {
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

func (app *App) ensureTab() {
	if app.session.tabCount() == 0 {
		app.session.openUntitled()
	}
}
