package app

import (
	"strconv"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// dockState 只跟踪文档变更和未保存标记，避免每次输入都重建菜单。
type dockState struct {
	revision uint64
	isDirty  bool
}

// watchDockTabs 让 Dock 菜单与窗口同时生效和销毁。
func (app *App) watchDockTabs() {
	ui.OnCleanup(func() { mygo.App.Dock.SetMenu(nil) })
	ui.Watch(func() dockState {
		state := dockState{revision: app.documentRevision.Get()}

		if doc := app.session.activeDoc(); doc != nil && app.session.tabCount() > 1 {
			doc.Editor.Version()
			state.isDirty = doc.IsDirty()
		}
		return state
	}, func(_, _ dockState) {
		mygo.App.Dock.SetMenu(app.dockMenu())
	})
}

// dockMenu 按侧栏顺序列出可切换的标签。单个标签只保留系统窗口项。
func (app *App) dockMenu() *mygo.Menu {
	tabs := app.session.layout.tabs()

	if len(tabs) < 2 {
		return nil
	}
	active := app.session.layout.current()
	items := make([]*mygo.MenuItem, 0, len(tabs))
	untitledCount := 0

	for _, item := range tabs {
		doc := item.document()
		label := item.content.title()
		var path string

		if doc != nil {
			path = doc.Path
		}

		if doc != nil && doc.Path == "" {
			untitledCount++
			label += " " + strconv.Itoa(untitledCount)
		}
		if doc.IsDirty() {
			label += " *"
		}
		items = append(items, &mygo.MenuItem{
			Label:   label,
			ToolTip: path,
			Type:    mygo.MenuItemRadio,
			Checked: item == active,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				app.closeOverlay()
				app.selectTab(item)
				app.focusWindow()
			},
		})
	}
	return mygo.NewMenu(items)
}
