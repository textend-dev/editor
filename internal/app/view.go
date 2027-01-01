package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/locales"
)

const controlHeight = 30

// View 挂载标签侧栏、编辑器、状态栏和浮层。
func (app *App) View() {
	window := ui.Current()
	ui.Watch(func() *ui.Theme {
		app.window.revision.Get()
		return app.window.theme.UI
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
			ui.DynamicOn(func() pane {
				app.window.revision.Get()
				return app.session.layout.visible()
			}, func(root pane) { app.mountPane(root) })
		})
		ui.Show(func() bool { return app.window.overlay.Get() == overlayPalette }, func() {
			ui.Box().Style(style.Height(controlHeight), style.Width(style.Fill))
			app.renderPalette()
		}, app.statusBar)
	})
}

// mountPane 挂载可见区域，向上返回最小尺寸，避免外层分隔线拖动时遮住内层区域。
func (app *App) mountPane(root pane) ui.Size {
	if root.tab != nil {
		app.mountTab(root.tab)
		// MyGo Split 的叶子至少占 40px，分隔线默认占 1px。
		return ui.Size{Width: 40, Height: 40}
	}
	branch := root.split

	if branch == nil {
		return ui.Size{}
	}
	mount := ui.SplitPercent

	if branch.isVertical {
		mount = ui.SplitVerticalPercent
	}
	percent := ui.NewSignal(branch.firstPercent)
	var first, second ui.Size
	divider := mount(percent,
		func() { first = app.mountPane(branch.first) },
		func() { second = app.mountPane(branch.second) },
	)
	divider.Reset(50).Style(style.Width(style.Fill), style.Height(style.Fill)).
		OnChange(func() { branch.firstPercent = percent.Peek() })

	if branch.isVertical {
		divider.Limits(ui.SplitLimits{FirstMin: first.Height, SecondMin: second.Height})
		return ui.Size{Width: max(first.Width, second.Width), Height: first.Height + 1 + second.Height}
	}
	divider.Limits(ui.SplitLimits{FirstMin: first.Width, SecondMin: second.Width})
	return ui.Size{Width: first.Width + 1 + second.Width, Height: max(first.Height, second.Height)}
}

// mount 复用文档的编辑器状态和撤销历史。
func (page *textPage) mount() ui.Element {
	page.binding.ResumeDiagnostics()
	return editor.View(page.doc.Editor).Label(locales.EditorLabel).OnFocus(func(isFocused bool) {
		if !isFocused {
			page.binding.CancelCompletion()
		}
	})
}

// mountTab 双向同步当前标签和键盘焦点。文本和界面共用同一套聚焦与拖放规则。
func (app *App) mountTab(target *tab) {
	// 界面语言变化时只重挂本页。激活监听留在外层，让 MyGo 恢复页内输入框的焦点。
	var area ui.Element
	ui.Dynamic(func() {
		area = target.content.mount().Style(style.Width(style.Fill), style.Height(style.Fill))
		app.paneDrop(area, target)
		ui.Watch(area.FocusWithin, func(isFocused, _ bool) {
			if isFocused {
				app.session.focus(target)
			}
		})
	})
	ui.Watch(func() bool {
		app.window.revision.Get()
		return app.session.layout.current() == target && app.window.overlay.Get() == overlayNone
	}, func(isActive, _ bool) {
		if isActive {
			app.window.activeContent = &area

			// 在搜索结果中关闭当前标签时，下一页接替显示，输入仍留在搜索框。
			if !app.window.sidebar.isSearchFocused.Peek() {
				app.window.focusContent()
			}
		}
	})
}

// focusContent 将焦点交还页面，保留页面内查找框等控件已有的焦点。
func (window *window) focusContent() {
	if window.activeContent != nil && !window.activeContent.FocusWithin() {
		window.activeContent.Focus(ui.FocusOptions{PreventScroll: true})
	}
}

// selectTab 再次选择当前标签时，从分隔线取回键盘焦点，无需重新挂载。
func (app *App) selectTab(item *tab) {
	if app.session.layout.current() == item {
		app.window.focusContent()
		return
	}
	app.session.focus(item)
}

// handleKeys 注册窗口级快捷键；浮层打开时暂停普通文件命令。
func (app *App) handleKeys() {
	window := ui.Current()
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyP, func() {
		if window.PopoverMenuOpen() {
			return
		}
		if app.window.overlay.Peek() == overlayPalette {
			app.closeOverlay()
		} else {
			app.openPalette()
		}
	})
	for _, item := range app.menuShortcuts() {
		if item.run == nil {
			continue
		}
		ui.Shortcut(item.modifiers, item.key, func() {
			if !window.PopoverMenuOpen() && app.window.overlay.Peek() == overlayNone {
				_ = item.run(nil)
			}
		})
	}
}
