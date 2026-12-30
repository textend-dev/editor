package app

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/internal/hotexit"
	"github.com/textend-dev/editor/internal/text"
	"github.com/textend-dev/editor/locales"
)

const (
	extensionsPageID = "extensions"
	settingsPageID   = "settings"
)

func (app *App) hotExit() string {
	return app.settings.Current().Files.HotExit
}

// saveSession 写入标签索引，并流式保存草稿以及文件缺失或权限受限时的可用正文。
func (app *App) saveSession() error {
	app.session.files.flush()

	if app.sessionStore == nil {
		return nil
	}
	layout := &app.session.layout

	if len(layout.groups) == 0 {
		return app.sessionStore.Clear()
	}
	state := layout.saveGroups()

	for item := range layout.all {
		switch page := item.content.(type) {
		case *textPage:
			state.Tabs = append(state.Tabs, saveTextTab(item.id, page.doc))
		case *settingsPage:
			state.Tabs = append(state.Tabs, hotexit.Tab{TabID: item.id, Page: settingsPageID})
		case *extensionsPage:
			state.Tabs = append(state.Tabs, hotexit.Tab{TabID: item.id, Page: extensionsPageID})
		default:
			return fmt.Errorf("session: unsupported content for tab %q", item.id)
		}
	}
	return app.sessionStore.Save(state)
}

// saveTextTab 同时取编辑状态和正文快照，流式写入时保留逐行行尾。
func saveTextTab(id string, doc *text.Document) hotexit.Tab {
	savedText := &hotexit.Text{
		Path:     doc.Path,
		Dirty:    doc.IsDirty(),
		Encoding: doc.Encoding,
		BOM:      doc.BOM,
		Stamp:    doc.Stamp,
		ScrollX:  doc.Editor.ScrollX(),
		ScrollY:  doc.Editor.ScrollY(),
	}
	saved := hotexit.Tab{TabID: id, Text: savedText}
	isUnavailable := doc.Missing || doc.Editor.ReadOnly

	if savedText.Dirty || doc.Path == "" || (isUnavailable && doc.HasFileContents()) {
		snapshot := doc.Editor.Buffer.Snapshot()
		saved.WriteDraft = func(w io.Writer) error {
			_, err := snapshot.WriteTo(w)
			return err
		}
	}
	selections := doc.Editor.Selections()
	savedText.Selections = make([]hotexit.Selection, len(selections))

	for index, selection := range selections {
		savedText.Selections[index] = hotexit.Selection{Anchor: selection.Anchor, Head: selection.Head}
	}
	return saved
}

