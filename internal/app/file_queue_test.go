package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/text"
)

// TestOpenDuringWatch 启动 A 的监听时收到打开 C 的请求，C 应排在已经提交的 B 之后。
func TestOpenDuringWatch(t *testing.T) {
	app, _ := newTestApp(t)
	directory := t.TempDir()
	first := writeTestFile(t, directory, "A")
	second := writeTestFile(t, directory, "B")
	third := writeTestFile(t, directory, "C")
	app.session.files.dispatch = func(func()) {}
	watch := app.session.watcher.watchFile
	app.session.watcher.watchFile = func(path string, notify func()) (func(), error) {
		if filepath.Base(path) == "A" {
			app.openFiles("", third)

			// 此时 A 的结果已经取出，保存会话仍须等到 B、C 都打开。
			if err := app.saveSession(); err != nil {
				t.Fatal(err)
			}
		}
		return watch(path, notify)
	}
	app.openFiles("", first, second)
	app.session.files.flush()
	var names []string

	for _, doc := range app.session.documents() {
		names = append(names, doc.DisplayName())
	}
	if active := app.session.activeDoc().DisplayName(); !slices.Equal(names, []string{"A", "B", "C"}) || active != "C" {
		t.Fatalf("tabs=%v active=%q", names, active)
	}
	state, err := app.sessionStore.Load()

	if err != nil || state == nil || len(state.Tabs) != 3 {
		t.Fatalf("incomplete session: %+v, %v", state, err)
	}
}

// TestOpenDuringSaveDialog 补选保存路径时收到打开请求，不能丢掉它或写入按下保存后的输入。
func TestOpenDuringSaveDialog(t *testing.T) {
	app, dialogs, doc := openQueuedDocument(t)

	if err := os.Remove(doc.Path); err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	other := writeTestFile(t, directory, "other.txt")
	dialogs.savePath = filepath.Join(directory, "saved.txt")
	dialogs.beforeSave = func() { app.openFiles("", other) }
	doc.Editor.Buffer.Set("saved")

	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	doc.Editor.Buffer.Set("draft")
	app.session.files.flush()

	if disk, err := os.ReadFile(dialogs.savePath); err != nil || string(disk) != "saved" || !doc.IsDirty() {
		t.Fatalf("disk=%q err=%v dirty=%t", disk, err, doc.IsDirty())
	}
	if active := app.session.activeDoc(); active == nil || active != app.session.byPath(other) {
		t.Fatal("the file requested during Save As was not opened and focused")
	}
}

// TestSaveDuringEditAndQuit 在写盘和登记之间交付通知并退出，恢复的草稿必须是最后一次编辑。
func TestSaveDuringEditAndQuit(t *testing.T) {
	for _, action := range []string{"undo", "edit"} {
		t.Run(action, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			path := filepath.Join(t.TempDir(), "draft.txt")
			const bom = "\xef\xbb\xbf"
			const tail = "\r\nsecond\nthird\r"

			if err := os.WriteFile(path, []byte(bom+"A"+tail), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := app.openDocument(nil, path, "Open"); err != nil {
				t.Fatal(err)
			}
			doc := app.session.activeDoc()
			buffer := doc.Editor.Buffer
			buffer.Edit(editor.Edit{End: 1, Text: "B"})
			callbacks := make(chan func(), 3)
			app.session.files.dispatch = func(complete func()) { callbacks <- complete }

			if err := app.saveActive(nil); err != nil {
				t.Fatal(err)
			}

			// 第一次回调完成磁盘核对，第二次回调到达表示已写盘，主线程还没有接纳结果。
			(<-callbacks)()
			afterWrite := <-callbacks
			want := "C" + tail

			if action == "undo" {
				buffer.Undo()
				want = "A" + tail
			} else {
				buffer.Edit(editor.Edit{End: 1, Text: "C"})
			}
			app.handleDiskChange(doc, doc.Path)

			if err := app.saveSession(); err != nil {
				t.Fatal(err)
			}
			afterWrite()
			(<-callbacks)()

			if disk, err := os.ReadFile(path); err != nil || string(disk) != bom+"B"+tail {
				t.Fatalf("disk = %q, %v", disk, err)
			}
			if !buffer.Modified() {
				t.Fatal("buffer still uses the pre-save baseline")
			}
			if !doc.IsDirty() || text.WithLineEndings(buffer) != want || len(dialogs.errors) != 0 {
				t.Fatalf("expected dirty %q, got %q, errors: %v", want, text.WithLineEndings(buffer), dialogs.errors)
			}

			restarted, _ := newTestApp(t)
			restarted.sessionStore = app.sessionStore

			if ok, err := restarted.restoreSession(); err != nil || !ok {
				t.Fatalf("restore = %t, %v", ok, err)
			}
			draft := restarted.session.activeDoc()

			if !draft.IsDirty() || !draft.BOM || draft.DiskChangePending || text.WithLineEndings(draft.Editor.Buffer) != want {
				t.Fatalf("restored draft = %q, %+v", text.WithLineEndings(draft.Editor.Buffer), draft)
			}
			if action == "undo" {
				buffer.Redo()
			} else {
				buffer.Undo()
			}
			if buffer.Modified() || doc.IsDirty() || text.WithLineEndings(buffer) != "B"+tail {
				t.Fatal("returning to the saved snapshot must mark the document clean")
			}
		})
	}
}

