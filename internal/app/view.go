package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/xueelf/textend/internal/text"
)

// View 挂载标签侧栏、编辑器、状态栏和浮层。
func (app *App) View() {
	window := ui.Current()
	ui.Watch(func() *ui.Theme {
		app.documentRevision.Get()
		return app.theme.UI
	}, func(current, _ *ui.Theme) {
		window.SetTheme(current)
	})
	app.handleKeys()

	row := ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill))
	row.OnFileDrop(func(paths []string) {
		app.openFiles("", paths...)
	})
	row.Children(func() {
		app.tabSidebar()
		app.mainColumn()
	})
}

// mainColumn 保留编辑区布局，并在底部原地切换状态栏和命令输入框。
func (app *App) mainColumn() {
	ui.Column().Style(style.Grow(1), style.Height(style.Fill)).Children(func() {
		ui.Box().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			ui.DynamicOn(func() *text.Document {
				app.documentRevision.Get()
				return app.session.Active()
			}, func(doc *text.Document) {
				if doc != nil {
					app.mountEditor(doc.Editor)
				}
			})
		})
		ui.Show(func() bool { return app.overlaySignal.Get() == overlayPalette }, func() {
			ui.Box().Style(style.Height(statusBarHeight), style.Width(style.Fill))
			app.renderPalette()
		}, app.statusBar)
	})
}

// mountEditor 挂载标签或关闭浮层时聚焦编辑器，保留查找框的焦点和正文滚动位置。
func (app *App) mountEditor(state *editor.State) {
	view := editor.View(state).Style(style.Width(style.Fill), style.Height(style.Fill))
	ui.Watch(app.overlaySignal.Get, func(overlay, _ overlayKind) {
		if overlay == overlayNone && !view.FocusWithin() {
			view.Focus(ui.FocusOptions{PreventScroll: true})
		}
	})
}

// handleKeys 注册窗口级快捷键；浮层打开时暂停普通文件命令。
func (app *App) handleKeys() {
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyP, func() {
		if app.overlaySignal.Peek() == overlayPalette {
			app.closeOverlay()
		} else {
			app.openPalette()
		}
	})
	for _, item := range app.fileMenuItems() {
		if item.run == nil {
			continue
		}
		ui.Shortcut(item.modifiers, item.key, func() {
			if app.overlaySignal.Peek() == overlayNone {
				_ = item.run(nil)
			}
		})
	}
}

// mount 复用文档的编辑器状态和撤销历史。
func (page *textPage) mount() ui.Element {
	return editor.View(page.doc.Editor)
}
