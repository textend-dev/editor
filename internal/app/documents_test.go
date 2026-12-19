package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui/editor"
	"github.com/xueelf/textend/internal/text"
)

// newDocumentSession 为每份测试文档创建独立的编辑器状态。
func newDocumentSession() *session {
	return &session{newEditor: func() *editor.State { return &editor.State{} }}
}

func TestRestoreDoesNotSwallowBlankUntitled(t *testing.T) {
	session := newDocumentSession()
	file := filepath.Join(t.TempDir(), "clean.txt")

	if err := os.WriteFile(file, []byte("clean content\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	blank := &tab{id: "blank"}
	restored := &tab{id: "file"}
	session.layout.add(blank)
	session.layout.add(restored)

	if _, err := session.restoreDocument(text.Content{Encoding: "UTF-8"}, blank); err != nil {
		t.Fatalf("Restore blank untitled: %v", err)
	}
	if _, err := session.restoreDocument(text.Content{Path: file, Encoding: "UTF-8", Text: "clean content\n"}, restored); err != nil {
		t.Fatalf("Restore clean file: %v", err)
	}

	docs := session.documents()

	if len(docs) != 2 {
		t.Fatalf("len(documents()) = %d, want 2 (blank untitled must not be swallowed)", len(docs))
	}
	if session.tabFor(docs[0]).id != "blank" || session.tabFor(docs[1]).id != "file" {
		t.Fatal("restored tabs must retain their original IDs")
	}
	if !docs[0].IsBlankUntitled() || docs[0].DisplayName != "Untitled" {
		t.Errorf("tabs[0] = %+v, want blank untitled", docs[0])
	}
	if docs[1].DisplayName != "clean.txt" {
		t.Errorf("restored file name = %q, want clean.txt", docs[1].DisplayName)
	}
	if docs[1].Editor.Buffer.String() != "clean content\n" {
		t.Errorf("tabs[1] text = %q, want %q", docs[1].Editor.Buffer.String(), "clean content\n")
	}
}

func TestReorderTabs(t *testing.T) {
	session := newDocumentSession()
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

	// 将第一个标签 a.txt 移到末尾。
	session.reorder(session.layout.tabs()[0], 3)
	docs := session.documents()
	got := []string{docs[0].DisplayName, docs[1].DisplayName, docs[2].DisplayName}
	if got[0] != "b.txt" || got[1] != "c.txt" || got[2] != "a.txt" {
		t.Errorf("after moving the first tab to the end, tabs = %v, want [b.txt c.txt a.txt]", got)
	}
}

func TestOpenAndSaveAsKeepDocumentIdentity(t *testing.T) {
	session := newDocumentSession()
	dir, err := filepath.EvalSymlinks(t.TempDir())

	if err != nil {
		t.Fatal(err)
	}
	firstPath := filepath.Join(dir, "first.txt")
	secondPath := filepath.Join(dir, "second.txt")

	for path, text := range map[string]string{firstPath: "first", secondPath: "second"} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	blank := session.openUntitled()
	state, tabID := blank.Editor, session.tabFor(blank).id
	first, err := session.open(firstPath)

	if err != nil {
		t.Fatal(err)
	}
	if tabID == "" || session.tabFor(first).id != tabID {
		t.Fatalf("opening a file changed the blank tab ID from %q to %q", tabID, session.tabFor(first).id)
	}
	if first != blank || first.Editor != state || first.Editor.Buffer.String() != "first" {
		t.Fatal("Open must reuse the active blank document and its editor")
	}
	buffer := first.Editor.Buffer

	second, err := session.open(secondPath)

	if err != nil {
		t.Fatal(err)
	}
	if session.tabFor(second).id == "" || session.tabFor(second).id == tabID {
		t.Fatal("opening another file must allocate a distinct tab ID")
	}
	session.activate(first)
	buffer.Set("unsaved first")
	saved, alreadyOpen, err := session.saveAs(first, secondPath, "")

	if err != nil || !alreadyOpen || saved != second || session.activeDoc() != second {
		t.Fatalf("SaveAs collision = (%v, %v, %v), active = %v", saved, alreadyOpen, err, session.activeDoc())
	}
	if data, err := os.ReadFile(secondPath); err != nil || string(data) != "second" {
		t.Fatalf("colliding target = %q, %v", data, err)
	}
	if session.byPath(firstPath) != first || first.Editor != state || first.Editor.Buffer != buffer || !first.IsDirty() {
		t.Fatal("SaveAs collision must preserve the original document, state and dirty buffer")
	}

	newPath := filepath.Join(dir, "renamed.txt")
	saved, alreadyOpen, err = session.saveAs(first, newPath, "")

	if err != nil || alreadyOpen || saved != first {
		t.Fatalf("SaveAs new path = (%v, %v, %v)", saved, alreadyOpen, err)
	}
	if session.tabFor(first).id != tabID || session.byPath(firstPath) != nil || session.byPath(newPath) != first || !session.contains(first) {
		t.Fatal("SaveAs must update the path and preserve the document identity")
	}
	if first.Editor != state || first.Editor.Buffer != buffer || first.IsDirty() {
		t.Fatal("SaveAs must preserve the state and keep the saved buffer clean")
	}
}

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

	session := newDocumentSession()
	doc := session.openUntitled()
	doc.Editor.Buffer.Set("saved text")
	linkPath := filepath.Join(linkDir, "notes.txt")
	saved, alreadyOpen, err := session.saveAs(doc, linkPath, "")

	if err != nil || alreadyOpen || saved != doc {
		t.Fatalf("SaveAs(%q) returned original document: %t, already open: %t, error: %v",
			linkPath, saved == doc, alreadyOpen, err)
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
	session := newDocumentSession()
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
	if err := session.save(doc, ""); err != nil {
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
	// "你好" 的 GBK 字节：C4 E3 BA C3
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
	if err := gbkDoc.ReopenWithEncoding("GBK"); err != nil {
		t.Fatalf("ReopenWithEncoding(GBK): %v", err)
	}
	if gbkDoc.Encoding != "GBK" || gbkDoc.Editor.Buffer.String() != "你好" {
		t.Errorf("after ReopenWithEncoding(GBK): enc=%q text=%q", gbkDoc.Encoding, gbkDoc.Editor.Buffer.String())
	}
	if err := session.save(gbkDoc, ""); err != nil {
		t.Fatalf("Save GBK: %v", err)
	}
	savedGBK, _ := os.ReadFile(gbkPath)

	if !bytes.Equal(savedGBK, gbkBytes) {
		t.Errorf("saved GBK = %x, want %x", savedGBK, gbkBytes)
	}
}

func TestSaveAsWithEncodingCommitsAfterWrite(t *testing.T) {
	const original = "你好\r\nsecond\nthird\r"
	session := newDocumentSession()
	draft := &tab{id: "draft"}
	session.layout.add(draft)
	doc, err := session.restoreDocument(text.Content{Text: original, Encoding: "UTF-8", Dirty: true}, draft)

	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	path := filepath.Join(directory, "notes.txt")

	if _, _, err := session.saveAs(doc, path, "ISO-8859-1"); err == nil {
		t.Fatal("SaveAsWithEncoding succeeded with unencodable text")
	}
	if _, _, err := session.saveAs(doc, directory, "UTF-8 BOM"); err == nil {
		t.Fatal("SaveAsWithEncoding succeeded when the target was a directory")
	}
	if doc.Path != "" || text.EncodingLabel(doc) != "UTF-8" || !doc.IsDirty() || doc.Stamp != (text.Stamp{}) {
		t.Fatalf("failed SaveAsWithEncoding changed the document: %+v", doc)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unencodable text created the target: %v", err)
	}

	saved, alreadyOpen, err := session.saveAs(doc, path, "UTF-8 BOM")

	if err != nil || alreadyOpen || saved != doc || text.EncodingLabel(doc) != "UTF-8 BOM" || doc.IsDirty() {
		t.Fatalf("SaveAsWithEncoding = (%p, %t, %v), document = %+v", saved, alreadyOpen, err, doc)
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
				session := newDocumentSession()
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
					if err := session.save(doc, ""); err != nil {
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
				if err := doc.ReopenWithEncoding(format.encoding); err != nil {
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
			session := newDocumentSession()
			doc, err := session.open(path)

			if err != nil {
				t.Fatal(err)
			}
			if err := session.save(doc, format.encoding); err != nil {
				t.Fatal(err)
			}
			if !session.layout.close(session.tabFor(doc)) {
				t.Fatal("close failed")
			}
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

			if err := doc.ReopenWithEncoding("UTF-8"); err != nil {
				t.Fatal(err)
			}
			if err := doc.ReopenWithEncoding(""); err != nil {
				t.Fatal(err)
			}
			checkDocument("DetectEncoding")

			if err := session.save(doc, ""); err != nil {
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
	session := newDocumentSession()
	doc, err := session.open(original)

	if err != nil {
		t.Fatal(err)
	}
	doc.Editor.Buffer.Set("draft")

	if !session.layout.close(session.tabFor(doc)) {
		t.Fatal("close failed")
	}
	if err := session.save(doc, ""); !errors.Is(err, errDocumentNotOpen) {
		t.Errorf("Save = %v, want %v", err, errDocumentNotOpen)
	}
	if _, _, err := session.saveAs(doc, target, ""); !errors.Is(err, errDocumentNotOpen) {
		t.Errorf("SaveAs = %v, want %v", err, errDocumentNotOpen)
	}
	for _, path := range []string{original, target} {
		if data, err := os.ReadFile(path); err != nil || string(data) != "saved" {
			t.Errorf("file %q after rejected save = (%q, %v)", path, data, err)
		}
	}
}
