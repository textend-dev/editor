package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/text"
)

// openQueuedDocument 用真实文件启动后台队列，主线程等到 flush 再接收各步结果。
func openQueuedDocument(t *testing.T) (*App, *fakeDialogs, *text.Document) {
	t.Helper()
	app, dialogs := newTestApp(t)
	app.window.hasFocus = func() bool { return true }
	path := writeTestFile(t, t.TempDir(), "A")

	if err := app.openDocument(nil, path, "Open"); err != nil {
		t.Fatal(err)
	}
	app.session.files.dispatch = func(func()) {}
	return app, dialogs, app.session.activeDoc()
}

// TestUndoAcrossSave 保存前后的连续输入分开撤销，即使写盘时仍在输入。
func TestUndoAcrossSave(t *testing.T) {
	app, _, doc := openQueuedDocument(t)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	tester.Type("a")
	tester.Key(ui.Cmd, ui.KeyS)
	tester.Type("b")
	app.session.files.flush()

	if disk, err := os.ReadFile(doc.Path); err != nil || string(disk) != "aA" {
		t.Fatalf("disk=%q, err=%v", disk, err)
	}
	check := func(want string, wantDirty bool) {
		t.Helper()
		got, isDirty := doc.Editor.Buffer.String(), doc.IsDirty()

		if got != want || isDirty != wantDirty {
			t.Fatalf("text=%q dirty=%t, want %q dirty=%t", got, isDirty, want, wantDirty)
		}
	}
	check("abA", true)
	tester.Key(ui.Cmd, ui.KeyZ)
	check("aA", false)
	tester.Key(ui.Cmd, ui.KeyZ)
	check("A", true)
	tester.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	check("aA", false)
	tester.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	check("abA", true)
}

// TestUndoAfterSaveMatchesDisk 保存前核对磁盘时，后续输入已让正文与外部版本一致。
func TestUndoAfterSaveMatchesDisk(t *testing.T) {
	app, _, doc := openQueuedDocument(t)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	tester.Type("a")

	if err := os.WriteFile(doc.Path, []byte("abA"), 0o600); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Cmd, ui.KeyS)
	tester.Type("b")
	app.session.files.flush()

	if doc.IsDirty() {
		t.Fatal("expected the matching disk version to be accepted")
	}
	tester.Type("c")
	tester.Key(ui.Cmd, ui.KeyZ)

	if got := doc.Editor.Buffer.String(); got != "abA" || doc.IsDirty() {
		t.Fatalf("undo returned to %q, dirty=%t", got, doc.IsDirty())
	}
}

// TestQueuedSaveAfterDiskChange 监听开始读取外部版本后按下保存，旧快照不得覆盖已接纳的版本。
func TestQueuedSaveAfterDiskChange(t *testing.T) {
	for _, test := range []struct {
		name        string
		choice      diskChangeChoice
		external    string
		wantText    string
		wantPrompts int
		hasBOM      bool
	}{
		{name: "clean", external: "external", wantText: "external"},
		{name: "added BOM", external: "\xef\xbb\xbfA", wantText: "A", hasBOM: true},
		{name: "Reload", choice: diskChangeReload, external: "external", wantText: "external", wantPrompts: 1},
		{name: "Keep Changes", choice: diskChangeKeepChanges, external: "external", wantText: "draft", wantPrompts: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, dialogs, doc := openQueuedDocument(t)

			if test.wantPrompts != 0 {
				doc.Editor.Buffer.Set("draft")
				dialogs.diskChangeChoices = []diskChangeChoice{test.choice}
			}
			if err := os.WriteFile(doc.Path, []byte(test.external), 0o600); err != nil {
				t.Fatal(err)
			}
			app.handleDiskChange(doc, doc.Path)

			if err := app.saveActive(nil); err != nil {
				t.Fatal(err)
			}
			app.session.files.flush()

			if disk, err := os.ReadFile(doc.Path); err != nil || string(disk) != test.external {
				t.Fatalf("queued save overwrote the external version: %q, %v", disk, err)
			}
			if doc.Editor.Buffer.String() != test.wantText || doc.IsDirty() != (test.wantText == "draft") || doc.BOM != test.hasBOM {
				t.Fatalf("text=%q dirty=%t BOM=%t", doc.Editor.Buffer.String(), doc.IsDirty(), doc.BOM)
			}
			if dialogs.diskChangePrompts != test.wantPrompts || len(dialogs.errors) != 0 {
				t.Fatalf("prompts=%d errors=%v", dialogs.diskChangePrompts, dialogs.errors)
			}
		})
	}
}

