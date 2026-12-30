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
			app.restoredThemeID = id
			app.themes = append(app.themes, variant)
			app.applyThemeVariant(id)
			return
		}
	}
}

// refreshThemes 用本次入口的实际注册替换首屏记录。主题不可用时仅回退显示，保留设置。
func (app *App) refreshThemes(statuses []extension.Status) {
	next := theme.Builtins()
	id := app.restoredThemeID
	isPending := false

	for _, status := range statuses {
		next = append(next, status.Themes()...)

		if id != "" && status.HasPendingTheme(id) {
			isPending = true
		}
	}
	// 其他扩展也可以先注册同一 ID。交接后不再恢复旧配色。
	if isPending && next.ByID(id).ID != id {
		next = append(next, app.themes.ByID(id))
	} else {
		app.restoredThemeID = ""
	}
	if slices.Equal(app.themes, next) {
		return
	}
	app.themes = next
	current := app.displayTheme()

	// 预览配色不变时，命令说明仍需反映设置中的主题已恢复或失效。
	if app.window.theme == current {
		app.invalidateWindow()
	} else {
		app.applyEditorSettings(app.settings.Current().Editor, current)
	}
	if app.window.native != nil {
		mygo.App.SetMenu(app.menu())
	}
}

func (app *App) displayTheme() theme.Variant {
	if preview := app.window.previewThemeID; preview != nil {
		id := preview()

		if variant := app.themes.ByID(id); variant.ID == id {
			return variant
		}
	}
	return app.themes.ByID(app.committedThemeID())
}
