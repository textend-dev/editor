package app

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/text"
)

// TestWatchRegistrationReconcilesChangesSinceRead 验证建立监听时补查首次读取后的磁盘变化。
func TestWatchRegistrationReconcilesChangesSinceRead(t *testing.T) {
	app, _ := newTestApp(t)
	path := filepath.Join(t.TempDir(), "note.txt")

	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.session.watcher.watchFile = func(path string, _ func()) (func(), error) {
		// 模拟初始快照只看到已经变化的版本，因此没有事件。
		if err := os.WriteFile(path, []byte("updated before watch"), 0o600); err != nil {
			t.Fatal(err)
		}
		return func() {}, nil
	}
	if err := app.openDocument(nil, path, "Could not Open"); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()

	if doc.Editor.Buffer.String() != "updated before watch" || doc.IsDirty() {
		t.Fatal("a disk change before the first watch snapshot should reload the clean document")
	}
}

func TestExternalFileChangesAndMissingState(t *testing.T) {
	app, dialogs := newTestApp(t)
	hub := newFakeWatcherHub()
	app.session.watcher.watchFile = hub.watch

	dir := t.TempDir()
	rawPath := filepath.Join(dir, "draft.txt")
	const originalText = "saved\r\nline\rtext"

	if err := os.WriteFile(rawPath, []byte(originalText), 0o644); err != nil {
		t.Fatal(err)
	}
	dialogs.openPath = rawPath

	if err := app.openFile(nil); err != nil {
		t.Fatal(err)
	}
	targetDoc := app.session.activeDoc()
	canonicalPath := targetDoc.Path

	// 后台文件只变了行尾，静默重载并保留焦点。
	if err := app.newFile(nil); err != nil {
		t.Fatal(err)
	}
	activeBlank := app.session.activeDoc()
	const updatedDiskText = "saved\nline\r\ntext"

	if err := os.WriteFile(canonicalPath, []byte(updatedDiskText), 0o644); err != nil {
		t.Fatal(err)
	}
	hub.notify(t, canonicalPath)

	if app.session.activeDoc() != activeBlank {
		t.Errorf("background clean reload switched active tab")
	}
	if targetDoc.Stamp.Hash != sha256.Sum256([]byte(updatedDiskText)) {
		t.Errorf("reloaded stamp did not match %q", updatedDiskText)
	}
	if actual := text.WithLineEndings(targetDoc.Editor.Buffer); actual != updatedDiskText {
		t.Errorf("clean reload text = %q, want %q", actual, updatedDiskText)
	}
	if targetDoc.IsDirty() || dialogs.diskChangePrompts != 0 {
		t.Errorf("clean reload: dirty=%v prompts=%d", targetDoc.IsDirty(), dialogs.diskChangePrompts)
	}
	buffer := targetDoc.Editor.Buffer

	if !buffer.Undo() || text.WithLineEndings(buffer) != originalText || !targetDoc.IsDirty() {
		t.Fatal("undo must restore the original line endings as unsaved changes")
	}
	if !buffer.Redo() || text.WithLineEndings(buffer) != updatedDiskText || targetDoc.IsDirty() {
		t.Fatal("redo must restore the clean disk version")
	}

	// Keep Changes 保留本地草稿，接受新的磁盘基线。
	app.window.hasFocus = func() bool { return true }
	app.session.activate(targetDoc)
	targetDoc.Editor.Buffer.Set("local draft")
	dialogs.diskChangeChoices = []diskChangeChoice{diskChangeKeepChanges}

	if err := os.WriteFile(canonicalPath, []byte("external v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	hub.notify(t, canonicalPath)

	if dialogs.diskChangePrompts != 1 {
		t.Fatalf("diskChangePrompts = %d, want 1", dialogs.diskChangePrompts)
	}
	if targetDoc.Editor.Buffer.String() != "local draft" || targetDoc.Stamp.Hash != sha256.Sum256([]byte("external v2")) || !targetDoc.IsDirty() {
		t.Errorf("after Keep Changes: text=%q dirty=%v", targetDoc.Editor.Buffer.String(), targetDoc.IsDirty())
	}

	// 外部写入与草稿一致，静默清除未保存标记。
	if err := os.WriteFile(canonicalPath, []byte("local draft"), 0o644); err != nil {
		t.Fatal(err)
	}
	hub.notify(t, canonicalPath)

	if dialogs.diskChangePrompts != 1 || targetDoc.IsDirty() || targetDoc.Stamp.Hash != sha256.Sum256([]byte("local draft")) {
		t.Errorf("matching disk text should converge silently: prompts=%d dirty=%v", dialogs.diskChangePrompts, targetDoc.IsDirty())
	}

	// 手动重载后仍能撤销到本地草稿及更早的版本。
	targetDoc.Editor.Buffer.Set("unsaved edit")
	dialogs.diskChangeChoices = []diskChangeChoice{diskChangeReload}

	if err := os.WriteFile(canonicalPath, []byte("reloaded disk"), 0o644); err != nil {
		t.Fatal(err)
	}
	hub.notify(t, canonicalPath)

	if dialogs.diskChangePrompts != 2 || targetDoc.IsDirty() || targetDoc.Editor.Buffer.String() != "reloaded disk" {
		t.Errorf("after Reload: prompts=%d dirty=%v text=%q", dialogs.diskChangePrompts, targetDoc.IsDirty(), targetDoc.Editor.Buffer.String())
	}
	for _, want := range []string{"unsaved edit", "local draft"} {
		if !buffer.Undo() || buffer.String() != want || !targetDoc.IsDirty() {
			t.Fatalf("after undo: got %q, want unsaved %q", buffer.String(), want)
		}
	}
	if !buffer.Redo() || buffer.String() != "unsaved edit" || !targetDoc.IsDirty() {
		t.Fatal("first redo must restore the unsaved edit")
	}
	if !buffer.Redo() || buffer.String() != "reloaded disk" || targetDoc.IsDirty() {
		t.Fatal("redo must return to the reloaded disk version")
	}

	// 失去读权限时锁定编辑，不标为缺失。
	app.session.watcher.readFile = func(string) ([]byte, error) {
		return nil, os.ErrPermission
	}
	hub.notify(t, canonicalPath)

	if targetDoc.Missing {
		t.Errorf("permission error should not mark document missing")
	}
	if !targetDoc.Editor.ReadOnly {
		t.Error("read permission loss should lock the existing editor")
	}
	app.session.watcher.readFile = os.ReadFile
	hub.notify(t, canonicalPath)

	// 激活已删除的文件时标记缺失，文件重新出现后清除标记。
	app.session.activate(activeBlank)

	if err := os.Remove(canonicalPath); err != nil {
		t.Fatal(err)
	}
	app.session.activate(targetDoc)

	if !targetDoc.Missing {
		t.Errorf("activating a deleted file should mark it Missing before the watcher reports it")
	}

	if err := os.WriteFile(canonicalPath, []byte("reloaded disk"), 0o644); err != nil {
		t.Fatal(err)
	}
	hub.notify(t, canonicalPath)

	if targetDoc.Missing {
		t.Errorf("recreated file with same baseline should clear Missing")
	}

	// 关闭标签后停止监听。
	if err := app.closeTab(nil, app.session.tabFor(targetDoc)); err != nil {
		t.Fatal(err)
	}
	if hub.unwatched[canonicalPath] != 1 {
		t.Errorf("unwatched count = %d, want 1", hub.unwatched[canonicalPath])
	}
}

// TestDiskConflictWaitsForFocusedActiveTab 验证冲突等待窗口和目标标签都激活后再提示。
func TestDiskConflictWaitsForFocusedActiveTab(t *testing.T) {
	for _, testCase := range []struct {
		name            string
		isTabInactive   bool
		latestText      string
		wantPromptCount int
	}{
		{name: "inactive tab in focused window", isTabInactive: true, latestText: "latest disk text", wantPromptCount: 1},
		{name: "active tab in unfocused window", latestText: "latest disk text", wantPromptCount: 1},
		{name: "disk and draft converge before focus", latestText: "draft"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			hub := newFakeWatcherHub()
			app.session.watcher.watchFile = hub.watch
			isWindowFocused := testCase.isTabInactive
			app.window.hasFocus = func() bool { return isWindowFocused }
			path := filepath.Join(t.TempDir(), "draft.txt")

			if err := os.WriteFile(path, []byte("baseline"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := app.openDocument(nil, path, "Could not Open"); err != nil {
				t.Fatal(err)
			}
			doc := app.session.activeDoc()
			stamp := doc.Stamp
			doc.Editor.Buffer.Set("draft")

			if testCase.isTabInactive {
				if err := app.newFile(nil); err != nil {
					t.Fatal(err)
				}
			}
			active := app.session.activeDoc()
			dialogs.diskChangeChoices = []diskChangeChoice{diskChangeReload}

			if err := os.WriteFile(path, []byte("first disk change"), 0o600); err != nil {
				t.Fatal(err)
			}
			hub.notify(t, doc.Path)

			if dialogs.diskChangePrompts != 0 || app.session.activeDoc() != active || doc.Editor.Buffer.String() != "draft" || doc.Stamp != stamp || !doc.IsDirty() {
				t.Fatal("a deferred disk conflict must keep the active tab, draft and baseline unchanged")
			}

			// 再次写盘但不投递文件监听器事件，聚焦时必须读取最新版本。
			if err := os.WriteFile(path, []byte(testCase.latestText), 0o600); err != nil {
				t.Fatal(err)
			}
			if testCase.isTabInactive {
				app.session.activate(doc)
			} else {
				isWindowFocused = true
				app.checkActiveFile()
			}
			app.checkActiveFile()

			if dialogs.diskChangePrompts != testCase.wantPromptCount || app.session.activeDoc() != doc || doc.IsDirty() || doc.Editor.Buffer.String() != testCase.latestText || doc.Stamp.Hash != sha256.Sum256([]byte(testCase.latestText)) {
				t.Fatalf("after focus: prompts=%d, dirty=%v, text=%q; want %d prompt(s) and %q", dialogs.diskChangePrompts, doc.IsDirty(), doc.Editor.Buffer.String(), testCase.wantPromptCount, testCase.latestText)
			}
		})
	}
}

func TestReadAccessLossKeepsDraftAndCanSaveAs(t *testing.T) {
	app, dialogs := newTestApp(t)
	hub := newFakeWatcherHub()
	app.session.watcher.watchFile = hub.watch
	isWindowFocused := true
	app.window.hasFocus = func() bool { return isWindowFocused }
	path := filepath.Join(t.TempDir(), "permission.txt")

	if err := os.WriteFile(path, []byte("baseline\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := app.session.open(path)

	if err != nil {
		t.Fatal(err)
	}
	originalPath := doc.Path
	buffer := doc.Editor.Buffer
	buffer.Set("open draft\n")
	app.session.watcher.add(doc)
	background := app.session.openUntitled()

	// 权限错误由文件监听器提交，但打开在后台的标签不抢焦点。
	denyOriginalRead := func(path string) ([]byte, error) {
		if path == originalPath {
			return nil, os.ErrPermission
		}
		return os.ReadFile(path)
	}
	app.session.watcher.readFile = denyOriginalRead
	hub.notify(t, originalPath)

	if !doc.Editor.ReadOnly || doc.Missing || app.session.activeDoc() != background || len(dialogs.fileReadPrompts) != 0 {
		t.Fatal("background document should lock without becoming active or prompting")
	}
	isWindowFocused = false
	app.session.activate(doc)
	hub.notify(t, originalPath)

	if len(dialogs.fileReadPrompts) != 0 {
		t.Fatal("active document in an unfocused window should not prompt")
	}
	isWindowFocused = true
	app.checkActiveFile()
	hub.notify(t, originalPath)

	if len(dialogs.fileReadPrompts) != 1 || doc.Editor.Buffer != buffer || !doc.IsDirty() || !buffer.CanUndo() {
		t.Fatal("keeping the read-only tab open should preserve its dirty buffer and undo history, with one prompt")
	}

	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Frame()
	tester.Type("blocked input")
	app.applyLineEnding(doc, "\r\n")

	if actual := text.WithLineEndings(buffer); actual != "open draft\n" {
		t.Fatalf("read-only buffer was changed: %q", actual)
	}
	if err := app.saveActive(nil); err != nil || dialogs.saveDefaultPath != "" {
		t.Fatalf("plain Save on a locked tab should have no effect: %v", err)
	}
	if data, err := os.ReadFile(originalPath); err != nil || string(data) != "baseline\n" {
		t.Fatalf("original file = (%q, %v), want baseline", data, err)
	}

	// 权限恢复但磁盘内容相同时，不替换缓冲区或打断撤销历史。
	app.session.watcher.readFile = os.ReadFile
	hub.notify(t, originalPath)

	if doc.Editor.ReadOnly || doc.HasPendingAccessWarning || doc.Editor.Buffer != buffer || !buffer.CanUndo() || !doc.IsDirty() || dialogs.diskChangePrompts != 0 {
		t.Fatal("rereading the same baseline should unlock without resynchronizing the draft")
	}

	// 窗口重新聚焦时权限已经恢复，不补弹过期提示。
	isWindowFocused = false
	app.session.watcher.readFile = denyOriginalRead
	hub.notify(t, originalPath)
	app.session.watcher.readFile = os.ReadFile
	isWindowFocused = true
	app.checkActiveFile()

	if doc.Editor.ReadOnly || len(dialogs.fileReadPrompts) != 1 || doc.Editor.Buffer != buffer || !doc.IsDirty() {
		t.Fatal("permission restored before focus should unlock silently and preserve the draft")
	}

	// 下一次读取失败可通过原生提示走另存；副本成功后同一标签恢复可编辑。
	app.session.watcher.readFile = denyOriginalRead
	dialogs.fileReadChoice = fileReadSaveAs
	dialogs.savePath = filepath.Join(t.TempDir(), "copy.txt")
	hub.notify(t, originalPath)

	if doc.Editor.ReadOnly || doc.IsDirty() || documentTitle(doc) != "copy.txt" || app.session.activeDoc() != doc || hub.unwatched[originalPath] != 1 {
		t.Fatal("saving a copy should unlock the same tab and switch its watcher")
	}
	if data, err := os.ReadFile(doc.Path); err != nil || string(data) != "open draft\n" {
		t.Fatalf("saved copy = (%q, %v), want open draft", data, err)
	}
}

// TestEditAfterDiskTextChanges 验证正文变化后沿用的旧光标不会切开 UTF-8 字符。
func TestEditAfterDiskTextChanges(t *testing.T) {
	for _, scenario := range []string{"reload", "restore"} {
		t.Run(scenario, func(t *testing.T) {
			app, _ := newTestApp(t)
			path := filepath.Join(t.TempDir(), "note.txt")

			if err := os.WriteFile(path, []byte("abc"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := app.openDocument(nil, path, "Open"); err != nil {
				t.Fatal(err)
			}
			doc := app.session.activeDoc()
			doc.Editor.Select(1, 1)

			if scenario == "restore" {
				if err := app.saveSession(); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, []byte("中文"), 0o600); err != nil {
				t.Fatal(err)
			}
			if scenario == "restore" {
				restarted, _ := newTestApp(t)
				restarted.sessionStore = app.sessionStore

				if restored, err := restarted.restoreSession(); err != nil || !restored {
					t.Fatalf("restoreSession = %v, %v", restored, err)
				}
				app = restarted
			} else {
				app.handleDiskChange(doc, doc.Path)
			}
			view := ui.NewTester(app.View, 900, 600)
			t.Cleanup(view.Close)
			view.Frame()
			view.Type("X")
			view.Key(ui.Cmd, ui.KeyS)

			if data, err := os.ReadFile(path); err != nil || string(data) != "X中文" {
				t.Fatalf("saved %q, %v, want X中文", data, err)
			}
		})
	}
}