// TestQueuedSaveAsKeepsSelectedTarget 另存排队期间软链接改指，仍只写用户确认过的目标。
func TestQueuedSaveAsKeepsSelectedTarget(t *testing.T) {
	app, dialogs, doc := openQueuedDocument(t)
	directory := t.TempDir()
	selected := writeTestFile(t, directory, "selected")
	other := writeTestFile(t, directory, "other")
	dialogs.savePath = filepath.Join(directory, "alias")

	if err := os.Symlink(selected, dialogs.savePath); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create symbolic link: %v", err)
		}
		t.Fatal(err)
	}
	doc.Editor.Buffer.Set("draft")
	app.handleDiskChange(doc, doc.Path)

	if err := app.saveActiveAs(nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dialogs.savePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, dialogs.savePath); err != nil {
		t.Fatal(err)
	}
	app.session.files.flush()

	if disk, err := os.ReadFile(other); err != nil || string(disk) != "other" {
		t.Fatalf("unconfirmed target changed: %q, %v", disk, err)
	}
	if disk, err := os.ReadFile(selected); err != nil || string(disk) != "draft" {
		t.Fatalf("selected target: %q, %v", disk, err)
	}
	if app.session.byPath(selected) != doc || doc.IsDirty() || len(dialogs.errors) != 0 {
		t.Fatalf("wrong target after Save As: %q, errors=%v", doc.Path, dialogs.errors)
	}
}

// TestQueuedSaveAsRejectsChangedTarget 验证另存排队期间其他程序创建或替换的文件不会被未确认的写入覆盖。
func TestQueuedSaveAsRejectsChangedTarget(t *testing.T) {
	for _, action := range []string{"create", "replace", "replace original", "replace original with read-only file"} {
		t.Run(action, func(t *testing.T) {
			app, dialogs, doc := openQueuedDocument(t)
			path := doc.Path
			doc.Editor.Buffer.Set("draft")
			directory := t.TempDir()
			dialogs.savePath = filepath.Join(directory, "target")

			want := "external"

			switch action {
			case "replace":
				writeTestFile(t, directory, "target")
			case "replace original":
				dialogs.savePath = path
				// 和原文件同内容也不能覆盖，只有文件身份发生了变化。
				want = "A"
			case "replace original with read-only file":
				dialogs.savePath = path
			}
			replacement := writeTestFile(t, directory, want)

			if action == "replace original with read-only file" {
				if err := os.Chmod(replacement, 0400); err != nil {
					t.Fatal(err)
				}
			}

			// 模拟上一项文件操作已完成，主线程还没有接收其结果。
			if err := app.session.files.run(func() func() error { return func() error { return nil } }); err != nil {
				t.Fatal(err)
			}

			if err := app.saveActiveAs(nil); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(replacement, dialogs.savePath); err != nil {
				t.Fatal(err)
			}
			app.session.files.flush()

			if data, err := os.ReadFile(dialogs.savePath); err != nil || string(data) != want {
				t.Fatalf("unconfirmed target = %q, %v", data, err)
			}
			if len(dialogs.errors) != 1 || doc.Path != path || !doc.IsDirty() || doc.Editor.Buffer.String() != "draft" {
				t.Fatalf("Save As lost the draft or failed silently: %q, errors = %v", doc.Path, dialogs.errors)
			}
		})
	}
}

