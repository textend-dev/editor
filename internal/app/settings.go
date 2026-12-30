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
	"github.com/textend-dev/editor/locales"
)

// watchSettings 在没有文本标签时也监听设置。打开后沿用文档的冲突处理。
func (app *App) watchSettings() {
	path, err := fileio.ResolveTarget(app.settings.Path)

	if err == nil {
		err = app.session.watcher.subscribeSettings(path, func() {
			if doc := app.session.byStoredPath(path); doc != nil {
				app.handleDiskChange(doc, doc.Path)
				return
			}
			_ = app.session.files.submit(func() error {
				app.reloadSettings()
				return nil
			})
		}, "")
	}
	if err != nil {
		log.Printf("textend: watch settings: %v", err)
	}
}

// resolveSettingsError 只有用户确认回退后才覆盖文件，启动时没有可用原文则恢复默认设置。
func (app *App) resolveSettingsError(loadErr error) bool {
	for loadErr != nil {
		options := mygo.MessageOptions{
			Parent: app.window.native, Type: mygo.MessageWarning, Title: "Textend", Message: locales.ErrorLoadSettings(),
			Detail: loadErr.Error(), Buttons: []string{locales.DialogQuit()},
		}
		_, invalid := errors.AsType[settings.ValidationError](loadErr)

		if invalid {
			action, warning := locales.DialogRestoreDefaults(), locales.DialogRestoreDefaultsWarning()

			if app.settings.HasLastValid() {
				action, warning = locales.DialogRevert(), locales.DialogRevertSettings()
			}
			options.Message = locales.ErrorInvalidSettings()
			options.Detail += "\n\n" + warning
			options.Buttons = []string{action, locales.DialogQuit()}
			options.DefaultButton = -1
			options.CancelButton = 1
			options.DestructiveButtons = []int{0}
		}
		result, err := app.dialogs.Confirm(options)

		if err != nil {
			log.Printf("textend: show settings error: %v", err)
			return false
		}
		if !invalid || result.Button != 0 {
			return false
		}
		loadErr = app.settings.Revert()

		if errors.Is(loadErr, fileio.ErrTargetChanged) {
			// 确认期间外部可能已修正文件。
			loadErr = app.settings.Load()
		} else if loadErr != nil {
			app.showError(nil, locales.ErrorRevertSettings(), loadErr)
			return false
		}
	}
	return true
}

func (app *App) reloadSettings() {
	if app.isResolvingSettings || app.isQuitting {
		return
	}
	app.hasPendingSettingsError = false

	if err := app.settings.Load(); err != nil {
		app.handleSettingsError(err)
	}
}

func (app *App) handleSettingsError(err error) {
	if !app.window.hasFocus() {
		app.hasPendingSettingsError = true
		return
	}
	app.isResolvingSettings = true

	if !app.resolveSettingsError(err) {
		mygo.App.Quit()
		return
	}
	defer func() { app.isResolvingSettings = false }()

	if doc := app.session.byPath(app.settings.Path); doc != nil {
		content, err := text.Read(doc.Path, "")

		if err != nil {
			app.showError(nil, locales.ErrorLoadSettings(), err)
			return
		}
		// 用户可能在后台保存期间继续输入，只更新这份草稿的磁盘基线。
		choice := diskChangeReload

		if doc.IsDirty() {
			choice = diskChangeKeepChanges
		}
		doc.Encoding, doc.BOM = content.Encoding, content.BOM
		app.acceptDiskChange(doc, content.Text, content.Stamp, choice)
	}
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
	if app.extensions != nil {
		app.extensions.loader.SetAppSettings(current)
	}
	if previous.Editor != current.Editor || previous.Theme != current.Theme {
		app.applyEditorSettings(current.Editor, app.displayTheme())
	} else {
		app.invalidateWindow()
	}
	if previous.Theme != current.Theme {
		app.updateThemeMenu()
	}
}

// setTheme 菜单和命令面板与可视化设置使用相同的配置编辑和保存流程。
func (app *App) setTheme(window *mygo.Window, id string) error {
	_, err := app.writeSettings(window, nil, []settings.Change{{Path: []string{"theme"}, Value: id}}, locales.ErrorChangeTheme())
	return err
}

// writeSettings 未打开的文件直接写盘。已打开时一次操作只记一条撤销记录，连同手动修改一起保存。
func (app *App) writeSettings(window *mygo.Window, config *extensionSettings, changes []settings.Change, title string) (*text.Document, error) {
	path := app.settings.Path
	edit := app.settings.Edit

	if config != nil {
		path = config.path
		edit = settings.Edit
	}
	doc := app.session.byPath(path)

	if doc == nil {
		var err error

		if config == nil {
			err = app.settings.Set(changes)

			if _, invalid := errors.AsType[settings.ValidationError](err); invalid {
				app.handleSettingsError(err)
				return nil, err
			}
		} else {
			err = settings.Write(path, changes)

			if err == nil {
				config.documentPath = ""
				config.reload(app.extensions)
			}
		}
		if err != nil {
			return nil, app.showError(window, title, err)
		}
		return nil, nil
	}
	if doc.Editor.ReadOnly {
		return nil, app.showError(window, title, fmt.Errorf("settings: %s: %w", doc.Path, os.ErrPermission))
	}
	buffer := doc.Editor.Buffer
	source := text.WithLineEndings(buffer)
	replacement, err := edit(source, changes)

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

	if isSettings {
		app.reloadSettings()
	} else {
		app.extensions.bindSettings(doc, target, true)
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
