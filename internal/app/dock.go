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
		if doc := app.session.Active(); doc != nil && app.session.Count() > 1 {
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
	documents := app.session.Documents()
	if len(documents) < 2 {
		return nil
	}
	active := app.session.Active()
	items := make([]*mygo.MenuItem, 0, len(documents))
	untitledCount := 0
	for _, doc := range documents {
		label := doc.DisplayName
		if doc.Path == "" {
			untitledCount++
			label += " " + strconv.Itoa(untitledCount)
		}
		if doc.IsDirty() {
			label += " *"
		}
		items = append(items, &mygo.MenuItem{
			Label:   label,
			ToolTip: doc.Path,
			Type:    mygo.MenuItemRadio,
			Checked: doc == active,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				app.closeOverlay()
				app.session.Activate(doc)
				app.focusWindow()
			},
		})
	}
	return mygo.NewMenu(items)
}
