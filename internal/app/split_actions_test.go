package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// openSplitTabs 创建三个标签的嵌套分屏，后面跟一个独立标签，便于检查操作范围。
func openSplitTabs(t *testing.T, app *App) []*tab {
	t.Helper()
	directory := t.TempDir()

	for _, name := range []string{"first.txt", "middle.txt", "last.txt", "other.txt"} {
		if _, err := app.session.open(writeTestFile(t, directory, name)); err != nil {
			t.Fatal(err)
		}
	}
	layout := &app.session.layout
	items := layout.tabs()
	layout.split(items[1], items[0], splitRight)
	layout.split(items[2], items[1], splitBottom)
	return items
}

// TestSplitCloseFocusedTab 取消关闭后保持布局，确认后只关闭当前标签，焦点留在组内。
func TestSplitCloseFocusedTab(t *testing.T) {
	app, dialogs := newTestApp(t)
	items := openSplitTabs(t, app)
	layout := &app.session.layout
	root := layout.visible()
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Type("draft ")
	dialogs.closeChoices = []closeChoice{closeCancel, closeDontSave}
	tester.Key(ui.Cmd, ui.KeyW)

	if layout.visible() != root || layout.current() != items[2] || !items[2].document().IsDirty() || !items[2].document().Editor.Focused() {
		t.Fatal("canceling close changed the split, active pane or draft")
	}
	tester.Key(ui.Cmd, ui.KeyW)

	if layout.current() != items[1] || !items[1].document().Editor.Focused() || layout.visible().split == nil ||
		!slices.Equal(layout.tabs(), []*tab{items[0], items[1], items[3]}) {
		t.Fatal("closing the last pane should focus the preceding member of the same split")
	}
}

// TestSplitCloseSaveFailure 保存失败时保留分屏、草稿、焦点和选区。
func TestSplitCloseSaveFailure(t *testing.T) {
	app, dialogs := newTestApp(t)
	layout := &app.session.layout

	if _, err := app.session.open(writeTestFile(t, t.TempDir(), "first.txt")); err != nil {
		t.Fatal(err)
	}
	first := layout.current()
	app.session.openUntitled()
	draft := layout.current()
	layout.split(draft, first, splitRight)
	root := layout.visible()
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Type("unsaved")
	tester.Key(ui.Cmd, ui.KeyA)
	dialogs.closeChoices = []closeChoice{closeSave}
	dialogs.savePath = t.TempDir()
	tester.Key(ui.Cmd, ui.KeyW)
	doc := draft.document()

	if len(dialogs.errors) != 1 || layout.visible() != root || layout.current() != draft ||
		!doc.IsDirty() || !doc.Editor.Focused() || doc.Editor.SelectedText() != "unsaved" {
		t.Fatalf("failed save did not retain the split and its draft, errors: %v", dialogs.errors)
	}
}