// restoreSession 读取会话索引与独立草稿文件并恢复所有标签，同时核对关闭期间的外部磁盘修改。
func (app *App) restoreSession() (isRestored bool, err error) {
	if app.sessionStore == nil {
		return false, nil
	}
	// 恢复失败后停用本次运行的会话存储，退出及关窗时保留原索引和草稿。
	defer func() {
		if err != nil {
			app.sessionStore = nil
		}
	}()

	if app.hotExit() == "off" {
		return false, app.sessionStore.Clear()
	}
	state, err := app.sessionStore.Load()

	if err != nil || state == nil {
		return false, err
	}

	// 先按 ID 核对内容和布局，所有草稿与磁盘文件都可恢复后才替换当前会话。
	tabs := make(map[string]*tab, len(state.Tabs))
	pages := make(map[string]string)

	for index, saved := range state.Tabs {
		if saved.TabID == "" {
			return false, fmt.Errorf("session: missing ID for tab %d", index+1)
		}
		if _, exists := tabs[saved.TabID]; exists {
			return false, fmt.Errorf("session: duplicate tab ID %q", saved.TabID)
		}
		tabs[saved.TabID] = nil

		if saved.Page != "" {
			if (saved.Page != extensionsPageID && saved.Page != settingsPageID) || saved.Text != nil || saved.DraftID != "" || pages[saved.Page] != "" {
				return false, fmt.Errorf("session: invalid page %q for tab %q", saved.Page, saved.TabID)
			}
			pages[saved.Page] = saved.TabID
			continue
		}
		if saved.Text == nil {
			return false, fmt.Errorf("session: missing content for tab %q", saved.TabID)
		}
		id := saved.Text.Encoding

		if encoding, ok := text.FindEncoding(id); !ok || encoding.ID != id || encoding.BOM {
			return false, fmt.Errorf("session: invalid encoding %q for tab %d", id, index+1)
		}
	}
	layout, err := restoreLayout(state, tabs)

	if err != nil {
		return false, err
	}
	drafts := make([]string, len(state.Tabs))

	for index, saved := range state.Tabs {
		drafts[index], err = app.sessionStore.ReadDraft(saved.DraftID)

		if err != nil {
			return false, err
		}
	}
	restored := session{layout: layout, loadDocument: app.loadDocument}

	for index, saved := range state.Tabs {
		if saved.Text == nil {
			continue
		}
		content, err := app.restoreContent(saved, drafts[index])

		if err != nil {
			return false, err
		}
		doc, err := restored.restoreDocument(content, tabs[saved.TabID])

		if err != nil {
			return false, err
		}
		if doc.Missing && saved.DraftID == "" {
			doc.HasPendingAccessWarning = true
		}
		restoreView(doc, saved.Text)
	}
	if id := pages[extensionsPageID]; id != "" {
		tabs[id].content = app.newExtensionsPage()
	}
	if id := pages[settingsPageID]; id != "" {
		tabs[id].content = app.newSettingsPage()
	}

	app.session.releaseServers()
	app.session.watcher.close()
	app.session.layout = restored.layout
	app.refreshModes()
	app.session.notify()

	for _, doc := range app.session.documents() {
		app.session.watcher.add(doc)
	}
	return true, nil
}

// restoreContent 核对草稿和磁盘内容。冲突时保留旧基线，等标签激活后再确认。
// 文件缺失或权限不足时保留标签和草稿，其他读取错误中止会话恢复。
func (app *App) restoreContent(savedTab hotexit.Tab, draftText string) (text.Content, error) {
	savedText := savedTab.Text
	restored := text.Content{
		Path:     savedText.Path,
		Text:     draftText,
		Encoding: savedText.Encoding,
		BOM:      savedText.BOM,
		Dirty:    savedText.Dirty,
		Stamp:    savedText.Stamp,
	}
	if savedText.Path == "" {
		return restored, nil
	}

	var version diskVersion
	info, err := fileio.CheckAccess(savedText.Path)

	if info != nil {
		// 外部写入可能保留大小和修改时间，恢复草稿时也要核对磁盘正文。
		restored.AccessLocked = errors.Is(err, os.ErrPermission)
		version, err = app.session.watcher.readDiskVersionWithInfo(savedText.Path, savedText.Encoding, info)
	}
	if err != nil {
		restored.Missing = isDiskFileMissing(err)
		restored.AccessLocked = errors.Is(err, os.ErrPermission)

		if !restored.Missing && !restored.AccessLocked {
			return text.Content{}, fmt.Errorf("read file %q for session restore: %w", savedText.Path, err)
		}
		// 只有会话中保存了正文才能沿用基线，否则文件恢复时必须加载正文。
		if savedTab.DraftID == "" {
			restored.Stamp = text.Stamp{HasBOM: savedText.Stamp.HasBOM}
		}
		return restored, nil
	}

	if !savedText.Dirty || savedText.Stamp.Hash != version.stamp.Hash {
		if classifyDiskChange(savedText.Dirty, version.text, func() string { return draftText }) == diskChangeNeedsConfirmation {
			restored.DiskChangePending = true
			return restored, nil
		}
		restored.Text = version.text
		restored.Dirty = false
	}
	restored.BOM = savedText.Stamp.SaveBOMAfter(version.stamp, savedText.BOM)
	restored.Stamp = version.stamp
	return restored, nil
}

func restoreView(doc *text.Document, savedText *hotexit.Text) {
	selections := make([]editor.Selection, 0, len(savedText.Selections))

	for _, selection := range savedText.Selections {
		selections = append(selections, editor.Selection{
			Anchor: selection.Anchor,
			Head:   selection.Head,
		})
	}
	doc.RestoreView(selections, savedText.ScrollX, savedText.ScrollY)
}

