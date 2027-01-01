package app

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/theme"
)

// window 持有一次窗口生命周期内的控件、预览和焦点。
type window struct {
	native           *mygo.Window
	activeContent    *ui.Element
	sidebar          *tabBar
	theme            theme.Variant
	previewThemeID   func() string
	revision         *ui.Signal[uint64]
	overlay          *ui.Signal[overlayKind]
	hasFocus         func() bool
	isFileDialogOpen bool
	hasSavedSession  bool
}

// newWindow 为每次挂载准备独立的窗口状态。
func newWindow(variant theme.Variant) *window {
	state := &window{theme: variant, revision: ui.NewSignal(uint64(0)), overlay: ui.NewSignal(overlayNone)}
	state.hasFocus = func() bool { return state.native != nil && state.native.IsFocused() }
	return state
}

// createWindow 创建窗口并挂上关闭监听；红叉后 Dock 重开也走这里。
func (app *App) createWindow() {
	mygo.Theme.SetSource(app.window.theme.Appearance)
	mygo.App.SetMenu(app.menu())
	app.window.native = mygo.NewWindow(mygo.WindowOptions{
		Title:     "Textend",
		Width:     1000,
		Height:    700,
		MinWidth:  600,
		MinHeight: 400,
		StateKey:  "main",
		Content: ui.View(func() {
			app.View()

			if runtime.GOOS == "darwin" {
				app.watchDockTabs(mygo.App.Dock.SetMenu)
			}
		}),
	})
	app.updateTitle()
	app.window.native.OnClose(func(event *mygo.CloseEvent) {
		app.onWindowClose(event, runtime.GOOS != "darwin")
	})
	app.window.native.OnClosed(app.onWindowClosed)
	app.window.native.OnFocus(app.checkActiveFile)
	app.checkActiveFile()
}

// focusWindow 在重复启动或点击 Dock 时聚焦原窗口。仅在窗口已关闭时重建。
func (app *App) focusWindow() {
	if app.window.native == nil {
		app.createWindow()
	} else {
		app.window.native.Restore()
	}
	app.window.native.Focus()
}

// onWindowClosed 清除已关闭的窗口。继续运行时准备从 Dock 重开。
func (app *App) onWindowClosed() {
	app.window.native = nil

	if app.isQuitting {
		return
	}
	hasSavedSession := app.window.hasSavedSession
	app.window = newWindow(app.themes.ByID(app.committedThemeID()))
	app.isSessionHandled = false

	if hasSavedSession && app.session.tabCount() > 0 {
		app.applyEditorSettings(app.settings.Current().Editor, app.window.theme)
		return
	}
	app.session.reset()
	app.ensureTab()
}

// updateTitle 使用文档完整路径或界面页标题，未命名文档显示 Textend。
func (app *App) updateTitle() {
	if app.window.native == nil {
		return
	}
	title := "Textend"

	if doc := app.session.activeDoc(); doc != nil && doc.Path != "" {
		title = doc.Path
	} else if item := app.session.layout.current(); item != nil && doc == nil {
		title = item.content.title()
	}
	app.window.native.SetTitle(title)
}
