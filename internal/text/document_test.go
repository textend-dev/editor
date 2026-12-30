package text

import (
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

// TestIsDirtyComparesOriginalLineEndings 仅行尾不同也算修改，恢复原文后同步清除缓冲区的修改标记。
func TestIsDirtyComparesOriginalLineEndings(t *testing.T) {
	const baseline = "first\r\nsecond\nthird\r"
	doc := Document{Editor: &editor.State{}}
	doc.Load(Content{
		Path:  "sample.txt",
		Text:  "first\nsecond\nthird\n",
		Stamp: NewStamp(nil, baseline, false),
		Dirty: true,
	}, nil)

	if !doc.IsDirty() {
		t.Fatal("different per-line endings must stay dirty")
	}
	buffer := doc.Editor.Buffer
	buffer.EditWithLineEndings(editor.Edit{End: buffer.Len(), Text: baseline})

	if doc.IsDirty() || buffer.Modified() {
		t.Fatal("matching per-line endings and text should update the clean baseline")
	}
	if !buffer.Undo() || !doc.IsDirty() || !buffer.Redo() || doc.IsDirty() {
		t.Fatal("undo and redo should compare against the restored line endings")
	}
}

// TestDraftDirtyCheck 同一草稿重复查询不再分配摘要缓冲区。磁盘基线变化时，即使正文没变也要重新核对。
func TestDraftDirtyCheck(t *testing.T) {
	doc := Document{Editor: &editor.State{}}
	doc.Load(Content{Path: "sample.txt", Text: "draft", Stamp: NewStamp(nil, "saved", false), Dirty: true}, nil)

	if !doc.IsDirty() {
		t.Fatal("restored draft should differ from disk")
	}
	allocs := testing.AllocsPerRun(10, func() {
		if !doc.IsDirty() {
			t.Fatal("unchanged draft should remain dirty")
		}
	})

	if allocs != 0 {
		t.Fatalf("repeated dirty check allocated %v times", allocs)
	}
	doc.SyncDiskStamp(NewStamp(nil, "draft", false))

	if doc.IsDirty() || doc.IsMarkedDirty {
		t.Fatal("matching disk contents should clear the draft without an edit")
	}
}