// TestSaveAsFollowedByOpen 验证另存完成前打开目标只会聚焦原标签，不产生第二份正文。
func TestSaveAsFollowedByOpen(t *testing.T) {
	app, dialogs := newTestApp(t)
	doc := app.session.activeDoc()
	doc.Editor.Buffer.Set("saved")
	dialogs.savePath = filepath.Join(t.TempDir(), "target.txt")
	app.session.files.dispatch = func(func()) {}

	if err := app.saveActiveAs(nil); err != nil {
		t.Fatal(err)
	}
	if err := app.openDocument(nil, dialogs.savePath, "Open"); err != nil {
		t.Fatal(err)
	}
	app.session.files.flush()

	if app.session.activeDoc() != doc || app.session.tabCount() != 1 || doc.IsDirty() || app.session.byPath(dialogs.savePath) != doc || len(dialogs.errors) != 0 {
		t.Fatalf("unexpected target after save and open: %+v, errors: %v", doc, dialogs.errors)
	}
}

// TestReopenDuringEdit 验证迟到的编码重开结果不能丢掉用户后续的输入。
func TestReopenDuringEdit(t *testing.T) {
	app, _ := newTestApp(t)
	path := writeTestFile(t, t.TempDir(), "note")

	if err := app.openDocument(nil, path, "Open"); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	app.session.files.dispatch = func(func()) {}

	if err := app.applyEncoding(nil, false, "GBK"); err != nil {
		t.Fatal(err)
	}
	doc.Editor.Buffer.Set("new edit")
	app.session.files.flush()

	if doc.Editor.Buffer.String() != "new edit" || !doc.IsDirty() || doc.Encoding != "UTF-8" {
		t.Fatalf("reopen lost a newer edit: %+v", doc)
	}
}

// TestWindowCloseAfterSettingsSave 验证 macOS 关窗前先应用队列中刚保存的 Hot Exit 策略。
func TestWindowCloseAfterSettingsSave(t *testing.T) {
	for _, change := range []struct{ before, after string }{
		{"off", "onExitAndWindowClose"},
		{"onExitAndWindowClose", "off"},
	} {
		t.Run(change.after, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			config := func(policy string) string { return `{"files":{"hotExit":"` + policy + `"}}` }

			if err := os.WriteFile(app.settings.FilePath(), []byte(config(change.before)), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := app.settings.Load(); err != nil {
				t.Fatal(err)
			}
			app.session.activeDoc().Editor.Buffer.Set("unsaved draft")

			if err := app.openSettings(nil); err != nil {
				t.Fatal(err)
			}
			app.session.activeDoc().Editor.Buffer.Set(config(change.after))
			app.session.files.dispatch = func(func()) {}

			if err := app.saveActive(nil); err != nil {
				t.Fatal(err)
			}
			dialogs.closeChoices = []closeChoice{closeCancel}
			event := &mygo.CloseEvent{}
			app.onWindowClose(event, false)
			shouldPrompt := change.after == "off"

			if app.hotExit() != change.after || event.DefaultPrevented() != shouldPrompt || (len(dialogs.closeChoices) == 0) != shouldPrompt {
				t.Fatalf("policy = %s, canceled = %t, available choices = %v", app.hotExit(), event.DefaultPrevented(), dialogs.closeChoices)
			}
		})
	}
}

// TestSaveAsOriginalAfterMatchingExternalWrite 验证磁盘已与草稿一致时另存仍替换选中的目录项。
func TestSaveAsOriginalAfterMatchingExternalWrite(t *testing.T) {
	app, dialogs := newTestApp(t)
	source, linked := openLinkedFiles(t, app)
	source.Editor.Buffer.Set("same text")
	dialogs.savePath = source.Path
	app.session.files.dispatch = func(func()) {}

	if err := os.WriteFile(linked.Path, []byte("same text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.saveActiveAs(nil); err != nil {
		t.Fatal(err)
	}
	app.session.files.flush()
	saved, err := os.Stat(source.Path)

	if err != nil {
		t.Fatal(err)
	}
	other, err := os.Stat(linked.Path)

	if err != nil || os.SameFile(saved, other) || source.IsDirty() || len(dialogs.errors) != 0 {
		t.Fatalf("Save As must replace only the selected link: %v, dialogs = %v", err, dialogs.errors)
	}
}

// TestCloseAfterUndoDuringFirstSave 验证首次保存期间撤销到空白后，关标签仍须确认尚未保存的删除。
func TestCloseAfterUndoDuringFirstSave(t *testing.T) {
	app, dialogs := newTestApp(t)
	doc := app.session.activeDoc()
	dialogs.savePath = filepath.Join(t.TempDir(), "saved.txt")
	dialogs.closeChoices = []closeChoice{closeCancel}
	app.session.files.dispatch = func(func()) {}
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Type("draft")
	tester.Key(ui.Cmd, ui.KeyS)
	tester.Key(ui.Cmd, ui.KeyZ)
	tester.Key(ui.Cmd, ui.KeyW)

	if len(dialogs.closeChoices) != 0 || app.session.activeDoc() != doc || app.session.byPath(dialogs.savePath) != doc || doc.Editor.Buffer.Len() != 0 || !doc.IsDirty() {
		t.Fatal("closing should acknowledge the first save, ask about the unsaved deletion and keep it on cancel")
	}
	if disk, err := os.ReadFile(dialogs.savePath); err != nil || string(disk) != "draft" {
		t.Fatalf("first save wrote %q, %v", disk, err)
	}
}
