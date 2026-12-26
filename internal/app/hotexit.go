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
)

// hotExit 返回当前的 files.hotExit 值。
func (app *App) hotExit() string {
	return app.settings.Current().Files.HotExit
}

// canHotExitOnWindowClose 报告红叉能否保存和保留当前会话。
func (app *App) canHotExitOnWindowClose() bool {
	return app.sessionStore != nil && app.hotExit() == "onExitAndWindowClose"
}

// saveSession 写入标签索引，并流式保存草稿以及文件缺失或权限受限时的可用正文。
func (app *App) saveSession() error {
	if app.sessionStore == nil {
		return nil
	}
	layout := &app.session.layout

	if len(layout.groups) == 0 {
		return app.sessionStore.Clear()
	}
	state := layout.saveGroups()

	for item := range layout.all {
		doc := item.document()

		if doc == nil {
			return fmt.Errorf("session: unsupported content for tab %q", item.id)
		}
		state.Tabs = append(state.Tabs, saveTextTab(item.id, doc))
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
		saved.WriteDraft = func(writer io.Writer) error {
			_, err := snapshot.WriteTo(writer)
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

	for index, saved := range state.Tabs {
		if saved.TabID == "" {
			return false, fmt.Errorf("session: missing ID for tab %d", index+1)
		}
		if _, exists := tabs[saved.TabID]; exists {
			return false, fmt.Errorf("session: duplicate tab ID %q", saved.TabID)
		}
		tabs[saved.TabID] = nil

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
	restored := session{layout: layout, newEditor: app.newEditor}

	for index, saved := range state.Tabs {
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

	app.unwatchAllDocuments()
	app.session.layout = restored.layout
	app.session.notify()

	for _, doc := range app.session.documents() {
		app.watchDocument(doc)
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
		version, err = app.readDiskVersionWithInfo(savedText.Path, savedText.Encoding, info)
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

// restoreView 将会话选区转换为编辑器选区并恢复视图。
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

// prepareQuit 处理应用退出。Windows/Linux 关窗时在窗口关闭前走同一流程。
func (app *App) prepareQuit(isSessionEnding bool) bool {
	if app.isSessionHandled {
		return true
	}
	if isSessionEnding {
		// MyGo 在 Windows 上直接同意 WM_QUERYENDSESSION，直到 WM_ENDSESSION 才通知应用。
		// https://github.com/egoist/mygo/blob/beea32641a893b65b0b4091575ce8a3039fbfae2/internal/windows/app.go#L490-L496
		// Win32 允许在征询阶段立即返回 FALSE。Notepad++ 在首次收到普通关机征询时，
		// 若会话快照已关闭且有未保存改动，会返回 FALSE，再异步询问用户。
		// https://learn.microsoft.com/en-us/windows/win32/shutdown/wm-queryendsession
		// https://github.com/notepad-plus-plus/notepad-plus-plus/blob/master/PowerEditor/src/NppBigSwitch.cpp#L2796-L2842
		// 等上游公开可取消的征询回调后，hotExit 为 off 且有未保存改动时，在该阶段确认保存。
		// 用户继续关机时，若已关闭会话恢复，收到最终通知后跳过会话写入。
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
	if !app.prepareSessionClose(app.canHotExitOnWindowClose()) {
		event.PreventDefault()
		return
	}
	app.isSessionHandled = true
}

// prepareSessionClose 根据调用方已经选定的 Hot Exit 策略处理会话；取消或失败会中止退出。
func (app *App) prepareSessionClose(shouldSave bool) bool {
	if shouldSave {
		if err := app.saveSession(); err != nil {
			_ = app.showError(app.window, "Could not Save Session", err)
			return false
		}
		return true
	}
	for _, doc := range app.session.documents() {
		if !app.confirmSave(app.window, doc) {
			return false
		}
	}
	if app.sessionStore != nil {
		if err := app.sessionStore.Clear(); err != nil {
			_ = app.showError(app.window, "Could not Clear Session", err)
			return false
		}
	}
	return true
}

// confirmSave 确认是否保存标签中的修改。用户取消或保存失败时中止关闭或退出。
func (app *App) confirmSave(window *mygo.Window, doc *text.Document) bool {
	if doc == nil || !doc.IsDirty() {
		return true
	}
	app.session.activate(doc)
	// 激活标签时可能已经同步了磁盘内容并清除了未保存标记。
	if !doc.IsDirty() {
		return true
	}
	choice, err := app.dialogs.ConfirmClose(app.parentWindow(window), doc.DisplayName)

	if err != nil {
		_ = app.showError(window, "Could not Close", err)
		return false
	}
	switch choice {
	case closeCancel:
		return false
	case closeSave:
		isSaved, err := app.saveDocument(window, doc, "")
		return err == nil && isSaved
	}
	return true
}