// TestQueuedSaveAfterReopen 连续重开采用最后一次选择，等待中的保存不能写回已丢弃的草稿。
func TestQueuedSaveAfterReopen(t *testing.T) {
	app, dialogs, doc := openQueuedDocument(t)
	doc.Editor.Buffer.Set("draft")

	for _, encoding := range []string{"GBK", "Windows-1252"} {
		if err := app.applyEncoding(nil, false, encoding); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	app.session.files.flush()

	if disk, err := os.ReadFile(doc.Path); err != nil || string(disk) != "A" {
		t.Fatalf("queued save overwrote the reopened file: %q, %v", disk, err)
	}
	if doc.Encoding != "Windows-1252" || doc.Editor.Buffer.String() != "A" || doc.IsDirty() || len(dialogs.errors) != 0 {
		t.Fatalf("after reopen: encoding=%s text=%q dirty=%t errors=%v", doc.Encoding, doc.Editor.Buffer.String(), doc.IsDirty(), dialogs.errors)
	}
}

// TestOpenDuringFirstSave 读盘结果在另存窗口打开期间或确认后到达，都不能替换正在保存的空白文档。
func TestOpenDuringFirstSave(t *testing.T) {
	for _, timing := range []string{"dialog", "queued", "cancel"} {
		t.Run(timing, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			blank := app.session.activeDoc()
			directory := t.TempDir()
			dialogs.openPath = writeTestFile(t, directory, "other.txt")
			app.session.files.dispatch = func(func()) {}

			if err := app.openFile(nil); err != nil {
				t.Fatal(err)
			}
			if timing != "cancel" {
				dialogs.savePath = filepath.Join(directory, "empty.txt")
			}
			if timing == "dialog" {
				dialogs.beforeSave = app.session.files.flush
			}
			if err := app.saveActive(nil); err != nil {
				t.Fatal(err)
			}
			app.session.files.flush()
			opened := app.session.activeDoc()

			if opened == nil || opened != app.session.byPath(dialogs.openPath) || opened.Editor.Buffer.String() != "other.txt" {
				t.Fatal("新打开的文件应保留正文和焦点")
			}
			if timing == "cancel" {
				if opened != blank || app.session.tabCount() != 1 {
					t.Fatal("取消另存后应立即允许复用空白页")
				}
				return
			}
			if app.session.tabCount() != 2 || app.session.byPath(dialogs.savePath) != blank || blank.Editor.Buffer.Len() != 0 {
				t.Fatal("另存应保留原空白文档并为打开的文件新建标签")
			}
			if data, err := os.ReadFile(dialogs.savePath); err != nil || len(data) != 0 {
				t.Fatalf("另存的文件应为空，实际为 %d 字节，错误 %v", len(data), err)
			}
		})
	}
}

// TestQueuedFirstSave 首次保存还在等待读盘时，后续保存沿用已选路径，保留各次按键时的正文。
func TestQueuedFirstSave(t *testing.T) {
	app, dialogs := newTestApp(t)
	doc := app.session.activeDoc()
	directory := t.TempDir()
	dialogs.savePath = filepath.Join(directory, "new.txt")
	prompts := 0
	dialogs.beforeSave = func() { prompts++ }
	app.session.files.dispatch = func(func()) {}
	doc.Editor.Buffer.Set("first")
	app.openFiles("", writeTestFile(t, directory, "other"))

	if err := app.saveDocument(nil, doc, "UTF-8 BOM"); err != nil {
		t.Fatal(err)
	}
	doc.Editor.Buffer.Set("second")

	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	doc.Editor.Buffer.Set("third")
	app.session.files.flush()

	if prompts != 1 || len(dialogs.errors) != 0 || app.session.byPath(dialogs.savePath) != doc {
		t.Fatalf("prompts=%d path=%q errors=%v", prompts, doc.Path, dialogs.errors)
	}
	if disk, err := os.ReadFile(doc.Path); err != nil || string(disk) != "\xef\xbb\xbfsecond" {
		t.Fatalf("second save: %q, %v", disk, err)
	}
	if doc.Editor.Buffer.String() != "third" || !doc.IsDirty() {
		t.Fatal("editing after the second save must leave a draft")
	}
	if !doc.Editor.Buffer.Undo() || doc.Editor.Buffer.String() != "second" || doc.IsDirty() {
		t.Fatal("undoing the last edit must return to the second saved snapshot")
	}
}

