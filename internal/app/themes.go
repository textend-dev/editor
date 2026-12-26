package app

import (
	"log"
	"slices"

	"github.com/egoist/mygo"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/theme"
)

// restoreTheme 在恢复文档和创建窗口前，只从本地读取首屏使用的扩展主题。
func (app *App) restoreTheme() {
	id := app.committedThemeID()

	if app.themes.ByID(id).ID == id {
		return
	}
	for _, status := range app.extensions.statuses.Peek() {
		variant, err := status.ReadTheme(id)

		if err != nil {
			log.Printf("textend: restore theme %q: %v", id, err)
			return
		}
		if variant.ID == id {
			app.themes = append(app.themes, variant)
			app.applyThemeVariant(id)
			return
		}
	}
}

// refreshThemes 用本次入口的实际注册替换首屏记录。主题不可用时仅回退显示，保留设置。
func (app *App) refreshThemes(statuses []extension.Status) {
	next := theme.Builtins()

	for _, status := range statuses {
		next = append(next, status.Themes()...)
	}
	if slices.Equal(app.themes, next) {
		return
	}
	id := app.committedThemeID()

	// 扩展在后台完成加载时，用户可能正在预览另一套主题。
	if preview := app.window.theme.ID; app.window.overlay.Peek() == overlayPalette &&
		preview != app.themes.ByID(id).ID && next.ByID(preview).ID == preview {
		id = preview
	}
	app.themes = next
	app.applyThemeVariant(id)

	if app.window.native != nil {
		mygo.App.SetMenu(app.menu())
	}
}
