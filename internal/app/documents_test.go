package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/text"
)

// TestOpenAfterCaseOnlyRename 验证外部只修改文件名大小写后，重新打开仍聚焦原来的草稿。
func TestOpenAfterCaseOnlyRename(t *testing.T) {
	app, _ := newTestApp(t)
	directory := t.TempDir()
	original := writeTestFile(t, directory, "notes.txt")
	renamed := filepath.Join(directory, "NOTES.txt")

	if _, err := os.Stat(renamed); os.IsNotExist(err) {
		t.Skip("当前文件系统区分大小写")
	}
	if err := app.openDocument(nil, original, "Open"); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	doc.Editor.Buffer.Set("draft")

	if err := os.Rename(original, renamed); err != nil {
		t.Fatal(err)
	}
	app.handleDiskChange(doc, doc.Path)

	if err := app.openDocument(nil, renamed, "Open"); err != nil {
		t.Fatal(err)
	}
	if app.session.tabCount() != 1 || app.session.activeDoc() != doc || !doc.IsDirty() {
		t.Fatal("文件名大小写改变后未复用原来的草稿")
	}
}

// TestOpenAfterSymlinkReplacement 文件或父目录移走后原处留下软链接，草稿仍归原标签。
func TestOpenAfterSymlinkReplacement(t *testing.T) {
	t.Run("file", func(t *testing.T) { testOpenAfterMove(t, false) })
	t.Run("directory", func(t *testing.T) { testOpenAfterMove(t, true) })
}

