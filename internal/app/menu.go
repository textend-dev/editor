package app

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/locales"
)

const (
	openFileMenuID = "open-file"
	saveMenuID     = "save"
	saveAsMenuID   = "save-as"
)

// menuShortcut 定义带窗口快捷键的菜单项。空项是 File 菜单的分隔线。
type menuShortcut struct {
	id        string
	label     func() string
	modifiers ui.Modifiers
	key       ui.Key
	run       func(*mygo.Window) error
}

// menuShortcuts 为菜单和窗口快捷键提供同一份命令定义。
func (app *App) menuShortcuts() []menuShortcut {
	return []menuShortcut{
		{"new-file", locales.MenuNewFile, ui.Cmd, ui.KeyN, app.newFile},
		{"new-tab", locales.MenuNewTab, ui.Cmd, ui.KeyT, app.newFile},
		{openFileMenuID, locales.MenuOpenFile, ui.Cmd, ui.KeyO, app.openFile},
		{},
		{saveMenuID, locales.MenuSave, ui.Cmd, ui.KeyS, app.saveActive},
		{saveAsMenuID, locales.MenuSaveAs, ui.Cmd | ui.Shift, ui.KeyS, app.saveActiveAs},
		{},
		{"close-tab", locales.MenuCloseTab, ui.Cmd, ui.KeyW, app.closeActiveTab},
		{"open-settings", locales.MenuSettings, ui.Cmd, ui.KeyComma, app.openSettings},
	}
}

// menu 通过 Badge 显示快捷键，由 handleKeys 统一处理按键。
// 这样原生菜单不会抢先把 Cmd+W 解释为关闭整个窗口。
func (app *App) menu() *mygo.Menu {
	return app.platformMenu(runtime.GOOS == "darwin")
}

// platformMenu 在 macOS 的应用菜单或其他平台的 Preferences 菜单中放置同一组偏好设置。
func (app *App) platformMenu(isMac bool) *mygo.Menu {
	var settings *mygo.MenuItem
	var fileMenu []*mygo.MenuItem

	for _, item := range app.menuShortcuts() {
		if item.run == nil {
			fileMenu = append(fileMenu, mygo.Separator())
			continue
		}
		menuItem := &mygo.MenuItem{
			ID:    item.id,
			Label: item.label(),
			Badge: ui.ShortcutText(item.modifiers, item.key),
			Click: func(_ *mygo.MenuItem, window *mygo.Window) {
				app.closeOverlay()
				_ = item.run(window)
			},
		}
		if item.id == "open-settings" {
			settings = menuItem
			continue
		}
		fileMenu = append(fileMenu, menuItem)

		switch item.id {
		case saveMenuID, saveAsMenuID:
			menuItem.Disabled = !app.isSaveEnabled(item.id)
		case openFileMenuID:
			fileMenu = append(fileMenu, &mygo.MenuItem{Role: mygo.RoleOpenRecent})
		}
	}
	items := []*mygo.MenuItem{
		{Label: locales.MenuFile(), Submenu: fileMenu},
		{Role: mygo.RoleEditMenu},
		{Label: locales.MenuTools(), Submenu: []*mygo.MenuItem{{
			ID: "extensions", Label: locales.MenuExtensions(),
			Click: func(_ *mygo.MenuItem, window *mygo.Window) { _ = app.openExtensions(window) },
		}}},
		{Role: mygo.RoleWindowMenu},
	}
	update := &mygo.MenuItem{
		ID: "check-updates", Label: locales.MenuCheckUpdates(),
		Click: func(_ *mygo.MenuItem, window *mygo.Window) { _ = app.checkForUpdates(window) },
	}
	locale, theme := app.localeMenu(), app.themeMenu()

	if isMac {
		application := &mygo.MenuItem{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout}, update, mygo.Separator(),
			settings, locale, theme, mygo.Separator(),
			{Role: mygo.RoleServices}, mygo.Separator(),
			{Role: mygo.RoleHide}, {Role: mygo.RoleHideOthers}, {Role: mygo.RoleUnhide},
			mygo.Separator(), {Role: mygo.RoleQuit},
		}}
		items = append([]*mygo.MenuItem{application}, items...)
	} else {
		items = append(items,
			&mygo.MenuItem{Label: locales.MenuPreferences(), Submenu: []*mygo.MenuItem{settings, locale, theme}},
			&mygo.MenuItem{Label: locales.MenuHelp(), Submenu: []*mygo.MenuItem{update}},
		)
	}
	return mygo.NewMenu(items)
}

// themeMenu 使用与命令面板相同的本地变体，临时预览不改变勾选项。
func (app *App) themeMenu() *mygo.MenuItem {
	menu := &mygo.MenuItem{ID: "theme", Label: locales.MenuTheme()}
	current := app.themes.ByID(app.committedThemeID())

	for _, variant := range app.themes {
		menu.Submenu = append(menu.Submenu, &mygo.MenuItem{
			ID:      "theme-" + variant.ID,
			Label:   variant.Name,
			Type:    mygo.MenuItemRadio,
			Checked: variant.ID == current.ID,
			Click: func(_ *mygo.MenuItem, window *mygo.Window) {
				app.closeOverlay()
				_ = app.setTheme(window, variant.ID)
				// MyGo 在 Click 前已改变单选项，保存取消或仍在进行时继续勾选原主题。
				app.updateThemeMenu()
			},
		})
	}
	return menu
}

// updateThemeMenu 仅在提交设置后显示新选择，不用重建原生菜单。
func (app *App) updateThemeMenu() {
	if menu := mygo.App.Menu(); menu != nil {
		id := app.themes.ByID(app.committedThemeID()).ID

		if item := menu.ItemByID("theme-" + id); item != nil && !item.IsChecked() {
			item.SetChecked(true)
		}
	}
}

// isSaveEnabled 根据活动文档的权限和可用正文判断能否保存或另存。
func (app *App) isSaveEnabled(id string) bool {
	doc := app.session.activeDoc()

	if id == saveAsMenuID {
		return doc != nil && doc.CanSaveAs()
	}
	return doc != nil && !doc.Editor.ReadOnly
}

// updateSaveMenu 在活动文档或其读取权限变化时刷新保存菜单项。
func (app *App) updateSaveMenu() {
	menu := mygo.App.Menu()

	if menu == nil {
		return
	}
	for _, id := range [...]string{saveMenuID, saveAsMenuID} {
		isEnabled := app.isSaveEnabled(id)

		if item := menu.ItemByID(id); item != nil && item.IsEnabled() != isEnabled {
			item.SetEnabled(isEnabled)
		}
	}
}
