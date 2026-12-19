package text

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
		Stamp:         NewStamp(nil, baseline, false),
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