func testOpenAfterMove(t *testing.T, moveDirectory bool) {
	app, dialogs := newTestApp(t)
	dir := filepath.Join(t.TempDir(), "config")

	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	dialogs.openPath = writeTestFile(t, dir, "notes.txt")
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Key(ui.Cmd, ui.KeyO)
	doc := app.session.activeDoc()
	tester.Type("draft ")
	original := doc.Path
	link := original
	moved := filepath.Join(filepath.Dir(original), "archive.txt")
	target := moved

	if moveDirectory {
		link = filepath.Dir(original)
		moved = filepath.Join(filepath.Dir(link), "archive")
		target = filepath.Join(moved, filepath.Base(original))
	}
	if err := os.Rename(link, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Base(moved), link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("无法创建软链接：%v", err)
		}
		t.Fatal(err)
	}
	for _, path := range []string{original, target} {
		dialogs.openPath = path
		tester.Key(ui.Cmd, ui.KeyO)

		if app.session.tabCount() != 1 || app.session.activeDoc() != doc || doc.Path != original {
			t.Fatalf("再次打开 %q 未复用原标签，标签数 %d", path, app.session.tabCount())
		}
	}
	const draft = "draft notes.txt"

	if doc.Editor.Buffer.String() != draft || !doc.IsDirty() || !doc.Editor.Buffer.CanUndo() {
		t.Fatal("重新打开后丢失了草稿或撤销历史")
	}
	if err := app.saveSession(); err != nil {
		t.Fatal(err)
	}
	restarted, _ := newTestApp(t)
	restarted.sessionStore = app.sessionStore

	if ok, err := restarted.restoreSession(); err != nil || !ok {
		t.Fatalf("恢复会话失败：%v", err)
	}
	if restored := restarted.session.activeDoc(); restarted.session.tabCount() != 1 || !restored.IsDirty() || restored.Editor.Buffer.String() != draft {
		t.Fatal("会话未能恢复原草稿")
	}

	// 其他标签另存到目标只切回原标签。原标签自己另存时，写入系统确认的实际路径。
	other := app.session.openUntitled()
	other.Editor.Buffer.Set("another draft")

	if err := app.queueSave(nil, other, target, ""); err != nil || app.session.activeDoc() != doc || !other.IsDirty() {
		t.Fatalf("另存未聚焦现有标签或覆盖了其他草稿：%v", err)
	}
	if err := app.queueSave(nil, doc, target, ""); err != nil || doc.Path != target || doc.IsDirty() {
		t.Fatalf("原标签另存到实际路径失败：%v", err)
	}
	if destination, err := os.Readlink(link); err != nil || destination != filepath.Base(moved) {
		t.Fatalf("另存替换了软链接：%q，%v", destination, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != draft {
		t.Fatalf("目标内容为 %q，错误 %v", data, err)
	}
}

func TestRestoreDoesNotSwallowBlankUntitled(t *testing.T) {
	app, _ := newTestApp(t)
	session := app.session
	session.reset()
	file := filepath.Join(t.TempDir(), "clean.txt")

	if err := os.WriteFile(file, []byte("clean content\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := restoreTestDocument(session, text.Content{Encoding: "UTF-8"}, "blank"); err != nil {
		t.Fatalf("Restore blank untitled: %v", err)
	}
	if _, err := restoreTestDocument(session, text.Content{Path: file, Encoding: "UTF-8", Text: "clean content\n"}, "file"); err != nil {
		t.Fatalf("Restore clean file: %v", err)
	}

	docs := session.documents()

	if len(docs) != 2 {
		t.Fatalf("len(documents()) = %d, want 2 (blank untitled must not be swallowed)", len(docs))
	}
	if session.tabFor(docs[0]).id != "blank" || session.tabFor(docs[1]).id != "file" {
		t.Fatal("restored tabs must retain their original IDs")
	}
	if !docs[0].IsBlankUntitled() || documentTitle(docs[0]) != "Untitled" {
		t.Errorf("docs[0] = %+v, want blank untitled", docs[0])
	}
	if documentTitle(docs[1]) != "clean.txt" {
		t.Errorf("restored file name = %q, want clean.txt", documentTitle(docs[1]))
	}
	if docs[1].Editor.Buffer.String() != "clean content\n" {
		t.Errorf("docs[1] text = %q, want %q", docs[1].Editor.Buffer.String(), "clean content\n")
	}
}

// TestReorderTabs 验证拖动排序保留文档身份和焦点。
func TestReorderTabs(t *testing.T) {
	app, _ := newTestApp(t)
	session := app.session
	session.reset()
	dir := t.TempDir()

	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		path := filepath.Join(dir, name)

		if err := os.WriteFile(path, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := session.open(path); err != nil {
			t.Fatal(err)
		}
	}

	session.reorder(session.layout.tabs()[0], 3)
	docs := session.documents()
	got := []string{documentTitle(docs[0]), documentTitle(docs[1]), documentTitle(docs[2])}

	if got[0] != "b.txt" || got[1] != "c.txt" || got[2] != "a.txt" {
		t.Errorf("after moving the first group to the end, tabs = %v, want [b.txt c.txt a.txt]", got)
	}
}

// TestOpenAndSaveAsKeepDocumentIdentity 验证另存换路径后，目标被后台分屏占用时只激活对应标签。
func TestOpenAndSaveAsKeepDocumentIdentity(t *testing.T) {
	app, _ := newTestApp(t)
	session := app.session
	dir, err := filepath.EvalSymlinks(t.TempDir())

	if err != nil {
		t.Fatal(err)
	}
	firstPath := writeTestFile(t, dir, "first.txt")
	secondPath := writeTestFile(t, dir, "second.txt")
	blank := session.openUntitled()
	state, tabID := blank.Editor, session.tabFor(blank).id
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)

	if err := app.openDocument(nil, firstPath, "Open"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	first := session.activeDoc()

	if tabID == "" || session.tabFor(first).id != tabID || first != blank || first.Editor != state || state.Buffer.String() != "first.txt" {
		t.Fatal("Open must reuse the blank tab, document and editor")
	}
	buffer := state.Buffer
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("saved text")
	newPath := filepath.Join(dir, "renamed.txt")

	if err := app.queueSave(nil, first, newPath, ""); err != nil {
		t.Fatal(err)
	}
	if session.tabFor(first).id != tabID || session.byPath(firstPath) != nil || session.byPath(newPath) != first || first.IsDirty() {
		t.Fatal("Save As must update the path and mark the same document clean")
	}
	watch := session.watcher.entries[first]

	if watch == nil || watch.path != newPath {
		t.Fatal("Save As must watch the new path")
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("unsaved draft")

	if err := app.openDocument(nil, secondPath, "Open"); err != nil {
		t.Fatal(err)
	}
	second := session.activeDoc()
	target := session.tabFor(second)
	neighbor := session.openUntitled()

	if target.id == "" || target.id == tabID || !session.layout.split(session.tabFor(neighbor), target, splitRight) {
		t.Fatal("expected distinct tabs in the new split")
	}
	session.notify()
	tester.Frame()
	splitRoot := session.layout.visible()
	session.activate(first)
	tester.Frame()

	if err := app.queueSave(nil, first, secondPath, ""); err != nil {
		t.Fatal(err)
	}
	tester.Frame()

	if session.activeDoc() != second || !second.Editor.Focused() || session.layout.visible() != splitRoot || session.tabCount() != 3 {
		t.Fatal("Save As must reveal the background split and focus the target")
	}
	if data, err := os.ReadFile(secondPath); err != nil || string(data) != "second.txt" {
		t.Fatalf("colliding target = %q, %v", data, err)
	}
	if session.byPath(newPath) != first || first.Editor != state || state.Buffer != buffer || !first.IsDirty() || buffer.String() != "unsaved draft" {
		t.Fatal("the draft, path and editor must survive the collision")
	}
	session.reorder(session.tabFor(first), 2)
	session.activate(first)
	tester.Frame()
	tester.Key(ui.Cmd, ui.KeyZ)

	if session.watcher.entries[first] != watch || buffer.String() != "saved text" || first.IsDirty() {
		t.Fatal("remounting after reorder lost the file watch, undo history or saved baseline")
	}
}

// TestSaveAsInSymlinkDirectoryReopensExistingTab 验证通过软链接目录另存后再次打开能够复用原标签。
func TestSaveAsInSymlinkDirectoryReopensExistingTab(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "real")

	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(dir, "link")

	if err := os.Symlink(realDir, linkDir); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create a directory symlink: %v", err)
		}
		t.Fatal(err)
	}

	app, _ := newTestApp(t)
	session := app.session
	session.reset()
	doc := session.openUntitled()
	doc.Editor.Buffer.Set("saved text")
	linkPath := filepath.Join(linkDir, "notes.txt")
	err := app.queueSave(nil, doc, linkPath, "")

	if err != nil {
		t.Fatalf("SaveAs(%q): %v", linkPath, err)
	}

	other := session.openUntitled()
	other.Editor.Buffer.Set("another draft")

	for _, path := range []string{linkPath, filepath.Join(realDir, "notes.txt")} {
		session.activate(other)
		opened, err := session.open(path)

		if err != nil {
			t.Fatalf("Open(%q): %v", path, err)
		}
		if count := len(session.documents()); opened != doc || session.activeDoc() != doc || count != 2 {
			t.Fatalf("Open(%q) returned original document: %t, activated original: %t, tabs: %d (want 2)",
				path, opened == doc, session.activeDoc() == doc, count)
		}
	}
}

