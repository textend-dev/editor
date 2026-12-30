package app

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"image"
	"image/draw"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/hotexit"
)

func TestDiskChangeDialogFailureKeepsChangesUnresolved(t *testing.T) {
	for _, name := range []string{"watcher", "session restore"} {
		t.Run(name, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			path := filepath.Join(t.TempDir(), "conflict.txt")

			if err := os.WriteFile(path, []byte("old version"), 0o600); err != nil {
				t.Fatal(err)
			}
			doc, err := app.session.open(path)

			if err != nil {
				t.Fatal(err)
			}
			stamp := doc.Stamp
			doc.Editor.Buffer.Set("draft")

			if err := app.saveSession(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("new disk version"), 0o600); err != nil {
				t.Fatal(err)
			}
			dialogErr := errors.New("dialog unavailable")

			if name == "watcher" {
				app.window.hasFocus = func() bool { return true }
				dialogs.diskChangeError = dialogErr
				app.handleDiskChange(doc, doc.Path)

				if dialogs.diskChangePrompts != 1 || len(dialogs.errors) != 1 || doc.Stamp != stamp || !doc.IsDirty() || doc.Editor.Buffer.String() != "draft" {
					t.Fatal("failed prompt should leave the disk change unresolved and preserve the draft")
				}
				return
			}

			restored, restoreDialogs := newTestApp(t)
			restored.sessionStore = app.sessionStore
			restoreDialogs.diskChangeError = dialogErr

			if isRestored, err := restored.restoreSession(); !isRestored || err != nil || restoreDialogs.diskChangePrompts != 0 || len(restoreDialogs.errors) != 0 {
				t.Fatalf("restoreSession = (%v, %v), prompts=%d, errors=%v, want successful restore without dialogs", isRestored, err, restoreDialogs.diskChangePrompts, restoreDialogs.errors)
			}
			active := restored.session.activeDoc()
			restored.window.hasFocus = func() bool { return true }
			restored.checkActiveFile()

			if restoreDialogs.diskChangePrompts != 1 || len(restoreDialogs.errors) != 1 || restored.session.activeDoc() != active || active.Path != doc.Path || active.Stamp != stamp || !active.IsDirty() || active.Editor.Buffer.String() != "draft" || restored.sessionStore != app.sessionStore {
				t.Fatal("failed conflict prompt after focus should preserve the restored tab, draft, baseline and session store")
			}
		})
	}
}

func TestSessionRestoreKeepsEncodingOfCleanEmptyFile(t *testing.T) {
	app, _ := newTestApp(t)
	path := filepath.Join(t.TempDir(), "empty.txt")

	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := app.session.open(path)

	if err != nil {
		t.Fatal(err)
	}
	if err := app.reopen(nil, doc, "UTF-16 LE", "reopen"); err != nil {
		t.Fatal(err)
	}
	if err := app.saveSession(); err != nil {
		t.Fatal(err)
	}

	restored, _ := newTestApp(t)
	restored.sessionStore = app.sessionStore

	if isRestored, err := restored.restoreSession(); err != nil || !isRestored {
		t.Fatalf("restoreSession = (%v, %v), want (true, nil)", isRestored, err)
	}
	active := restored.session.activeDoc()
	buffer := active.Editor.Buffer

	if active.Encoding != "UTF-16 LE" || active.IsDirty() || buffer.Len() != 0 {
		t.Errorf("restored file: encoding = %q, dirty = %v, length = %d", active.Encoding, active.IsDirty(), buffer.Len())
	}
	// 已成功读过的空文件有真实正文，外部写入后可以撤销回空白。
	if err := os.WriteFile(path, []byte{'A', 0}, 0o600); err != nil {
		t.Fatal(err)
	}
	restored.handleDiskChange(active, active.Path)

	if buffer.String() != "A" || !buffer.Undo() || buffer.Len() != 0 || !active.IsDirty() {
		t.Fatal("undo should restore the original empty file as an unsaved change")
	}
}

func TestSessionRestoreKeepsBothScrollAxes(t *testing.T) {
	original, _ := newTestApp(t)
	path := filepath.Join(t.TempDir(), "wide.txt")
	line := strings.Repeat("long text ", 45) + "\n"

	if err := os.WriteFile(path, []byte(strings.Repeat(line, 120)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := original.openDocument(nil, path, "Could not Open"); err != nil {
		t.Fatal(err)
	}
	view := ui.NewTester(original.View, 900, 600)
	t.Cleanup(view.Close)
	view.Frame()
	bounds, isFound := view.Find("Textend editor")

	if !isFound {
		t.Fatal("editor not found")
	}
	view.Scroll(bounds.Center(), 0, 300)
	view.Scroll(bounds.Center(), 420, 0)
	state := original.session.activeDoc().Editor
	horizontal, vertical := state.ScrollX(), state.ScrollY()

	if horizontal <= 0 || vertical <= 0 {
		t.Fatalf("editor did not scroll on both axes: X=%g Y=%g", horizontal, vertical)
	}
	if err := original.saveSession(); err != nil {
		t.Fatal(err)
	}

	restarted, _ := newTestApp(t)
	restarted.sessionStore = original.sessionStore

	if isRestored, err := restarted.restoreSession(); err != nil || !isRestored {
		t.Fatalf("restoreSession = (%t, %v), want (true, nil)", isRestored, err)
	}
	restartedView := ui.NewTester(restarted.View, 900, 600)
	t.Cleanup(restartedView.Close)
	restartedView.Frame()
	state = restarted.session.activeDoc().Editor

	if gotX, gotY := state.ScrollX(), state.ScrollY(); gotX != horizontal || gotY != vertical {
		t.Errorf("restored scroll = (X=%g Y=%g), want (X=%g Y=%g)", gotX, gotY, horizontal, vertical)
	}
}

// TestSessionRestoreKeepsOriginalPathAfterExternalMove 验证文件在关闭期间被移走时仍保留原路径。
func TestSessionRestoreKeepsOriginalPathAfterExternalMove(t *testing.T) {
	for _, testCase := range []struct {
		name        string
		destination string
	}{
		{name: "same directory rename", destination: "renamed.txt"},
		{name: "cross directory move", destination: filepath.Join("other", "original.txt")},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			const draft = "unsaved text"
			directory := t.TempDir()
			source := filepath.Join(directory, "original.txt")
			destination := filepath.Join(directory, testCase.destination)

			if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(source, []byte("saved text"), 0o600); err != nil {
				t.Fatal(err)
			}
			original, _ := newTestApp(t)
			doc, err := original.session.open(source)

			if err != nil {
				t.Fatal(err)
			}
			doc.Editor.Buffer.Set(draft)

			if err := original.saveSession(); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(source, destination); err != nil {
				t.Fatal(err)
			}

			restarted, _ := newTestApp(t)
			restarted.sessionStore = original.sessionStore

			if isRestored, err := restarted.restoreSession(); !isRestored || err != nil {
				t.Fatalf("restoreSession = (%v, %v), want (true, nil)", isRestored, err)
			}
			restored := restarted.session.activeDoc()

			if restored == nil || restored.Path != doc.Path || !restored.Missing {
				t.Fatal("session must restore the original path as missing")
			}
			if restarted.session.byPath(destination) != nil || !restored.IsDirty() || restored.Editor.Buffer.String() != draft {
				t.Fatal("session must preserve the draft on the original tab without opening the destination")
			}
		})
	}
}

