package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/textend-dev/editor/internal/text"
)

// openLinkedFiles 从两个不同目录打开指向同一文件的路径，返回当前标签和后台标签。
func openLinkedFiles(t *testing.T, app *App) (*text.Document, *text.Document) {
	t.Helper()
	first := writeTestFile(t, t.TempDir(), "note.txt")
	second := filepath.Join(t.TempDir(), "note.txt")

	if err := os.Link(first, second); err != nil {
		t.Fatal(err)
	}
	if err := app.openDocument(nil, first, "Could not Open"); err != nil {
		t.Fatal(err)
	}
	background := app.session.activeDoc()

	if err := app.openDocument(nil, second, "Could not Open"); err != nil {
		t.Fatal(err)
	}
	active := app.session.activeDoc()

	if app.session.tabCount() != 2 || active == background || active.Editor.Buffer == background.Editor.Buffer {
		t.Fatal("different hard links must open as two independent documents")
	}
	return active, background
}

// TestSaveRechecksLinkedFiles 不投递文件事件，单靠原地保存触发跨目录复查。
func TestSaveRechecksLinkedFiles(t *testing.T) {
	const saved = "saved through the other path"
	const draft = "local draft"

	for _, test := range []struct {
		name     string
		hasDraft bool
		choice   diskChangeChoice
	}{
		{name: "clean"},
		{name: "Reload", hasDraft: true, choice: diskChangeReload},
		{name: "Keep Changes", hasDraft: true, choice: diskChangeKeepChanges},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			app.window.hasFocus = func() bool { return true }
			hub := newFakeWatcherHub()
			app.session.watcher.watchFile = hub.watch
			source, linked := openLinkedFiles(t, app)
			baseline := linked.Stamp
			buffer := linked.Editor.Buffer

			if test.hasDraft {
				buffer.Set(draft)
				dialogs.diskChangeChoices = []diskChangeChoice{test.choice}
			}
			source.Editor.Buffer.Set(saved)

			if err := app.saveActive(nil); err != nil {
				t.Fatal(err)
			}
			if app.session.activeDoc() != source || source.IsDirty() || linked.Editor.Buffer != buffer || dialogs.diskChangePrompts != 0 || len(dialogs.errors) != 0 {
				t.Fatalf("save changed focus or buffers, or showed a dialog: prompts=%d errors=%v", dialogs.diskChangePrompts, dialogs.errors)
			}
			if data, err := os.ReadFile(linked.Path); err != nil || string(data) != saved {
				t.Fatalf("linked file after save = %q, %v", data, err)
			}
			if !test.hasDraft {
				if buffer.String() != saved || linked.Stamp.Hash != source.Stamp.Hash || linked.IsDirty() || linked.DiskChangePending {
					t.Fatal("clean background document did not reload without a watch notification")
				}
				return
			}
			if buffer.String() != draft || !linked.IsDirty() || linked.Stamp != baseline || !linked.DiskChangePending {
				t.Fatal("background conflict must retain the draft and baseline until focus")
			}
			app.session.activate(linked)

			if dialogs.diskChangePrompts != 1 || linked.DiskChangePending || linked.Stamp.Hash != source.Stamp.Hash {
				t.Fatalf("activation did not resolve the conflict once: prompts=%d pending=%t", dialogs.diskChangePrompts, linked.DiskChangePending)
			}

			// 保存后的原生通知可能迟到，再次激活也不应重复询问。
			hub.notify(t, linked.Path)
			app.session.activate(source)
			app.session.activate(linked)
			isKept := test.choice == diskChangeKeepChanges
			want := saved

			if isKept {
				want = draft
			}
			if dialogs.diskChangePrompts != 1 || len(dialogs.errors) != 0 || buffer.String() != want || linked.IsDirty() != isKept {
				t.Fatalf("after delayed notification: prompts=%d errors=%v text=%q dirty=%t", dialogs.diskChangePrompts, dialogs.errors, buffer.String(), linked.IsDirty())
			}
		})
	}
}

// TestHotExitKeepsLinkedDrafts 验证两个路径上的草稿分别恢复，保存一份后仍保留另一份待处理的修改。
func TestHotExitKeepsLinkedDrafts(t *testing.T) {
	original, _ := newTestApp(t)
	source, linked := openLinkedFiles(t, original)
	source.Editor.Buffer.Set("draft one")
	linked.Editor.Buffer.Set("draft two")

	if err := original.saveSession(); err != nil {
		t.Fatal(err)
	}
	restarted, dialogs := newTestApp(t)
	restarted.sessionStore = original.sessionStore
	restarted.window.hasFocus = func() bool { return true }

	if isRestored, err := restarted.restoreSession(); err != nil || !isRestored {
		t.Fatalf("restoreSession = (%v, %v)", isRestored, err)
	}
	active := restarted.session.activeDoc()
	background := restarted.session.byPath(linked.Path)

	if active == nil || active.Path != source.Path || !active.IsDirty() || active.Editor.Buffer.String() != "draft one" ||
		background == nil || !background.IsDirty() || background.Editor.Buffer.String() != "draft two" {
		t.Fatal("restoring two hard links lost focus or merged their drafts")
	}
	if err := restarted.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	if active.IsDirty() || !background.DiskChangePending || background.Editor.Buffer.String() != "draft two" || dialogs.diskChangePrompts != 0 {
		t.Fatal("saving the restored active tab must leave the other draft pending until focused")
	}
}

// TestSaveAsOriginalReplacesOneLink 验证在系统另存窗口选回原路径时仅替换所选目录项。
func TestSaveAsOriginalReplacesOneLink(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.window.hasFocus = func() bool { return true }
	source, linked := openLinkedFiles(t, app)
	original := linked.Editor.Buffer.String()
	baseline := linked.Stamp
	const replacement = "saved as a separate file"
	source.Editor.Buffer.Set(replacement)
	dialogs.savePath = source.Path

	if err := app.saveActiveAs(nil); err != nil {
		t.Fatal(err)
	}
	if app.session.activeDoc() != source || source.Path != dialogs.savePath || source.IsDirty() || !source.Editor.Buffer.CanUndo() {
		t.Fatal("Save As must keep the active document, path and undo history")
	}
	if linked.Editor.Buffer.String() != original || linked.Stamp != baseline || linked.IsDirty() || linked.DiskChangePending || dialogs.diskChangePrompts != 0 || len(dialogs.errors) != 0 {
		t.Fatal("Save As disturbed the other hard link")
	}
	if data, err := os.ReadFile(source.Path); err != nil || string(data) != replacement {
		t.Fatalf("selected path = %q, %v", data, err)
	}
	if data, err := os.ReadFile(linked.Path); err != nil || string(data) != original {
		t.Fatalf("other path = %q, %v", data, err)
	}
}