func TestEncodingAndLineEndingsPreserved(t *testing.T) {
	app, _ := newTestApp(t)
	session := app.session
	session.reset()
	dir := t.TempDir()

	// 混合行尾的字节应原样保留。
	mixedPath := filepath.Join(dir, "mixed.txt")
	mixedBytes := []byte("first\r\nsecond\nthird\r")

	if err := os.WriteFile(mixedPath, mixedBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := session.open(mixedPath)

	if err != nil {
		t.Fatal(err)
	}
	if label := text.LineEndingLabel(doc.Editor.Buffer); label != "Mixed" {
		t.Errorf("text.LineEndingLabel(mixed) = %q, want Mixed", label)
	}
	if err := app.saveDocument(nil, doc, ""); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(mixedPath)

	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(saved, mixedBytes) {
		t.Errorf("saved mixed EOL = %q, want %q", saved, mixedBytes)
	}

	// 按 GBK 重新打开文件，验证普通保存保留原始字节。
	gbkPath := filepath.Join(dir, "gbk.txt")
	// “你好”的 GBK 编码。
	gbkBytes := []byte{0xC4, 0xE3, 0xBA, 0xC3}

	if err := os.WriteFile(gbkPath, gbkBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	gbkDoc, err := session.open(gbkPath)

	if err != nil {
		t.Fatal(err)
	}
	if gbkDoc.Encoding != "ISO-8859-1" {
		t.Errorf("initial fallback encoding = %q, want ISO-8859-1", gbkDoc.Encoding)
	}
	if err := app.reopen(nil, gbkDoc, "GBK", "reopen"); err != nil {
		t.Fatalf("ReopenWithEncoding(GBK): %v", err)
	}
	if gbkDoc.Encoding != "GBK" || gbkDoc.Editor.Buffer.String() != "你好" {
		t.Errorf("after ReopenWithEncoding(GBK): enc=%q text=%q", gbkDoc.Encoding, gbkDoc.Editor.Buffer.String())
	}
	if err := app.saveDocument(nil, gbkDoc, ""); err != nil {
		t.Fatalf("Save GBK: %v", err)
	}
	savedGBK, _ := os.ReadFile(gbkPath)

	if !bytes.Equal(savedGBK, gbkBytes) {
		t.Errorf("saved GBK = %x, want %x", savedGBK, gbkBytes)
	}
}

// TestSaveAsWithEncodingCommitsAfterWrite 验证编码另存成功后才更新文档路径与格式。
func TestSaveAsWithEncodingCommitsAfterWrite(t *testing.T) {
	const original = "你好\r\nsecond\nthird\r"
	app, _ := newTestApp(t)
	session := app.session
	session.reset()
	doc, err := restoreTestDocument(session, text.Content{Text: original, Encoding: "UTF-8", Dirty: true}, "draft")

	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	path := filepath.Join(directory, "notes.txt")

	if err := app.queueSave(nil, doc, path, "ISO-8859-1"); err == nil {
		t.Fatal("SaveAsWithEncoding succeeded with unencodable text")
	}
	if err := app.queueSave(nil, doc, directory, "UTF-8 BOM"); err == nil {
		t.Fatal("SaveAsWithEncoding succeeded when the target was a directory")
	}
	if doc.Path != "" || text.EncodingLabel(doc) != "UTF-8" || !doc.IsDirty() || doc.Stamp != (text.Stamp{}) {
		t.Fatalf("failed SaveAsWithEncoding changed the document: %+v", doc)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unencodable text created the target: %v", err)
	}

	err = app.queueSave(nil, doc, path, "UTF-8 BOM")

	if err != nil || text.EncodingLabel(doc) != "UTF-8 BOM" || doc.IsDirty() {
		t.Fatalf("SaveAsWithEncoding = %v, document = %+v", err, doc)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "\xef\xbb\xbf"+original {
		t.Fatalf("encoded text = %q, %v; want %q", data, err, "\xef\xbb\xbf"+original)
	}
	info, err := os.Stat(path)

	if err != nil {
		t.Fatal(err)
	}
	if want := text.NewStamp(info, original, true); doc.Stamp != want {
		t.Errorf("saved stamp = %+v, want %+v", doc.Stamp, want)
	}
}

func TestUTF16SavePreservesBOMAndLeadingCharacter(t *testing.T) {
	for _, format := range []struct {
		encoding string
		prefix   string
		letter   string
	}{
		{encoding: "UTF-16 LE", prefix: "\xff\xfe", letter: "a\x00"},
		{encoding: "UTF-16 BE", prefix: "\xfe\xff", letter: "\x00a"},
	} {
		for _, testCase := range []struct {
			name   string
			bytes  string
			text   string
			hasBOM bool
		}{
			{name: "single BOM", bytes: format.prefix + format.letter, text: "a", hasBOM: true},
			{name: "leading U+FEFF", bytes: format.prefix + format.prefix + format.letter, text: "\ufeffa", hasBOM: true},
			{name: "without BOM", bytes: format.letter, text: "a"},
		} {
			t.Run(format.encoding+"/"+testCase.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "utf16.txt")

				if err := os.WriteFile(path, []byte(testCase.bytes), 0o600); err != nil {
					t.Fatal(err)
				}
				app, _ := newTestApp(t)
				session := app.session
				session.reset()
				doc, err := session.open(path)

				if err != nil {
					t.Fatal(err)
				}
				checkSave := func(operation string) {
					t.Helper()

					if doc.Encoding != format.encoding || doc.BOM != testCase.hasBOM || doc.Editor.Buffer.String() != testCase.text {
						t.Fatalf("%s: encoding=%q BOM=%v text=%q, want %q %v %q", operation,
							doc.Encoding, doc.BOM, doc.Editor.Buffer.String(), format.encoding, testCase.hasBOM, testCase.text)
					}
					if err := app.saveDocument(nil, doc, ""); err != nil {
						t.Fatal(err)
					}
					stored, err := os.ReadFile(path)

					if err != nil || string(stored) != testCase.bytes {
						t.Fatalf("%s then Save wrote %x, %v; want %x", operation, stored, err, testCase.bytes)
					}
				}
				if testCase.hasBOM {
					checkSave("Open")
				}
				if err := app.reopen(nil, doc, format.encoding, "reopen"); err != nil {
					t.Fatal(err)
				}
				checkSave("ReopenWithEncoding")
			})
		}
	}
}

func TestReopenAndDetectSavedUTF16WithoutBOM(t *testing.T) {
	const original = "a\r\n"

	for _, format := range []struct {
		encoding string
		bytes    string
	}{
		{encoding: "UTF-16 LE", bytes: "a\x00\r\x00\n\x00"},
		{encoding: "UTF-16 BE", bytes: "\x00a\x00\r\x00\n"},
	} {
		t.Run(format.encoding, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "notes.txt")

			if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			app, _ := newTestApp(t)
			session := app.session
			session.reset()
			doc, err := session.open(path)

			if err != nil {
				t.Fatal(err)
			}
			if err := app.saveDocument(nil, doc, format.encoding); err != nil {
				t.Fatal(err)
			}
			session.layout.close(session.tabFor(doc))
			doc, err = session.open(path)

			if err != nil {
				t.Fatal(err)
			}
			checkDocument := func(operation string) {
				t.Helper()

				if encoding, contents := text.EncodingLabel(doc), text.WithLineEndings(doc.Editor.Buffer); encoding != format.encoding || contents != original || doc.BOM {
					t.Errorf("%s: encoding=%q text=%q BOM=%t, want %q %q without BOM", operation, encoding, contents, doc.BOM, format.encoding, original)
				}
			}
			checkDocument("Open")

			if err := app.reopen(nil, doc, "UTF-8", "reopen"); err != nil {
				t.Fatal(err)
			}
			if err := app.detectActiveEncoding(nil); err != nil {
				t.Fatal(err)
			}
			checkDocument("DetectEncoding")

			if err := app.saveDocument(nil, doc, ""); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != format.bytes {
				t.Errorf("Save wrote %x, %v; want %x", data, err, format.bytes)
			}
		})
	}
}

