package app

import (
	"errors"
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
)

// restoreStartupSettings 只有用户选择恢复且写入成功时才允许继续启动。
func (app *App) restoreStartupSettings(loadErr error) bool {
	log.Printf("textend: %v", loadErr)
	isRestoreSelected, err := app.dialogs.ShowSettingsError("Could Not Load Settings", loadErr, app.settings.CanRestoreDefaults())
	if err != nil {
		log.Printf("textend: show settings error: %v", err)
		return false
	}
	if !isRestoreSelected {
		return false
	}
	if err := app.settings.RestoreDefaults(); err != nil {
		log.Printf("textend: %v", err)
		_, _ = app.dialogs.ShowSettingsError("Could Not Restore Default Settings", err, false)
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
	next := theme.ByID(id)
	if app.window.theme.ID != next.ID {
		app.applyEditorSettings(app.settings.Current().Editor, next)
	}
}

// applyEditorSettings 同步编辑器选项并发布一次界面更新。
func (app *App) applyEditorSettings(config settings.EditorConfig, variant theme.Variant) {
	if app.window.theme.ID != variant.ID {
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
	state.LineNumbers = lineNumbers(config.LineNumbers)
	state.NoScrollPastEnd = config.NoScrollPastEnd
	state.Theme = app.window.theme.Editor
}

// onSettingChanged 应用一次设置提交带来的界面变化。
func (app *App) onSettingChanged(previous, current settings.Config) {
	if previous.Editor != current.Editor || previous.Theme != current.Theme {
		app.applyEditorSettings(current.Editor, theme.ByID(current.Theme))
	} else if previous.Tabs != current.Tabs {
		app.invalidateWindow()
	}
}

// setTheme 在打开的设置标签中先编辑正文，再按普通文件规则保存。
func (app *App) setTheme(window *mygo.Window, id string) error {
	doc := app.session.byPath(app.settings.FilePath())
	if doc == nil {
		if err := app.settings.SetTheme(id); err != nil {
			return app.showError(window, "Could not Change Theme", err)
		}
		return nil
	}
	if doc.Editor.ReadOnly {
		return app.showError(window, "Could not Change Theme", fmt.Errorf("settings: update %q: %w", doc.Path, os.ErrPermission))
	}
	wasDirty := doc.IsDirty()
	buffer := doc.Editor.Buffer
	source := text.WithLineEndings(buffer)
	edit, err := app.settings.ThemeEdit(source, id)
	if err != nil {
		return app.showError(window, "Could not Change Theme", err)
	}
	if edit.Changes(source) {
		applySettingsEdit(buffer, source, edit)
		app.invalidateWindow()
	}
	if wasDirty {
		app.settings.ApplyTheme(id)
		return nil
	}
	_, err = app.saveDocument(window, doc, "")
	return err
}

// applySettingsEdit 将 JSON 的磁盘字节范围转换为缓冲区中以 LF 计的偏移。
func applySettingsEdit(buffer *editor.Buffer, source string, edit settings.TextEdit) {
	start := edit.Start - strings.Count(source[:edit.Start], "\r\n")
	end := edit.End - strings.Count(source[:edit.End], "\r\n")
	buffer.Edit(editor.Edit{Start: start, End: end, Text: edit.Text})
}

// isSettingsFile 按当前软链接目标识别配置文件。
func (app *App) isSettingsFile(doc *text.Document) bool {
	if doc == nil || doc.Path == "" {
		return false
	}
	settingsPath, err := fileio.ResolveTarget(app.settings.FilePath())
	if err != nil {
		return false
	}
	documentPath, err := fileio.ResolveTarget(doc.Path)
	return err == nil && fileio.SameTarget(documentPath, settingsPath)
}

// onDocumentSynced 在文档内容和磁盘确认同步后刷新应用使用的配置。
func (app *App) onDocumentSynced(doc *text.Document) {
	if !app.isSettingsFile(doc) {
		return
	}
	if err := app.settings.Load(); err != nil {
		log.Printf("textend: %v", err)
	}
}

// openSettings 作为普通标签页打开或聚焦 settings.json。
func (app *App) openSettings(window *mygo.Window) error {
	path := app.settings.FilePath()
	if path == "" {
		return app.showError(window, "Could not Open Settings", errors.New("settings: settings.json path is empty"))
	}
	if app.session.byPath(path) == nil {
		if err := app.settings.EnsureFile(); err != nil {
			return app.showError(window, "Could not Open Settings", err)
		}
	}
	return app.openDocument(window, path, "Could not Open Settings")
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
