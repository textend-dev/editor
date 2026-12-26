package app

import (
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/internal/text"
	"github.com/textend-dev/editor/internal/theme"
	"github.com/textend-dev/editor/locales"
)

// restoreStartupSettings 只有用户选择恢复且写入成功时才允许继续启动。
func (app *App) restoreStartupSettings(loadErr error) bool {
	log.Printf("textend: %v", loadErr)
	isRestoreSelected, err := app.dialogs.ShowSettingsError(locales.ErrorLoadSettings(), loadErr, app.settings.CanRestoreDefaults())

	if err != nil {
		log.Printf("textend: show settings error: %v", err)
		return false
	}
	if !isRestoreSelected {
		return false
	}
	if err := app.settings.RestoreDefaults(); err != nil {
		log.Printf("textend: %v", err)
		_, _ = app.dialogs.ShowSettingsError(locales.ErrorRestoreDefaults(), err, false)
		return false
	}
	return true
}

// committedThemeID 返回设置中的主题 ID，命令面板的实时预览不改变它。
func (app *App) committedThemeID() string {
	return app.settings.Current().Theme
}

// applyThemeVariant 在窗口和已打开的编辑器中应用或预览指定主题。
func (app *App) applyThemeVariant(id string) {
	next := app.themes.ByID(id)

	if app.window.theme != next {
		app.applyEditorSettings(app.settings.Current().Editor, next)
	}
}

// applyEditorSettings 同步编辑器选项并发布一次界面更新。
func (app *App) applyEditorSettings(config settings.EditorConfig, variant theme.Variant) {
	if app.window.theme != variant {
		app.window.theme = variant

		if app.window.native != nil {
			mygo.Theme.SetSource(variant.Appearance)
		}
	}
	for _, doc := range app.session.documents() {
		app.configureEditor(doc.Editor, config)
		doc.Editor.Refresh()
	}
	app.invalidateWindow()
}

// configureEditor 为新建和已打开的 editor.State 应用相同的运行设置。
func (app *App) configureEditor(state *editor.State, config settings.EditorConfig) {
	state.Font.Family = config.FontFamily
	state.LineNumbers = lineNumbers(config.LineNumbers)
	state.NoScrollPastEnd = config.NoScrollPastEnd
	state.Theme = app.window.theme.Editor
}

func (app *App) onSettingChanged(previous, current settings.Config) {
	if previous.Editor != current.Editor || previous.Theme != current.Theme {
		app.applyEditorSettings(current.Editor, app.themes.ByID(current.Theme))
	} else {
		app.invalidateWindow()
	}
	if previous.Theme != current.Theme {
		app.updateThemeMenu()
	}
}

// setTheme 菜单和命令面板使用相同的配置编辑和保存流程。
func (app *App) setTheme(window *mygo.Window, id string) error {
	_, err := app.writeSettings(window, []settings.Change{{Path: []string{"theme"}, Value: id}}, locales.ErrorChangeTheme())
	return err
}

// writeSettings 未打开的文件直接写盘。已打开时一次操作只记一条撤销记录，连同手动修改一起保存。
func (app *App) writeSettings(window *mygo.Window, changes []settings.Change, title string) (*text.Document, error) {
	doc := app.session.byPath(app.settings.Path)

	if doc == nil {
		if err := app.settings.Set(changes); err != nil {
			return nil, app.showError(window, title, err)
		}
		return nil, nil
	}
	if doc.Editor.ReadOnly {
		return nil, app.showError(window, title, fmt.Errorf("settings: %s: %w", doc.Path, os.ErrPermission))
	}
	buffer := doc.Editor.Buffer
	source := text.WithLineEndings(buffer)
	replacement, err := app.settings.Edit(source, changes)

	if err != nil {
		return nil, app.showError(window, title, err)
	}
	if replacement.Changes(source) {
		applySettingsEdit(buffer, source, replacement)
		app.invalidateWindow()
	}
	return doc, app.saveDocument(window, doc, "")
}

// applySettingsEdit 将 JSON 的磁盘字节范围转换为缓冲区中以 LF 计的偏移。
func applySettingsEdit(buffer *editor.Buffer, source string, edit settings.TextEdit) {
	start := edit.Start - strings.Count(source[:edit.Start], "\r\n")
	end := edit.End - strings.Count(source[:edit.End], "\r\n")
	buffer.EditWithLineEndings(editor.Edit{Start: start, End: end, Text: edit.Text})
}

// documentTarget 返回文档当前指向的文件，并判断它是否为应用配置。原路径可能在打开后变成软链接。
func (app *App) documentTarget(doc *text.Document) (target string, isSettings bool) {
	target, err := fileio.ResolveTarget(doc.Path)

	if err != nil {
		return "", false
	}
	settingsPath, err := fileio.ResolveTarget(app.settings.Path)
	return target, err == nil && fileio.SameTarget(target, settingsPath)
}

// onDocumentSynced 在文档内容和磁盘确认同步后刷新应用使用的配置。
func (app *App) onDocumentSynced(doc *text.Document) {
	target, isSettings := app.documentTarget(doc)

	if !isSettings {
		if target != "" && app.extensions != nil && len(app.extensions.settings) > 0 {
			app.extensions.reloadSettings(target)
		}
		return
	}
	if err := app.settings.Load(); err != nil {
		log.Printf("textend: %v", err)
	}
}

// lineNumbers 把设置值映射到 MyGo 的行号模式。
func lineNumbers(value string) editor.LineNumbers {
	switch value {
	case "relative":
		return editor.LineNumbersRelative
	case "off":
		return editor.LineNumbersOff
	default:
		return editor.LineNumbersOn
	}
}

// openSettings 作为普通标签页打开或聚焦 settings.json。
func (app *App) openSettings(window *mygo.Window) error {
	if app.session.byPath(app.settings.Path) == nil {
		if err := app.settings.EnsureFile(); err != nil {
			return app.showError(window, locales.ErrorOpenSettings(), err)
		}
	}
	return app.openDocument(window, app.settings.Path, locales.ErrorOpenSettings())
}