// TestClosedDocumentCannotOverwriteFile 验证保存和另存都在写盘前拒绝已关闭的文档。
func TestClosedDocumentCannotOverwriteFile(t *testing.T) {
	directory := t.TempDir()
	original := filepath.Join(directory, "original.txt")
	target := filepath.Join(directory, "target.txt")

	for _, path := range []string{original, target} {
		if err := os.WriteFile(path, []byte("saved"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	app, _ := newTestApp(t)
	session := app.session
	session.reset()
	doc, err := session.open(original)

	if err != nil {
		t.Fatal(err)
	}
	doc.Editor.Buffer.Set("draft")

	session.layout.close(session.tabFor(doc))

	if err := app.saveDocument(nil, doc, ""); !errors.Is(err, errDocumentNotOpen) {
		t.Errorf("Save = %v, want %v", err, errDocumentNotOpen)
	}
	if err := app.queueSave(nil, doc, target, ""); !errors.Is(err, errDocumentNotOpen) {
		t.Errorf("SaveAs = %v, want %v", err, errDocumentNotOpen)
	}
	for _, path := range []string{original, target} {
		if data, err := os.ReadFile(path); err != nil || string(data) != "saved" {
			t.Errorf("file %q after rejected save = (%q, %v)", path, data, err)
		}
	}
}
