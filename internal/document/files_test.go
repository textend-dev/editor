package document

import (
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

// TestIsDirtyComparesOriginalLineEndings 验证逐行行尾也参与未保存判断。
func TestIsDirtyComparesOriginalLineEndings(t *testing.T) {
	const baseline = "first\r\nsecond\nthird\r"
	doc := Document{
		Path:          "sample.txt",
		Editor:        &editor.State{Buffer: editor.NewBuffer("first\nsecond\nthird\n")},
		Stamp:         NewFileStamp(nil, baseline, false),
		IsMarkedDirty: true,
	}

	if !doc.IsDirty() {
		t.Fatal("different per-line endings must stay dirty")
	}
	doc.Editor.Buffer = editor.NewBuffer(baseline)
	doc.Editor.Buffer.Edit(editor.Edit{Start: 0, End: 5, Text: "other"})
	doc.Editor.Buffer.Edit(editor.Edit{Start: 0, End: 5, Text: "first"})

	if doc.IsDirty() || doc.Editor.Buffer.Modified() {
		t.Fatal("matching per-line endings and text should update the clean baseline")
	}
}

// TestDetectUTF8WithSingleNUL 验证单个空字节不会导致 UTF-8 被误判。
func TestDetectUTF8WithSingleNUL(t *testing.T) {
	const text = "\x00abc"

	if decoded, encoding, hasBOM := decodeDocument([]byte(text)); decoded != text || encoding != "UTF-8" || hasBOM {
		t.Errorf("decodeDocument(%q) = (%q, %q, %t), want UTF-8 text without BOM", text, decoded, encoding, hasBOM)
	}
}
