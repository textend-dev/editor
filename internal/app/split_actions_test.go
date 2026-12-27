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

// TestSplitTabMenu 检查菜单以右键目标为准，调整其余标签时保留焦点、选区和草稿。
func TestSplitTabMenu(t *testing.T) {
	app, _ := newTestApp(t)
	items := openSplitTabs(t, app)
	first, middle, last, other := items[0], items[1], items[2], items[3]
	layout := &app.session.layout
	layout.activate(first)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Type("draft ")
	tester.Key(ui.Cmd, ui.KeyA)
	doc := first.document()
	selection := doc.Editor.Selection()
	checkFocus := func() {
		t.Helper()

		if layout.current() != first || !doc.Editor.Focused() || doc.Editor.Selection() != selection ||
			doc.Editor.SelectedText() != "draft first.txt" || !doc.IsDirty() || !doc.Editor.Buffer.CanUndo() {
			t.Fatal("split action lost the focused document, its selection or its undo history")
		}
	}

	if err := tester.RightClick("other.txt"); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(tester.Menu(), "Remove from Split") || slices.Contains(tester.Menu(), "Unsplit") {
		t.Fatalf("standalone tab menu: %q", tester.Menu())
	}
	tester.CloseMenu()

	if err := tester.RightClick("middle.txt"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(tester.Menu(), "Unsplit") {
		t.Fatalf("nested split menu: %q", tester.Menu())
	}
	for _, action := range tester.SystemMenu().Items {
		if (action.Label == "Remove from Split" || action.Label == "Unsplit") && action.Accelerator != "" {
			t.Fatalf("unexpected default shortcut for %q: %q", action.Label, action.Accelerator)
		}
	}
	if err := tester.ChooseMenuItem("Remove from Split"); err != nil {
		t.Fatal(err)
	}
	checkFocus()

	if layout.groupFor(first) != layout.groupFor(last) || layout.groupFor(middle).root.tab != middle ||
		!slices.Equal(layout.tabs(), []*tab{first, last, middle, other}) {
		t.Fatal("removing the middle tab should keep the other two panes together")
	}
	if err := tester.RightClick("last.txt"); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(tester.Menu(), "Remove from Split") {
		t.Fatalf("two-pane split menu: %q", tester.Menu())
	}
	if err := tester.ChooseMenuItem("Unsplit"); err != nil {
		t.Fatal(err)
	}
	checkFocus()

	if len(layout.groups) != 4 || layout.visible().tab != first {
		t.Fatal("unsplitting should display the original active tab on its own")
	}
}

// TestSplitBackgroundMenu 中文菜单解除后台分屏时，仍由当前标签接收输入。
func TestSplitBackgroundMenu(t *testing.T) {
	app, _ := newTestApp(t)
	items := openSplitTabs(t, app)
	layout := &app.session.layout
	other := items[3]
	layout.activate(other)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	installChinesePack(t)
	tester.SetLocale("zh")
	defer tester.SetLocale("")

	if err := tester.RightClick("first.txt"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(tester.Menu(), "移出分屏") {
		t.Fatalf("中文分屏菜单中缺少移出分屏: %q", tester.Menu())
	}
	if err := tester.ChooseMenuItem("解除分屏"); err != nil {
		t.Fatal(err)
	}
	tester.Type("draft ")

	if len(layout.groups) != 4 || !slices.Equal(layout.tabs(), items) || layout.current() != other || other.document().Editor.Buffer.String() != "draft other.txt" {
		t.Fatal("解除后台分屏改变了标签顺序或键盘焦点")
	}
}

// TestSplitPalette 命令面板以焦点标签为准，按当前组合提供操作。
func TestSplitPalette(t *testing.T) {
	app, _ := newTestApp(t)
	items := openSplitTabs(t, app)
	layout := &app.session.layout
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("split")

	if !tester.HasExactText("remove-from-split") || !tester.HasExactText("unsplit") {
		t.Fatalf("nested split commands: %q", tester.Texts())
	}
	if err := tester.Click("remove-from-split"); err != nil {
		t.Fatal(err)
	}
	if layout.visible().tab != items[2] || !items[2].document().Editor.Focused() {
		t.Fatal("the removed tab should retain focus in its own view")
	}
	if err := tester.Click("first.txt"); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("split")

	if tester.HasExactText("remove-from-split") || !tester.HasExactText("unsplit") {
		t.Fatalf("two-pane split commands: %q", tester.Texts())
	}
	tester.Key(0, ui.KeyEnter)

	if layout.visible().tab != items[0] || !items[0].document().Editor.Focused() || len(app.resolvePalette("split", app.paletteContext()).Items) != 0 {
		t.Fatal("unsplit should return focus to a standalone tab with no split commands")
	}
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
