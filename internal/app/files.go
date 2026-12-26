package app

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/textend-dev/editor/internal/text"
)

// applyLineEnding 在行尾转换后刷新状态栏和标签。
func (app *App) applyLineEnding(doc *text.Document, ending string) {
	if doc != nil && doc.ConvertLineEndings(ending) {
		app.invalidateWindow()
	}
}

// applyEncoding 对当前活动文档应用编码（重开、预设或另存）。
func (app *App) applyEncoding(window *mygo.Window, isSave bool, encodingID string) error {
	doc := app.session.activeDoc()

	if doc == nil || doc.Editor.ReadOnly {
		return nil
	}
	if isSave {
		_, err := app.saveDocument(window, doc, encodingID)
		return err
	}
	if doc.Path == "" {
		if info, ok := text.FindEncoding(encodingID); ok {
			doc.SetEncodingPreset(info)
		}
		return nil
	}
	if err := doc.ReopenWithEncoding(encodingID); err != nil {
		return app.showError(window, "Could not Reopen with Encoding", err)
	}
	app.session.notify()
	return nil
}

// openFile 显示原生 Open 对话框并打开选中的文件。
func (app *App) openFile(window *mygo.Window) error {
	path, err := app.dialogs.Open(app.parentWindow(window))

	if err != nil {
		return app.showError(window, "Could not Open", err)
	}
	if path == "" {
		return nil
	}
	return app.openDocument(window, path, "Could not Open")
}

// openFiles 按顺序打开系统或拖放传入的文件。单个文件失败时提示错误，继续处理其余文件。
func (app *App) openFiles(workingDir string, args ...string) {
	if len(args) == 0 {
		return
	}
	app.closeOverlay()

	for _, arg := range args {
		path, err := resolveFilePath(arg, workingDir)

		if err != nil {
			_ = app.showError(app.window, "Could not Open", err)
			continue
		}
		_ = app.openDocument(app.window, path, "Could not Open")
	}
}

// resolveFilePath 解析 Linux 桌面入口传入的文件 URL，相对路径以发起进程的目录为准。
func resolveFilePath(arg, workingDir string) (string, error) {
	if strings.HasPrefix(arg, "file://") {
		data, err := transfer.URLData(arg)

		if err != nil {
			return "", err
		}
		paths, err := data.Files()

		if err != nil || len(paths) != 1 {
			return "", fmt.Errorf("invalid local file URL: %q", arg)
		}
		return paths[0], nil
	}
	if workingDir != "" && !filepath.IsAbs(arg) {
		return filepath.Join(workingDir, arg), nil
	}
	return arg, nil
}

// openDocument 打开或聚焦一个路径，并统一注册文件监听。
func (app *App) openDocument(window *mygo.Window, path, errorTitle string) error {
	doc, err := app.session.open(path)

	if err != nil {
		return app.showError(window, errorTitle, err)
	}
	// 启动监听期间可能收到下一次打开请求，先记录当前文件以保留打开顺序。
	app.recordRecent(doc)
	app.watchDocument(doc)
	return nil
}

// recordRecent 只记录用户主动打开或另存的文件。历史写入失败不影响文件操作。
func (app *App) recordRecent(doc *text.Document) {
	if app.isSettingsFile(doc) {
		return
	}
	if err := app.addRecentDocument(doc.Path); err != nil {
		log.Printf("textend: record recent document: %v", err)
	}
}

// saveActive 保存当前文档。
func (app *App) saveActive(window *mygo.Window) error {
	doc := app.session.activeDoc()

	if doc == nil || doc.Editor.ReadOnly {
		return nil
	}
	_, err := app.saveDocument(window, doc, "")
	return err
}

// saveActiveAs 为当前文档选择保存路径。
func (app *App) saveActiveAs(window *mygo.Window) error {
	doc := app.session.activeDoc()

	if doc == nil {
		return nil
	}
	_, err := app.saveDocumentAs(window, doc, "")
	return err
}

// saveDocument 保存文档，encodingID 为空时保留当前编码。
func (app *App) saveDocument(window *mygo.Window, doc *text.Document, encodingID string) (bool, error) {
	if doc.Path == "" || doc.Editor.ReadOnly {
		return app.saveDocumentAs(window, doc, encodingID)
	}
	return app.saveOriginal(window, doc, encodingID, "")
}