// onBeforeQuit 在 MyGo 退出时完成会话处理，失败或取消时保留窗口。
func (app *App) onBeforeQuit(event *mygo.QuitEvent) {
	if !app.prepareQuit(event.SessionEnding) {
		event.PreventDefault()
	}
}

// flushWindowEdits 关窗时焦点可能还在设置输入框内。先提交该项，再等待写盘并读取退出策略。
func (app *App) flushWindowEdits() {
	if current := app.session.layout.current(); current != nil && app.window.activeContent != nil {
		if _, ok := current.content.(*settingsPage); ok {
			app.window.activeContent.Focus()
		}
	}
	app.session.files.flush()
}

// prepareQuit 处理应用退出。Windows/Linux 关窗时在窗口关闭前走同一流程。
func (app *App) prepareQuit(isSessionEnding bool) bool {
	app.flushWindowEdits()

	if app.isSessionHandled {
		return true
	}
	if isSessionEnding {
		// MyGo 在 Windows 上直接同意 WM_QUERYENDSESSION，直到 WM_ENDSESSION 才通知应用。
		// https://github.com/egoist/mygo/blob/beea32641a893b65b0b4091575ce8a3039fbfae2/internal/windows/app.go#L490-L496
		// https://learn.microsoft.com/en-us/windows/win32/shutdown/wm-queryendsession
		// Hot Exit 关闭时，询问是否保存草稿需要 MyGo 提供可取消的关机征询回调。
		if app.hotExit() != "off" {
			_ = app.saveSession()
		}
	} else if !app.prepareSessionClose(app.sessionStore != nil && app.hotExit() != "off") {
		return false
	}
	app.isSessionHandled = true
	app.isQuitting = true
	return true
}

// onWindowClose 根据平台处理关闭按钮。macOS 关窗后仍可从 Dock 重开。
func (app *App) onWindowClose(event *mygo.CloseEvent, isAppQuit bool) {
	if isAppQuit {
		if !app.prepareQuit(false) {
			event.PreventDefault()
		}
		return
	}
	if app.isSessionHandled {
		return
	}
	app.flushWindowEdits()
	shouldSave := app.sessionStore != nil && app.hotExit() == "onExitAndWindowClose"

	if !app.prepareSessionClose(shouldSave) {
		event.PreventDefault()
		return
	}
	app.window.hasSavedSession = shouldSave
	app.isSessionHandled = true
}

// prepareSessionClose 根据调用方已经选定的 Hot Exit 策略处理会话；取消或失败会中止退出。
func (app *App) prepareSessionClose(shouldSave bool) bool {
	if shouldSave {
		if err := app.saveSession(); err != nil {
			_ = app.showError(app.window.native, locales.ErrorSaveSession(), err)
			return false
		}
		return true
	}
	for _, doc := range app.session.documents() {
		if !app.confirmSave(app.window.native, doc) {
			return false
		}
	}
	if app.sessionStore != nil {
		if err := app.sessionStore.Clear(); err != nil {
			_ = app.showError(app.window.native, locales.ErrorClearSession(), err)
			return false
		}
	}
	return true
}

// confirmSave 关闭前确认是否保存文档。用户取消或保存失败时中止关闭或退出。
func (app *App) confirmSave(window *mygo.Window, doc *text.Document) bool {
	if doc == nil || !doc.IsDirty() {
		return true
	}
	app.session.activate(doc)

	// 激活标签时可能已经同步了磁盘内容并清除了未保存标记。
	if !doc.IsDirty() {
		return true
	}
	choice, err := app.dialogs.ConfirmClose(app.parentWindow(window), documentTitle(doc))

	if err != nil {
		_ = app.showError(window, locales.ErrorClose(), err)
		return false
	}
	switch choice {
	case closeCancel:
		return false
	case closeSave:
		err := app.saveDocument(window, doc, "")
		app.session.files.flush()
		return err == nil && !doc.IsDirty()
	}
	return true
}
