package app

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// createWindow 创建窗口并挂上关闭监听；红叉后 Dock 重开也走这里。
func (app *App) createWindow() {
	mygo.Theme.SetSource(app.theme.Appearance)
	mygo.App.SetMenu(app.menu())
	app.window = mygo.NewWindow(mygo.WindowOptions{
		Title:     "Textend",
		Width:     1000,
		Height:    700,
		MinWidth:  600,
		MinHeight: 400,
		StateKey:  "main",
		Content: ui.View(func() {
			app.View()
			if runtime.GOOS == "darwin" {
				app.watchDockTabs()
			}
		}),
	})
	app.updateTitle()
	app.window.OnClose(func(event *mygo.CloseEvent) {
		app.onWindowClose(event, runtime.GOOS != "darwin")
	})
	app.window.OnClosed(app.onWindowClosed)
	app.window.OnFocus(app.checkActiveFile)
	app.checkActiveFile()
}

// focusWindow 在重复启动或点击 Dock 时聚焦原窗口。仅在窗口已关闭时重建。
func (app *App) focusWindow() {
	if app.window == nil {
		app.createWindow()
	} else {
		app.window.Restore()
	}
	app.window.Focus()
}

// onWindowClosed 清除已关闭的窗口。继续运行时准备从 Dock 重开。
func (app *App) onWindowClosed() {
	app.window = nil
	app.activeContent = ui.Element{}
	if app.isQuitting {
		return
	}
	app.closeOverlay()
	app.isSessionHandled = false
	if app.canHotExitOnWindowClose() && app.session.tabCount() > 0 {
		return
	}
	app.resetDocuments()
	app.ensureTab()
}

// updateTitle 将窗口标题更新为当前活动文件的完整路径；无路径 Untitled
// 文档显示 Textend。
func (app *App) updateTitle() {
	if app.window == nil {
		return
	}
	title := "Textend"
	if doc := app.session.activeDoc(); doc != nil && doc.Path != "" {
		title = doc.Path
	}
	app.window.SetTitle(title)
}