// saveOriginal 核对原路径的磁盘版本。saveAsPath 是已在系统另存窗口确认的目标。
func (app *App) saveOriginal(window *mygo.Window, doc *text.Document, encodingID, saveAsPath string) (bool, error) {
	title := "Could not Save"

	if encodingID != "" && saveAsPath == "" {
		title = "Could not Save with Encoding"
	}
	path := doc.Path
	version, err := app.readDiskVersion(path, doc.Encoding)

	switch {
	case saveAsPath != "" && (isDiskFileMissing(err) || errors.Is(err, os.ErrPermission)):
		// 系统另存窗口已确认目标，沿用缺失文件重建或权限受限文件替换规则。
		return app.writeSaveAs(window, doc, saveAsPath, encodingID)
	case isDiskFileMissing(err):
		return app.saveDocumentAs(window, doc, encodingID)
	case errors.Is(err, os.ErrPermission):
		err = fmt.Errorf("%w: %w", text.ErrFileAccessDenied, err)
	}
	if err != nil {
		return app.finishSave(window, doc, title, err)
	}
	result, err := app.reconcileDiskChange(window, doc, path, version)

	if err != nil || result == diskCheckStopSave {
		// Keep Changes 先接受新的基线，用户再次保存时才写回草稿。
		return false, err
	}
	if result == diskCheckSynced && encodingID == "" {
		app.watchDocument(doc)
		return true, nil
	}
	if saveAsPath != "" {
		return app.writeSaveAs(window, doc, saveAsPath, encodingID)
	}
	return app.finishSave(window, doc, title, app.session.save(doc, encodingID))
}

// saveDocumentAs 用原生对话框选择路径。encodingID 为空时沿用当前编码。
func (app *App) saveDocumentAs(window *mygo.Window, doc *text.Document, encodingID string) (bool, error) {
	if !doc.CanSaveAs() {
		return false, nil
	}
	app.session.activate(doc)
	defaultPath := doc.Path

	if defaultPath == "" {
		defaultPath = "Untitled.txt"

		if home, err := os.UserHomeDir(); err == nil {
			defaultPath = filepath.Join(home, defaultPath)
		}
	}
	path, err := app.dialogs.Save(app.parentWindow(window), defaultPath)

	if err != nil {
		return app.finishSave(window, doc, "Could not Save", err)
	}
	if path == "" || !app.session.contains(doc) {
		return false, nil
	}
	if app.session.byPath(path) == doc {
		return app.saveOriginal(window, doc, encodingID, path)
	}
	return app.writeSaveAs(window, doc, path, encodingID)
}

// writeSaveAs 写入已确认的目标，或聚焦已打开该目标的标签。
func (app *App) writeSaveAs(window *mygo.Window, doc *text.Document, path, encodingID string) (bool, error) {
	_, isAlreadyOpen, err := app.session.saveAs(doc, path, encodingID)

	if isAlreadyOpen {
		return false, nil
	}
	if err == nil {
		app.recordRecent(doc)
	}
	return app.finishSave(window, doc, "Could not Save", err)
}

// finishSave 统一显示保存失败，并在成功后更新监听和通知同步结果。
func (app *App) finishSave(window *mygo.Window, doc *text.Document, title string, err error) (bool, error) {
	if errors.Is(err, text.ErrFileAccessDenied) {
		// 写入前确认权限不足，使用文件的只读提示。
		app.applyDiskAccessFailure(doc, err)
		return app.showFileAccessWarning(window, doc)
	}
	if err != nil {
		return false, app.showError(window, title, err)
	}
	app.watchDocument(doc)
	app.onDocumentSynced(doc)
	return true, nil
}

// detectActiveEncoding 重新检测当前活动文件的编码。
func (app *App) detectActiveEncoding(window *mygo.Window) error {
	doc := app.session.activeDoc()

	if doc == nil || doc.Path == "" || doc.Editor.ReadOnly {
		return nil
	}
	if err := doc.ReopenWithEncoding(""); err != nil {
		return app.showError(window, "Could not Detect Encoding", err)
	}
	app.session.notify()
	return nil
}

// parentWindow 返回对话框可用的父窗口。
func (app *App) parentWindow(window *mygo.Window) *mygo.Window {
	if window != nil {
		return window
	}
	return app.window
}

// showError 显示原生错误对话框，并返回原错误。
func (app *App) showError(window *mygo.Window, title string, err error) error {
	if app.dialogs != nil {
		_ = app.dialogs.Error(app.parentWindow(window), title, err)
	}
	return err
}