// TestSessionCachesKnownMissingFiles 区分退出前已知缺失的正文和关闭期间丢失的文件。
func TestSessionCachesKnownMissingFiles(t *testing.T) {
	app, _ := newTestApp(t)
	directory := t.TempDir()

	for _, name := range []string{"before.txt", "after.txt"} {
		path := filepath.Join(directory, name)

		if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := app.session.open(path); err != nil {
			t.Fatal(err)
		}
	}
	docs := app.session.documents()

	if err := os.Remove(docs[0].Path); err != nil {
		t.Fatal(err)
	}
	app.handleDiskChange(docs[0], docs[0].Path)

	if err := app.saveSession(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(docs[1].Path); err != nil {
		t.Fatal(err)
	}

	// 连续恢复两次，确认没有正文的标签不会产生空草稿并丢失提示。
	for range 2 {
		if isRestored, err := app.restoreSession(); err != nil || !isRestored {
			t.Fatalf("restoreSession = (%v, %v)", isRestored, err)
		}
		docs = app.session.documents()

		if !docs[0].Missing || docs[0].IsDirty() || docs[0].HasPendingAccessWarning || docs[0].Editor.Buffer.String() != "original" {
			t.Fatal("the known missing file should retain its clean contents without a warning")
		}
		if !docs[1].Missing || docs[1].HasFileContents() || !docs[1].HasPendingAccessWarning {
			t.Fatal("the file lost after exit should still have no draft")
		}
		if err := app.saveSession(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSessionRestoreClearsMissingTabWhenFileReappears(t *testing.T) {
	const name = "deleted.txt"
	const text = "file content"
	path := filepath.Join(t.TempDir(), name)

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	original, _ := newTestApp(t)

	if _, err := original.session.open(path); err != nil {
		t.Fatal(err)
	}
	if err := original.saveSession(); err != nil {
		t.Fatal(err)
	}

	// 只比较同一标签文字区域，忽略编辑器内容变化。
	labelPixels := func(tester *ui.Tester) []byte {
		t.Helper()
		bounds, ok := tester.Find(name)

		if !ok {
			t.Fatalf("tab label %q missing", name)
		}
		area := image.Rect(int(bounds.X), int(bounds.Y), int(bounds.X+bounds.W), int(bounds.Y+bounds.H))
		label := image.NewRGBA(area)
		draw.Draw(label, area, tester.Image(), area.Min, draw.Src)
		return label.Pix
	}
	originalView := ui.NewTester(original.View, 900, 600)
	beforeDeletion := labelPixels(originalView)
	originalView.Close()

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	restored, _ := newTestApp(t)
	hub := newFakeWatcherHub()
	restored.session.watcher.watchFile = hub.watch
	restored.sessionStore = original.sessionStore

	if isRestored, err := restored.restoreSession(); err != nil || !isRestored {
		t.Fatalf("restoreSession = (%v, %v), want (true, nil)", isRestored, err)
	}
	doc := restored.session.activeDoc()

	if !doc.Missing {
		t.Fatal("restored tab is not marked Missing")
	}
	restoredView := ui.NewTester(restored.View, 900, 600)
	t.Cleanup(restoredView.Close)

	if bytes.Equal(labelPixels(restoredView), beforeDeletion) {
		t.Fatal("missing tab label did not show a strikethrough")
	}

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	hub.notify(t, doc.Path)
	restoredView.Frame()

	if doc.Missing || doc.IsDirty() || doc.Editor.Buffer.String() != text {
		t.Errorf("reappeared file: missing = %v, dirty = %v, text = %q", doc.Missing, doc.IsDirty(), doc.Editor.Buffer.String())
	}
	if doc.Editor.Buffer.CanUndo() {
		t.Error("first load should not add the missing file's placeholder to undo history")
	}
	if !bytes.Equal(labelPixels(restoredView), beforeDeletion) {
		t.Error("tab label still shows a strikethrough after the file reappeared")
	}
}

// TestSessionRestorePromptsOnMissingTabActivation 验证恢复后的缺失标签获得焦点时才提示。
func TestSessionRestorePromptsOnMissingTabActivation(t *testing.T) {
	for _, testCase := range []struct {
		name        string
		choice      fileReadChoice
		hasReturned bool
		isDirectory bool
	}{
		{name: "keep open", choice: fileReadKeepOpen},
		{name: "close tab", choice: fileReadCloseTab},
		{name: "file returns before activation", hasReturned: true},
		{name: "same-name directory", isDirectory: true, choice: fileReadKeepOpen},
		{name: "file replaces directory before activation", hasReturned: true, isDirectory: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			const text = "saved contents"
			path := filepath.Join(t.TempDir(), "missing.txt")

			if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			original, _ := newTestApp(t)
			doc, err := original.session.open(path)

			if err != nil {
				t.Fatal(err)
			}
			original.session.openUntitled()

			if err := original.saveSession(); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if testCase.isDirectory {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}

			restored, dialogs := newTestApp(t)
			hub := newFakeWatcherHub()
			restored.session.watcher.watchFile = hub.watch
			restored.sessionStore = original.sessionStore

			if isRestored, err := restored.restoreSession(); !isRestored || err != nil {
				t.Fatalf("restoreSession = (%v, %v), want (true, nil)", isRestored, err)
			}
			missing := restored.session.byPath(doc.Path)
			other := restored.session.activeDoc()

			if missing == nil || !missing.Missing || missing.Editor.ReadOnly || missing == other || missing.Editor.Buffer.String() != "" {
				t.Fatal("the missing file should restore as an empty background tab")
			}
			restored.window.hasFocus = func() bool { return true }
			restored.checkActiveFile()

			if len(dialogs.fileReadPrompts) != 0 {
				t.Fatal("a background tab should not prompt")
			}

			if testCase.hasReturned {
				if testCase.isDirectory {
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			dialogs.fileReadChoice = testCase.choice
			restored.session.activate(missing)

			if testCase.hasReturned {
				if len(dialogs.fileReadPrompts) != 0 || missing.Missing || missing.Editor.Buffer.String() != text {
					t.Fatal("activation should load the returned file without showing a warning")
				}
				return
			}
			if len(dialogs.fileReadPrompts) != 1 || dialogs.fileReadPrompts[0] {
				t.Fatal("activation should offer Close Tab and Keep Open for the missing file")
			}
			if testCase.choice == fileReadCloseTab {
				if restored.session.contains(missing) || restored.session.activeDoc() != other || hub.callbacks[doc.Path] != nil {
					t.Fatal("Close Tab should close the missing tab and stop watching it")
				}
				return
			}
			restored.session.activate(other)
			restored.session.activate(missing)

			if restored.session.activeDoc() != missing || !missing.Missing || len(dialogs.fileReadPrompts) != 1 {
				t.Fatal("Keep Open should retain the missing tab without prompting again")
			}
			if testCase.isDirectory {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
				hub.notify(t, doc.Path)

				if missing.Missing || missing.Editor.Buffer.String() != text {
					t.Fatal("the watcher should reload the file into the original missing tab")
				}
			}
		})
	}
}

// TestSessionRestorePreservesUnreadableDraft 验证不能读取原文件时仍能恢复未保存内容。
func TestSessionRestorePreservesUnreadableDraft(t *testing.T) {
	for _, testCase := range []struct {
		name            string
		hotExit         string
		isWindowClose   bool
		isSessionEnding bool
	}{
		{name: "quit", hotExit: "onExit"},
		{name: "window close", hotExit: "onExit", isWindowClose: true},
		{name: "window close with hot exit", hotExit: "onExitAndWindowClose", isWindowClose: true},
		{name: "system session ending", hotExit: "onExit", isSessionEnding: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			original, _ := newTestApp(t)
			drafts := []string{"first unsaved edit", "second unsaved edit"}
			directory := t.TempDir()

			for index, draft := range drafts {
				path := filepath.Join(directory, []string{"first.txt", "second.txt"}[index])

				if err := os.WriteFile(path, []byte("saved text"), 0o600); err != nil {
					t.Fatal(err)
				}
				doc, err := original.session.open(path)

				if err != nil {
					t.Fatal(err)
				}
				doc.Editor.Buffer.Set(draft)
			}
			if err := original.saveSession(); err != nil {
				t.Fatal(err)
			}
			store := original.sessionStore
			indexPath := filepath.Join(store.Dir, "index.gob")
			originalIndex, err := os.ReadFile(indexPath)

			if err != nil {
				t.Fatal(err)
			}
			state, err := store.Load()

			if err != nil || state == nil || len(state.Tabs) != len(drafts) {
				t.Fatalf("Load saved drafts = (%+v, %v), want two tabs", state, err)
			}
			// 用目录占住第二份草稿路径，在各平台稳定触发读取失败。
			unreadable := filepath.Join(store.Dir, "drafts", state.Tabs[1].DraftID)
			backup := filepath.Join(directory, "second-draft-backup")

			if err := os.Rename(unreadable, backup); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(unreadable, 0o700); err != nil {
				t.Fatal(err)
			}

			restarted, dialogs := newTestApp(t)
			restarted.session.reset()
			restarted.sessionStore = store
			settings := []byte(`{"files":{"hotExit":"` + testCase.hotExit + `"}}`)

			if err := os.WriteFile(restarted.settings.Path, settings, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := restarted.settings.Load(); err != nil {
				t.Fatal(err)
			}
			if isRestored, err := restarted.restoreSession(); err == nil || isRestored {
				t.Errorf("restore with unreadable draft = (%v, %v), want (false, error)", isRestored, err)
			}
			if count := len(restarted.session.documents()); count != 0 {
				t.Errorf("restore with unreadable draft opened %d tabs, want 0", count)
			}
			restarted.ensureTab()
			closeWasCanceled := func() bool {
				if testCase.isWindowClose {
					event := &mygo.CloseEvent{}
					restarted.onWindowClose(event, false)
					return event.DefaultPrevented()
				}
				event := &mygo.QuitEvent{SessionEnding: testCase.isSessionEnding}
				restarted.onBeforeQuit(event)
				return event.DefaultPrevented()
			}
			if !testCase.isSessionEnding {
				restarted.session.activeDoc().Editor.Buffer.Set("new edit")
				dialogs.closeChoices = []closeChoice{closeCancel, closeDontSave}

				if !closeWasCanceled() || len(dialogs.closeChoices) != 1 {
					t.Error("new edits should still get a close confirmation after restore failure")
				}
			}
			if closeWasCanceled() || len(dialogs.closeChoices) != 0 {
				t.Error("close did not finish after confirming discard")
			}
			if testCase.isWindowClose {
				restarted.onWindowClosed()

				if doc := restarted.session.activeDoc(); !doc.IsBlankUntitled() {
					t.Errorf("window close kept discarded tab %+v", doc)
				}
			}

			if data, err := os.ReadFile(indexPath); err != nil || !bytes.Equal(data, originalIndex) {
				t.Errorf("session index changed after failed restore, read error = %v", err)
			}
			if draft, err := store.ReadDraft(state.Tabs[0].DraftID); err != nil || draft != drafts[0] {
				t.Errorf("readable draft = (%q, %v), want %q", draft, err, drafts[0])
			}
			if err := os.Remove(unreadable); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(backup, unreadable); err != nil {
				t.Fatal(err)
			}
			recovered, _ := newTestApp(t)
			recovered.sessionStore = store

			if isRestored, err := recovered.restoreSession(); err != nil || !isRestored {
				t.Fatalf("restore after repairing draft = (%v, %v), want (true, nil)", isRestored, err)
			}
			docs := recovered.session.documents()

			if len(docs) != len(drafts) {
				t.Fatalf("recovered %d tabs, want %d", len(docs), len(drafts))
			}
			for index, doc := range docs {
				if got := doc.Editor.Buffer.String(); got != drafts[index] || !doc.IsDirty() {
					t.Errorf("recovered tab %d: text = %q, dirty = %v, want %q and dirty", index, got, doc.IsDirty(), drafts[index])
				}
			}
		})
	}
}

// TestSessionRestoreRejectsPathCollision 验证两个路径变成同一目标后，恢复失败仍保留两份草稿。
func TestSessionRestoreRejectsPathCollision(t *testing.T) {
	original, _ := newTestApp(t)
	directory := t.TempDir()
	paths := []string{filepath.Join(directory, "a.txt"), filepath.Join(directory, "b.txt")}

	for _, path := range paths {
		if err := os.WriteFile(path, []byte("saved"), 0o600); err != nil {
			t.Fatal(err)
		}
		doc, err := original.session.open(path)

		if err != nil {
			t.Fatal(err)
		}
		doc.Editor.Buffer.Set("draft " + filepath.Base(path))
	}
	if err := original.saveSession(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(paths[1]); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(paths[0], paths[1]); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create a symlink: %v", err)
		}
		t.Fatal(err)
	}
	restarted, _ := newTestApp(t)
	restarted.sessionStore = original.sessionStore

	if isRestored, err := restarted.restoreSession(); isRestored || err == nil || restarted.sessionStore != nil {
		t.Fatalf("restoreSession = (%t, %v), want a failed restore with session writes disabled", isRestored, err)
	}
	restarted.session.reset()

	if err := restarted.saveSession(); err != nil {
		t.Fatal(err)
	}
	state, err := original.sessionStore.Load()

	if err != nil || state == nil || len(state.Tabs) != len(paths) {
		t.Fatalf("original session = (%v, %v)", state, err)
	}
	for index, tab := range state.Tabs {
		if text, err := original.sessionStore.ReadDraft(tab.DraftID); err != nil || text != "draft "+filepath.Base(paths[index]) {
			t.Errorf("draft %d = (%q, %v)", index, text, err)
		}
	}
}

// TestSessionRestorePreservesDraftWhenDiskReadFails 验证读盘异常不覆盖上次会话的草稿。
func TestSessionRestorePreservesDraftWhenDiskReadFails(t *testing.T) {
	const draftText = "unsaved edits"
	const diskText = "saved text"
	directory := t.TempDir()
	draftPath := filepath.Join(directory, "draft.txt")
	cleanPath := filepath.Join(directory, "clean.txt")

	for _, path := range []string{draftPath, cleanPath} {
		if err := os.WriteFile(path, []byte(diskText), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	original, _ := newTestApp(t)
	draft, err := original.session.open(draftPath)

	if err != nil {
		t.Fatal(err)
	}
	draft.Editor.Buffer.Set(draftText)
	clean, err := original.session.open(cleanPath)

	if err != nil {
		t.Fatal(err)
	}
	if err := original.saveSession(); err != nil {
		t.Fatal(err)
	}

	restarted, _ := newTestApp(t)
	restarted.sessionStore = original.sessionStore
	restarted.session.watcher.readFile = func(path string) ([]byte, error) {
		if path == clean.Path {
			return nil, io.ErrUnexpectedEOF
		}
		return os.ReadFile(path)
	}
	if isRestored, err := restarted.restoreSession(); isRestored || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("restore after disk read failure = (%t, %v), want (false, %v)", isRestored, err, io.ErrUnexpectedEOF)
	}
	// 恢复失败后以空白标签启动。
	restarted.session.reset()
	restarted.ensureTab()
	quit := &mygo.QuitEvent{}
	restarted.onBeforeQuit(quit)

	if quit.DefaultPrevented() {
		t.Fatal("the app could not quit after the failed restore")
	}

	recovered, _ := newTestApp(t)
	recovered.sessionStore = original.sessionStore

	if isRestored, err := recovered.restoreSession(); !isRestored || err != nil {
		t.Fatalf("restore after disk read recovers = (%t, %v), want (true, nil)", isRestored, err)
	}
	docs := recovered.session.documents()

	if len(docs) != 2 || docs[0].Path != draft.Path || docs[1].Path != clean.Path {
		t.Fatal("quitting after the read error did not preserve the original session")
	}
	if got := docs[0].Editor.Buffer.String(); got != draftText || !docs[0].IsDirty() {
		t.Errorf("restored draft = %q, dirty = %t, want %q and dirty", got, docs[0].IsDirty(), draftText)
	}
	if got := docs[1].Editor.Buffer.String(); got != diskText || docs[1].IsDirty() {
		t.Errorf("restored file = %q, dirty = %t, want %q and clean", got, docs[1].IsDirty(), diskText)
	}
}

// TestSessionRestoresLockedContents 验证会话恢复时保留只读标签的可用正文。
func TestSessionRestoresLockedContents(t *testing.T) {
	for _, testCase := range []struct {
		name        string
		isDirty     bool
		wasLocked   bool
		cachedText  string
		shouldClose bool
	}{
		{name: "cached clean document", wasLocked: true, cachedText: "baseline"},
		{name: "dirty document", isDirty: true, cachedText: "draft"},
		{name: "intentionally emptied draft", isDirty: true},
		{name: "keep open without cached contents"},
		{name: "close tab without cached contents", shouldClose: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			original, _ := newTestApp(t)
			path := filepath.Join(t.TempDir(), "permission.txt")

			if err := os.WriteFile(path, []byte("baseline"), 0o600); err != nil {
				t.Fatal(err)
			}
			doc, err := original.session.open(path)

			if err != nil {
				t.Fatal(err)
			}
			if testCase.isDirty {
				doc.Editor.Buffer.Set(testCase.cachedText)
			}
			if testCase.wasLocked {
				doc.SetAccessLocked(true)
			}
			if err := original.saveSession(); err != nil {
				t.Fatal(err)
			}
			removeReadPermission(t, path)

			restored, dialogs := newTestApp(t)
			hub := newFakeWatcherHub()
			restored.session.watcher.watchFile = hub.watch
			restored.sessionStore = original.sessionStore

			if isRestored, err := restored.restoreSession(); !isRestored || err != nil {
				t.Fatalf("restoreSession = (%v, %v)", isRestored, err)
			}
			locked := restored.session.activeDoc()
			hasContents := testCase.wasLocked || testCase.isDirty

			if locked == nil || !locked.Editor.ReadOnly || locked.Missing || locked.IsDirty() != testCase.isDirty || locked.Editor.Buffer.String() != testCase.cachedText || locked.CanSaveAs() != hasContents {
				t.Fatalf("restored document = %+v, want a locked document with only its available cached contents", locked)
			}
			if testCase.shouldClose {
				dialogs.fileReadChoice = fileReadCloseTab
			}
			dialogs.closeChoices = []closeChoice{closeCancel}

			if len(dialogs.fileReadPrompts) != 0 || !locked.HasPendingAccessWarning {
				t.Fatal("restoring a locked tab should defer its warning until the window is focused")
			}
			restored.window.hasFocus = func() bool { return true }

			for range 2 {
				restored.checkActiveFile()
			}
			if len(dialogs.fileReadPrompts) != 1 || dialogs.fileReadPrompts[0] != hasContents || locked.HasPendingAccessWarning || len(dialogs.closeChoices) != 1 || dialogs.saveDefaultPath != "" {
				t.Fatal("the warning should reflect available contents and appear once without another prompt")
			}
			if testCase.shouldClose {
				docs := restored.session.documents()

				if len(docs) != 1 || !docs[0].IsBlankUntitled() || restored.session.activeDoc() != docs[0] || hub.unwatched[locked.Path] != 1 || hub.callbacks[locked.Path] != nil {
					t.Fatal("closing the restored tab should stop its watcher and activate a fresh blank tab")
				}
				return
			}
			if restored.session.activeDoc() != locked || !locked.Editor.ReadOnly || hub.callbacks[locked.Path] == nil {
				t.Fatal("keeping the restored tab open should preserve its lock and watcher")
			}
			if err := os.Chmod(path, 0o600); err != nil {
				t.Fatal(err)
			}
			hub.notify(t, locked.Path)
			wantText := "baseline"

			if testCase.isDirty {
				wantText = testCase.cachedText
			}
			if locked.Editor.ReadOnly || locked.HasPendingAccessWarning || locked.Editor.Buffer.String() != wantText || locked.IsDirty() != testCase.isDirty || dialogs.diskChangePrompts != 0 {
				t.Fatalf("readable document: text=%q, dirty=%v, locked=%v, disk prompts=%d", locked.Editor.Buffer.String(), locked.IsDirty(), locked.Editor.ReadOnly, dialogs.diskChangePrompts)
			}
			if !hasContents && locked.Editor.Buffer.CanUndo() {
				t.Error("first load should not add the unreadable file's placeholder to undo history")
			}
		})
	}
}

// TestWindowCloseCommitsSetting 关窗和退出都要先提交焦点字段，等已打开的配置文件保存完毕。
func TestWindowCloseCommitsSetting(t *testing.T) {
	for _, action := range []string{"close", "quit"} {
		t.Run(action, func(t *testing.T) {
			app, _ := newTestApp(t)
			if err := app.openSettingsFile(); err != nil {
				t.Fatal(err)
			}
			doc := app.session.activeDoc()
			app.session.files.dispatch = func(func()) {}
			tester := ui.NewTester(app.View, 900, 720)
			t.Cleanup(tester.Close)
			tester.Key(ui.Cmd, ui.KeyComma)
			clickSetting(t, tester, "Font Family")
			tester.Type("Menlo")
			app.onWindowClose(new(mygo.CloseEvent), action == "quit")

			if app.settings.Current().Editor.FontFamily != "Menlo" || doc.IsDirty() || app.session.files.hasWork() {
				t.Fatal("关闭窗口前没有保存输入框中的字体设置")
			}
		})
	}
}

// TestWindowCloseCancelsThemePreview 验证成功关窗后复用 Esc 的清理，取消关窗时保留预览。
func TestWindowCloseCancelsThemePreview(t *testing.T) {
	for _, hotExit := range []string{"onExit", "onExitAndWindowClose"} {
		t.Run(hotExit, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			config := []byte(`{"theme":"light","files":{"hotExit":"` + hotExit + `"}}`)

			if err := os.WriteFile(app.settings.Path, config, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := app.settings.Load(); err != nil {
				t.Fatal(err)
			}
			app.session.activeDoc().Editor.Buffer.Set("draft")
			app.openPalette()
			app.applyThemeVariant("dark")

			if hotExit == "onExit" {
				dialogs.closeChoices = []closeChoice{closeCancel}
				event := &mygo.CloseEvent{}
				app.onWindowClose(event, false)

				if !event.DefaultPrevented() || app.window.theme.ID != "dark" || app.window.overlay.Peek() != overlayPalette {
					t.Fatal("canceling window close should keep the theme preview and palette")
				}
				dialogs.closeChoices = []closeChoice{closeDontSave}
			}

			event := &mygo.CloseEvent{}
			app.onWindowClose(event, false)

			if event.DefaultPrevented() {
				t.Fatal("window close was unexpectedly prevented")
			}
			app.onWindowClosed()

			if theme, overlay := app.window.theme.ID, app.window.overlay.Peek(); theme != "light" || overlay != overlayNone {
				t.Errorf("after window close: theme = %q, overlay = %v, want light and no overlay", theme, overlay)
			}
		})
	}
}

func TestWindowCloseHotExitPolicy(t *testing.T) {
	for _, testCase := range []struct {
		name        string
		hotExit     string
		isAppQuit   bool
		wantSession bool
	}{
		{name: "Windows and Linux default", hotExit: "onExit", isAppQuit: true, wantSession: true},
		{name: "Windows and Linux onExitAndWindowClose", hotExit: "onExitAndWindowClose", isAppQuit: true, wantSession: true},
		{name: "Windows and Linux off", hotExit: "off", isAppQuit: true},
		{name: "macOS default", hotExit: "onExit"},
		{name: "macOS onExitAndWindowClose", hotExit: "onExitAndWindowClose", wantSession: true},
		{name: "macOS off", hotExit: "off"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			config := []byte(`{"files":{"hotExit":"` + testCase.hotExit + `"}}`)

			if err := os.WriteFile(app.settings.Path, config, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := app.settings.Load(); err != nil {
				t.Fatal(err)
			}
			if err := app.saveSession(); err != nil {
				t.Fatal(err)
			}
			const draft = "unsaved contents"
			doc := app.session.activeDoc()
			doc.Editor.Buffer.Set(draft)
			dialogs.closeChoices = []closeChoice{closeCancel}
			closeEvent := &mygo.CloseEvent{}
			app.onWindowClose(closeEvent, testCase.isAppQuit)

			if testCase.wantSession {
				if len(dialogs.closeChoices) != 1 {
					t.Fatal("Hot Exit should not ask whether to save the draft")
				}
			} else {
				if !closeEvent.DefaultPrevented() || len(dialogs.closeChoices) != 0 || app.isSessionHandled || app.isQuitting ||
					app.session.activeDoc() != doc || doc.Editor.Buffer.String() != draft {
					t.Fatal("Cancel should keep the window and its unsaved text open")
				}
				dialogs.closeChoices = []closeChoice{closeDontSave}
				closeEvent = &mygo.CloseEvent{}
				app.onWindowClose(closeEvent, testCase.isAppQuit)

				if len(dialogs.closeChoices) != 0 {
					t.Fatal("closing without Hot Exit should confirm the unsaved tab")
				}
			}
			if closeEvent.DefaultPrevented() || !app.isSessionHandled || app.isQuitting != testCase.isAppQuit {
				t.Fatal("closing the window should use the selected application or window policy")
			}
			beforeClosed, err := app.sessionStore.Load()

			if err != nil {
				t.Fatal(err)
			}
			app.onWindowClosed()

			if testCase.isAppQuit {
				// MyGo 在关闭窗口后发送退出事件，不能再次保存或询问。
				quitEvent := &mygo.QuitEvent{}
				dialogs.closeChoices = []closeChoice{closeCancel}
				app.onBeforeQuit(quitEvent)

				if quitEvent.DefaultPrevented() || len(dialogs.closeChoices) != 1 {
					t.Fatal("the subsequent quit event should not repeat the close confirmation")
				}
			} else if testCase.wantSession {
				if app.session.activeDoc() != doc {
					t.Fatal("macOS Dock reopen should keep the tab when window-close Hot Exit is enabled")
				}
			} else if !app.session.activeDoc().IsBlankUntitled() {
				t.Fatal("macOS Dock reopen should start with a blank tab")
			}

			saved, err := app.sessionStore.Load()

			if err != nil {
				t.Fatal(err)
			}
			if !testCase.wantSession {
				if saved != nil {
					t.Fatal("the previous session should be cleared when closing without Hot Exit")
				}
				return
			}
			if beforeClosed == nil || saved == nil || len(beforeClosed.Tabs) != 1 || len(saved.Tabs) != 1 ||
				saved.Tabs[0].DraftID != beforeClosed.Tabs[0].DraftID {
				t.Fatal("the session should be saved exactly once before the window closes")
			}
			reopened, _ := newTestApp(t)
			reopened.sessionStore = app.sessionStore

			if isRestored, err := reopened.restoreSession(); !isRestored || err != nil {
				t.Fatalf("restoreSession = (%v, %v)", isRestored, err)
			}
			if restored := reopened.session.activeDoc(); restored.Editor.Buffer.String() != draft || !restored.IsDirty() {
				t.Fatal("restarting should restore the unsaved draft")
			}
		})
	}
}

// TestWindowCloseSavesSettingsAfterDiscard 验证关窗确认时保存的新策略不会恢复已放弃的草稿。
func TestWindowCloseSavesSettingsAfterDiscard(t *testing.T) {
	app, dialogs := newTestApp(t)
	draft := app.session.activeDoc()
	draft.Editor.Buffer.Set("discard this draft")

	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	app.session.activeDoc().Editor.Buffer.Set(`{"files":{"hotExit":"onExitAndWindowClose"}}`)
	dialogs.closeChoices = []closeChoice{closeDontSave, closeSave}
	event := &mygo.CloseEvent{}
	app.onWindowClose(event, false)

	if event.DefaultPrevented() || len(dialogs.closeChoices) != 0 || app.hotExit() != "onExitAndWindowClose" {
		t.Fatalf("expected a confirmed close with the new settings saved, errors: %v", dialogs.errors)
	}
	app.onWindowClosed()

	if app.session.tabCount() != 1 || !app.session.activeDoc().IsBlankUntitled() || app.session.contains(draft) {
		t.Fatal("saving settings during close must not bring back a discarded draft on Dock reopen")
	}
}

func TestSessionEndingRespectsHotExitOff(t *testing.T) {
	app, dialogs := newTestApp(t)
	settings := []byte(`{"files":{"hotExit":"off"}}`)

	if err := os.WriteFile(app.settings.Path, settings, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.settings.Load(); err != nil {
		t.Fatal(err)
	}
	app.session.activeDoc().Editor.Buffer.Set("unsaved edit")
	dialogs.closeChoices = []closeChoice{closeCancel}
	sessionDir := app.sessionStore.Dir

	quit := &mygo.QuitEvent{SessionEnding: true}
	app.onBeforeQuit(quit)

	if quit.DefaultPrevented() || len(dialogs.closeChoices) != 1 {
		t.Error("system session ending initiated a close confirmation")
	}
	if _, err := os.Stat(sessionDir); !os.IsNotExist(err) {
		t.Errorf("session directory after system session ending should not exist, stat error = %v", err)
	}

	windowClose := &mygo.CloseEvent{}
	app.onWindowClose(windowClose, true)

	if windowClose.DefaultPrevented() || len(dialogs.closeChoices) != 1 {
		t.Error("window close during system session ending initiated a close confirmation")
	}
	if _, err := os.Stat(sessionDir); !os.IsNotExist(err) {
		t.Errorf("session directory after window close should not exist, stat error = %v", err)
	}
}

func TestSessionCloseStopsWhenClearingFails(t *testing.T) {
	for _, name := range []string{"quit with hot exit off", "window close"} {
		t.Run(name, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			doc := app.session.activeDoc()
			doc.Editor.Buffer.Set("draft")

			if err := app.saveSession(); err != nil {
				t.Fatal(err)
			}
			directory := app.sessionStore.Dir

			if err := os.Chmod(directory, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := os.Chmod(directory, 0o700); err != nil {
					t.Error(err)
				}
			})
			if file, err := os.CreateTemp(directory, "probe-"); err == nil {
				_ = file.Close()
				t.Skip("directory permission bits do not prevent writing")
			} else if !errors.Is(err, os.ErrPermission) {
				t.Fatal(err)
			}
			dialogs.closeChoices = []closeChoice{closeDontSave}
			var isPrevented bool

			if name == "window close" {
				event := &mygo.CloseEvent{}
				app.onWindowClose(event, false)
				isPrevented = event.DefaultPrevented()
			} else {
				settings := []byte(`{"files":{"hotExit":"off"}}`)

				if err := os.WriteFile(app.settings.Path, settings, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := app.settings.Load(); err != nil {
					t.Fatal(err)
				}
				event := &mygo.QuitEvent{}
				app.onBeforeQuit(event)
				isPrevented = event.DefaultPrevented()
			}
			if !isPrevented || app.isSessionHandled || app.isQuitting || len(dialogs.errors) != 1 || app.session.activeDoc() != doc || doc.Editor.Buffer.String() != "draft" || !doc.IsDirty() {
				t.Fatalf("clearing failure should keep the app and draft open, prevented=%v errors=%v", isPrevented, dialogs.errors)
			}
		})
	}
}

func TestSessionRestorePreservesBlankAndCleanTabs(t *testing.T) {
	app, _ := newTestApp(t)
	cleanPath := filepath.Join(t.TempDir(), "notes.txt")

	if err := os.WriteFile(cleanPath, []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 先写入临时内容，避免打开文件时复用第一个空白标签。
	app.session.activeDoc().Editor.Buffer.Set("temp")

	if _, err := app.session.open(cleanPath); err != nil {
		t.Fatal(err)
	}
	docs := app.session.documents()
	docs[0].Editor.Buffer.Reset("")

	if err := app.saveSession(); err != nil {
		t.Fatalf("saveSession: %v", err)
	}

	restartedApp, _ := newTestApp(t)
	restartedApp.sessionStore = app.sessionStore
	restored, err := restartedApp.restoreSession()

	if err != nil || !restored {
		t.Fatalf("restoreSession = (%v, %v), want (true, nil)", restored, err)
	}
	restoredDocs := restartedApp.session.documents()

	if len(restoredDocs) != 2 {
		t.Fatalf("restored tabs = %d, want 2", len(restoredDocs))
	}
	for index, doc := range docs {
		if got := restartedApp.session.tabFor(restoredDocs[index]).id; got == "" || got != app.session.tabFor(doc).id {
			t.Errorf("restored tab %d ID = %q, want %q", index, got, app.session.tabFor(doc).id)
		}
	}
	if !restoredDocs[0].IsBlankUntitled() {
		t.Errorf("tab 0 = %+v, want blank untitled", restoredDocs[0])
	}
	if restoredDocs[1].Path != docs[1].Path {
		t.Errorf("tab 1 path = %q, want %q", restoredDocs[1].Path, docs[1].Path)
	}
}

// TestSessionTabIDSurvivesDraftChanges 验证两个同名标签重排、更新草稿和恢复后各自保留身份。
func TestSessionTabIDSurvivesDraftChanges(t *testing.T) {
	app, _ := newTestApp(t)
	first := app.session.activeDoc()
	first.Editor.Buffer.Set("first")
	second := app.session.openUntitled()
	second.Editor.Buffer.Set("second")
	firstID, secondID := app.session.tabFor(first).id, app.session.tabFor(second).id

	if firstID == "" || secondID == "" || firstID == secondID {
		t.Fatal("untitled tabs must have distinct IDs before saving")
	}
	if err := app.saveSession(); err != nil {
		t.Fatal(err)
	}
	app.session.reorder(app.session.tabFor(first), 2)
	first.Editor.Buffer.Set("updated")

	if err := app.saveSession(); err != nil {
		t.Fatal(err)
	}
	restarted, _ := newTestApp(t)
	restarted.sessionStore = app.sessionStore

	if isRestored, err := restarted.restoreSession(); err != nil || !isRestored {
		t.Fatalf("restoreSession = (%t, %v)", isRestored, err)
	}
	docs := restarted.session.documents()

	if len(docs) != 2 || restarted.session.tabFor(docs[0]).id != secondID || restarted.session.tabFor(docs[1]).id != firstID {
		t.Fatal("restoring reordered tabs lost their original IDs")
	}
	if docs[0].Editor.Buffer.String() != "second" || docs[1].Editor.Buffer.String() != "updated" {
		t.Fatal("restored tabs must reference their latest drafts")
	}
}

// TestSessionRejectsInvalidTabs 验证损坏的索引不会覆盖当前标签或原会话。
func TestSessionRejectsInvalidTabs(t *testing.T) {
	for _, testCase := range []struct {
		name string
		tab  hotexit.Tab
	}{
		{"missing ID", hotexit.Tab{Text: &hotexit.Text{Encoding: "UTF-8"}}},
		{"duplicate ID", hotexit.Tab{TabID: "first", Text: &hotexit.Text{Encoding: "UTF-8"}}},
		{"missing content", hotexit.Tab{TabID: "second"}},
		{"unknown page", hotexit.Tab{TabID: "second", Page: "unknown"}},
		{"mixed content", hotexit.Tab{TabID: "second", Page: extensionsPageID, Text: &hotexit.Text{Encoding: "UTF-8"}}},
		{"page with a draft", hotexit.Tab{TabID: "second", Page: extensionsPageID, WriteDraft: func(io.Writer) error { return nil }}},
		{"missing encoding", hotexit.Tab{TabID: "second", Text: &hotexit.Text{}}},
		{"unknown encoding", hotexit.Tab{TabID: "second", Text: &hotexit.Text{Encoding: "unknown"}}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			app, _ := newTestApp(t)
			original := app.session.activeDoc()
			tabs := []hotexit.Tab{{TabID: "first", Text: &hotexit.Text{Encoding: "UTF-8"}}, testCase.tab}

			groups := []hotexit.Group{{Root: hotexit.Pane{TabID: "first"}}, {Root: hotexit.Pane{TabID: "second"}}}

			if err := app.sessionStore.Save(hotexit.State{Tabs: tabs, Groups: groups}); err != nil {
				t.Fatal(err)
			}
			if isRestored, err := app.restoreSession(); isRestored || err == nil {
				t.Fatalf("restoreSession = (%t, %v), want an invalid tab error", isRestored, err)
			}
			if app.sessionStore != nil || app.session.activeDoc() != original {
				t.Fatal("invalid session must disable writes and leave the active tab intact")
			}
		})
	}
}

// TestSessionRestoreDiskSyncAndMissing 验证恢复时同步外部修改与文件缺失状态。
func TestSessionRestoreDiskSyncAndMissing(t *testing.T) {
	app, _ := newTestApp(t)
	dir := t.TempDir()
	path1 := filepath.Join(dir, "dirty_conflict.txt")
	path2 := filepath.Join(dir, "dirty_match.txt")
	path3 := filepath.Join(dir, "deleted.txt")

	for _, path := range []string{path1, path2, path3} {
		if err := os.WriteFile(path, []byte("initial"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := app.session.open(path); err != nil {
			t.Fatal(err)
		}
	}
	docs := app.session.documents()
	docs[0].Editor.Buffer.Set("draft 1")
	docs[1].Editor.Buffer.Set("matched text")
	docs[2].Editor.Buffer.Set("draft 3")

	if err := app.saveSession(); err != nil {
		t.Fatal(err)
	}

	// 应用关闭后，第一个文件只变更内容，第二个文件与草稿一致，第三个文件被删除。
	const external = "changed"

	if err := os.WriteFile(docs[0].Path, []byte(external), 0o644); err != nil {
		t.Fatal(err)
	}
	modified := time.Unix(0, docs[0].Stamp.ModTime)

	if err := os.Chtimes(docs[0].Path, modified, modified); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(docs[1].Path, []byte("matched text"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(docs[2].Path); err != nil {
		t.Fatal(err)
	}

	restartedApp, restartedDialogs := newTestApp(t)
	hub := newFakeWatcherHub()
	restartedApp.session.watcher.watchFile = hub.watch
	restartedApp.sessionStore = app.sessionStore
	restartedDialogs.diskChangeChoices = []diskChangeChoice{diskChangeKeepChanges}
	restored, err := restartedApp.restoreSession()

	if err != nil || !restored {
		t.Fatalf("restoreSession = (%v, %v)", restored, err)
	}
	if restartedDialogs.diskChangePrompts != 0 {
		t.Fatalf("diskChangePrompts on restore = %d, want none before window focus and tab activation", restartedDialogs.diskChangePrompts)
	}
	restoredDocs := restartedApp.session.documents()

	if len(restoredDocs) != 3 {
		t.Fatalf("restored tabs = %d, want 3", len(restoredDocs))
	}
	if restoredDocs[0].Editor.Buffer.String() != "draft 1" || restoredDocs[0].Stamp != docs[0].Stamp || !restoredDocs[0].IsDirty() {
		t.Errorf("restored tab 0 should keep its draft and baseline before activation: text=%q dirty=%v", restoredDocs[0].Editor.Buffer.String(), restoredDocs[0].IsDirty())
	}
	if restoredDocs[1].IsDirty() || restoredDocs[1].Stamp.Hash != sha256.Sum256([]byte("matched text")) {
		t.Errorf("tab 1 matching disk should be clean: dirty=%v", restoredDocs[1].IsDirty())
	}
	if !restoredDocs[2].Missing {
		t.Errorf("tab 2 deleted on disk should be marked Missing")
	}
	restartedApp.window.hasFocus = func() bool { return true }
	restartedApp.checkActiveFile()

	if restartedApp.session.activeDoc() != restoredDocs[2] || restartedDialogs.diskChangePrompts != 0 || len(restartedDialogs.fileReadPrompts) != 0 {
		t.Fatal("focusing the missing tab with a draft should show neither a read warning nor another tab's conflict")
	}
	restartedApp.session.activate(restoredDocs[0])

	if restartedDialogs.diskChangePrompts != 1 || restoredDocs[0].Stamp.Hash != sha256.Sum256([]byte(external)) || restoredDocs[0].Editor.Buffer.String() != "draft 1" || !restoredDocs[0].IsDirty() {
		t.Errorf("tab 0 after Keep Changes: prompts=%d text=%q dirty=%v", restartedDialogs.diskChangePrompts, restoredDocs[0].Editor.Buffer.String(), restoredDocs[0].IsDirty())
	}
	if err := os.WriteFile(restoredDocs[2].Path, []byte("initial"), 0o644); err != nil {
		t.Fatal(err)
	}
	hub.notify(t, restoredDocs[2].Path)

	if restoredDocs[2].Missing || !restoredDocs[2].IsDirty() || restoredDocs[2].Editor.Buffer.String() != "draft 3" || restartedDialogs.diskChangePrompts != 1 {
		t.Errorf("tab 2 after original file reappears: missing=%v dirty=%v text=%q prompts=%d", restoredDocs[2].Missing, restoredDocs[2].IsDirty(), restoredDocs[2].Editor.Buffer.String(), restartedDialogs.diskChangePrompts)
	}
}