// TestFirstSaveRetry 首次写盘失败只提示一次，保留最新草稿，下次主动保存再选路径。
func TestFirstSaveRetry(t *testing.T) {
	app, dialogs := newTestApp(t)
	doc := app.session.activeDoc()
	dialogs.savePath = filepath.Join(t.TempDir(), "new.txt")
	prompts := 0
	dialogs.beforeSave = func() { prompts++ }
	app.session.files.dispatch = func(func()) {}
	doc.Editor.Buffer.Set("中文")

	if err := app.saveDocument(nil, doc, "ISO-8859-1"); err != nil {
		t.Fatal(err)
	}
	doc.Editor.Buffer.Set("draft")

	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	app.session.files.flush()

	if prompts != 1 || len(dialogs.errors) != 1 || doc.Path != "" || doc.Editor.Buffer.String() != "draft" || !doc.IsDirty() {
		t.Fatalf("prompts=%d path=%q draft=%q errors=%v", prompts, doc.Path, doc.Editor.Buffer.String(), dialogs.errors)
	}
	if _, err := os.Stat(dialogs.savePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected file after failed save: %v", err)
	}
	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	app.session.files.flush()

	if disk, err := os.ReadFile(dialogs.savePath); err != nil || string(disk) != "draft" || prompts != 2 || doc.IsDirty() {
		t.Fatalf("retry: prompts=%d disk=%q err=%v", prompts, disk, err)
	}
}

// TestQueuedSaveAfterUndo 第二次按保存时撤销到了原文，但前一次保存会先改写磁盘。
func TestQueuedSaveAfterUndo(t *testing.T) {
	app, dialogs, doc := openQueuedDocument(t)
	buffer := doc.Editor.Buffer
	buffer.Set("B")

	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	if !buffer.Undo() || doc.IsDirty() {
		t.Fatal("undo should return to the original saved text")
	}
	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	buffer.Set("C")
	app.session.files.flush()

	if data, err := os.ReadFile(doc.Path); err != nil || string(data) != "A" {
		t.Fatalf("disk = %q, %v, want A", data, err)
	}
	if buffer.String() != "C" || !doc.IsDirty() || len(dialogs.errors) != 0 {
		t.Fatalf("text=%q dirty=%t errors=%v", buffer.String(), doc.IsDirty(), dialogs.errors)
	}
}

// TestConsecutiveSaves 第二次保存沿用第一次写入成功的格式，等待期间输入的 D 仍是草稿。
func TestConsecutiveSaves(t *testing.T) {
	for _, test := range []struct {
		name         string
		encoding     string
		wantEncoding string
		wantDisk     string
		hasBOM       bool
		isMissing    bool
	}{
		{name: "ordinary", wantEncoding: "UTF-8", wantDisk: "C"},
		{name: "missing file", isMissing: true, wantEncoding: "UTF-8", wantDisk: "C"},
		{name: "BOM", encoding: "UTF-8 BOM", wantEncoding: "UTF-8", wantDisk: "\xef\xbb\xbfC", hasBOM: true},
		{name: "UTF-16", encoding: "UTF-16 LE", wantEncoding: "UTF-16 LE", wantDisk: "C\x00"},
		{name: "GBK", encoding: "GBK", wantEncoding: "GBK", wantDisk: "C"},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, dialogs, doc := openQueuedDocument(t)
			prompts := 0

			if test.isMissing {
				if err := os.Remove(doc.Path); err != nil {
					t.Fatal(err)
				}
				dialogs.savePath = filepath.Join(t.TempDir(), "new.txt")
				dialogs.beforeSave = func() { prompts++ }
			}
			buffer := doc.Editor.Buffer
			buffer.Set("B")

			if err := app.saveDocument(nil, doc, test.encoding); err != nil {
				t.Fatal(err)
			}
			buffer.Set("C")

			if err := app.saveActive(nil); err != nil {
				t.Fatal(err)
			}
			buffer.Set("D")
			app.session.files.flush()

			if test.isMissing && (prompts != 1 || app.session.byPath(dialogs.savePath) != doc) {
				t.Fatalf("prompts=%d path=%q", prompts, doc.Path)
			}
			if disk, err := os.ReadFile(doc.Path); err != nil || string(disk) != test.wantDisk {
				t.Fatalf("disk=%q, %v, want %q", disk, err, test.wantDisk)
			}
			if doc.Encoding != test.wantEncoding || doc.BOM != test.hasBOM || buffer.String() != "D" || !doc.IsDirty() || len(dialogs.errors) != 0 {
				t.Fatalf("encoding=%s BOM=%t text=%q dirty=%t errors=%v", doc.Encoding, doc.BOM, buffer.String(), doc.IsDirty(), dialogs.errors)
			}
			if !buffer.Undo() || buffer.String() != "C" || doc.IsDirty() {
				t.Fatal("undoing the final edit must return to the second saved snapshot")
			}
		})
	}
}
