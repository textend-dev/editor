package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestDockTabs 验证菜单跟随侧栏顺序，区分未命名草稿并标记活动标签。
func TestDockTabs(t *testing.T) {
	app, _ := newTestApp(t)

	if app.dockMenu() != nil {
		t.Fatal("a single tab should use the system window item")
	}
	app.openFiles("", writeTestFile(t, t.TempDir(), "notes.txt"))
	file := app.session.activeDoc()

	if err := app.newFile(nil); err != nil {
		t.Fatal(err)
	}
	app.session.activeDoc().Editor.Buffer.Set("draft")

	if err := app.newFile(nil); err != nil {
		t.Fatal(err)
	}
	app.session.reorder(app.session.tabFor(file), 3)
	items := app.dockMenu().Items()

	if len(items) != 3 || items[0].Label != "Untitled 1 *" || items[1].Label != "Untitled 2" ||
		items[2].Label != "notes.txt" || items[2].ToolTip != file.Path {
		t.Fatalf("unexpected Dock menu: %+v", items)
	}
	if items[0].Checked || !items[1].Checked || items[2].Checked {
		t.Fatal("expected only the active tab to be checked")
	}
}

func TestLastBlankTabLifecycle(t *testing.T) {
	app, dialogs := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Frame()

	if len(app.session.documents()) != 1 {
		t.Fatalf("initial tabs = %d, want 1", len(app.session.documents()))
	}

	// 最后一个空白 Untitled 点击关闭按钮不应关闭。
	if err := tester.Click("Close Tab"); err != nil {
		t.Fatal(err)
	}
	if len(app.session.documents()) != 1 || !app.session.activeDoc().IsBlankUntitled() {
		t.Fatalf("after clicking Close tab on last blank untitled: tabs=%d", len(app.session.documents()))
	}

	// 关闭最后一个有内容的标签并放弃修改后，应自动补一个空白标签。
	app.session.activeDoc().Editor.Buffer.Set("non-empty")
	dialogs.closeChoices = []closeChoice{closeDontSave}
	tester.Frame()

	if err := tester.Click("Close Tab"); err != nil {
		t.Fatal(err)
	}
	if len(app.session.documents()) != 1 || !app.session.activeDoc().IsBlankUntitled() {
		t.Fatalf("after closing last dirty tab, expected 1 fresh blank untitled, got tabs=%d", len(app.session.documents()))
	}
}

func TestSwitchingDocumentsPreservesEditorState(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)

	first := app.session.activeDoc()
	state, buffer := first.Editor, first.Editor.Buffer
	tester.Type("first")
	selection := state.Selection()

	tester.Key(ui.Cmd, ui.KeyT)
	second := app.session.activeDoc()

	if second == first || second.Editor == state || second.Editor.Buffer == buffer {
		t.Fatal("new tab did not get its own document, editor and buffer")
	}
	tester.Type("second")

	app.session.activate(first)
	tester.Frame()

	if first.Editor != state || first.Editor.Buffer != buffer || state.Selection() != selection {
		t.Fatal("switching back lost the original editor, buffer or selection")
	}
	if !tester.Focused("Textend editor") {
		t.Fatal("activated editor did not regain focus")
	}
	tester.Key(ui.Cmd, ui.KeyZ)

	if got := buffer.String(); got != "" {
		t.Errorf("first text after undo = %q, want empty", got)
	}
	if got := second.Editor.Buffer.String(); got != "second" {
		t.Errorf("undo affected second text = %q", got)
	}
}

func TestCloseTabsBelowWithCancel(t *testing.T) {
	app, dialogs := newTestApp(t)
	dir := t.TempDir()

	for _, name := range []string{"one.txt", "two.txt", "three.txt"} {
		path := filepath.Join(dir, name)

		if err := os.WriteFile(path, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := app.session.open(path); err != nil {
			t.Fatal(err)
		}
	}
	docs := app.session.documents()

	if len(docs) != 3 {
		t.Fatalf("len(tabs) = %d, want 3", len(docs))
	}

	// 修改 two.txt 后不保存，测试 Close Below 在 Cancel 时中止后续关闭。
	docs[1].Editor.Buffer.Set("dirty two")
	dialogs.closeChoices = []closeChoice{closeCancel}

	if err := app.closeTabsBelow(nil, app.session.tabFor(docs[0])); err != nil {
		t.Fatal(err)
	}
	if len(app.session.documents()) != 3 {
		t.Fatalf("after Cancel in closeTabsBelow, len(tabs) = %d, want 3", len(app.session.documents()))
	}

	dialogs.closeChoices = []closeChoice{closeDontSave}

	if err := app.closeTabsBelow(nil, app.session.tabFor(docs[0])); err != nil {
		t.Fatal(err)
	}
	if len(app.session.documents()) != 1 || documentTitle(app.session.documents()[0]) != "one.txt" {
		t.Fatalf("after closeTabsBelow Don't Save: tabs = %d", len(app.session.documents()))
	}
}

func TestClosingBackgroundDirtyTabRestoresActiveTab(t *testing.T) {
	const originalText, draftText = "original", "unsaved draft"

	for _, testCase := range []struct {
		name     string
		choice   closeChoice
		wantDisk string
	}{
		{"Don't Save", closeDontSave, originalText},
		{"Save", closeSave, draftText},
		{"Cancel", closeCancel, originalText},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			directory := t.TempDir()

			for _, name := range []string{"first.txt", "second.txt", "third.txt"} {
				path := filepath.Join(directory, name)

				if err := os.WriteFile(path, []byte(originalText), 0o600); err != nil {
					t.Fatal(err)
				}
				if _, err := app.session.open(path); err != nil {
					t.Fatal(err)
				}
			}
			documents := app.session.documents()
			original, background := documents[0], documents[1]
			background.Editor.Buffer.Set(draftText)
			dialogs.closeChoices = []closeChoice{testCase.choice}
			dialogs.beforeClose = func(name string) {
				if name != documentTitle(background) || app.session.activeDoc() != background {
					t.Errorf("close prompt for %q should activate %q", name, documentTitle(background))
				}
			}

			tester := ui.NewTester(app.View, 900, 600)
			t.Cleanup(tester.Close)

			if err := tester.Click(documentTitle(original)); err != nil {
				t.Fatal(err)
			}
			if app.session.activeDoc() != original {
				t.Fatalf("expected %q to be active before Close", documentTitle(original))
			}
			neighbor := documents[2]
			onChange := app.session.changed
			app.session.changed = func() {
				onChange()

				if app.session.activeDoc() == neighbor {
					t.Errorf("closing the background tab activated neighbor %q", documentTitle(neighbor))
				}
			}
			if err := tester.RightClick(documentTitle(background)); err != nil {
				t.Fatal(err)
			}
			if err := tester.ChooseMenuItem("Close"); err != nil {
				t.Fatal(err)
			}
			if len(dialogs.closeChoices) != 0 {
				t.Fatal("closing the dirty tab should prompt")
			}
			wantActive := original
			isCanceled := testCase.choice == closeCancel

			if isCanceled {
				wantActive = background

				if background.Editor.Buffer.String() != draftText || !background.IsDirty() {
					t.Error("Cancel should preserve unsaved edits")
				}
			}
			if app.session.contains(background) != isCanceled {
				t.Errorf("background tab should remain open only after Cancel")
			}
			active := app.session.activeDoc()

			if active == nil {
				t.Fatalf("no active tab after Close, want %q", documentTitle(wantActive))
			}
			if active != wantActive {
				t.Errorf("active tab after Close = %q, want %q", documentTitle(active), documentTitle(wantActive))
			}
			if data, err := os.ReadFile(background.Path); err != nil || string(data) != testCase.wantDisk {
				t.Errorf("disk after Close = (%q, %v), want %q", data, err, testCase.wantDisk)
			}
		})
	}
}

func TestClosingTabsPreservesEditorScroll(t *testing.T) {
	for _, testCase := range []struct {
		name            string
		isClosingActive bool
		isCanceled      bool
	}{
		{name: "close active and return to neighbor", isClosingActive: true},
		{name: "close background"},
		{name: "cancel close", isCanceled: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			directory := t.TempDir()

			for _, name := range []string{"first.txt", "second.txt"} {
				path := filepath.Join(directory, name)

				if err := os.WriteFile(path, []byte(strings.Repeat("line\n", 400)), 0o600); err != nil {
					t.Fatal(err)
				}
				if _, err := app.session.open(path); err != nil {
					t.Fatal(err)
				}
			}
			documents := app.session.documents()
			first, second := documents[0], documents[1]
			tester := ui.NewTester(app.View, 900, 600)
			t.Cleanup(tester.Close)

			if err := tester.Click(documentTitle(first)); err != nil {
				t.Fatal(err)
			}
			if testCase.isCanceled {
				tester.Type("draft ")
				dialogs.closeChoices = []closeChoice{closeCancel}
			}
			tester.Scroll(ui.Point{X: 450, Y: 280}, 0, 1000)
			scroll, cursor := first.Editor.ScrollY(), first.Editor.CursorPos()

			if scroll <= first.Editor.ViewportHeight() || cursor.Line != 0 {
				t.Fatalf("expected first-line caret outside the viewport, got cursor %+v and scroll %g", cursor, scroll)
			}

			switch {
			case testCase.isCanceled:
				tester.Key(ui.Cmd, ui.KeyW)

				if len(dialogs.closeChoices) != 0 || !first.IsDirty() {
					t.Fatal("Cancel should keep the original dirty tab open")
				}
			case testCase.isClosingActive:
				if err := tester.Click(documentTitle(second)); err != nil {
					t.Fatal(err)
				}
				tester.Key(ui.Cmd, ui.KeyW)
			default:
				if err := tester.RightClick(documentTitle(second)); err != nil {
					t.Fatal(err)
				}
				if err := tester.ChooseMenuItem("Close"); err != nil {
					t.Fatal(err)
				}
			}
			if app.session.activeDoc() != first || app.session.contains(second) != testCase.isCanceled {
				t.Fatal("close action did not leave the expected open and active tabs")
			}
			if !tester.Focused("Textend editor") {
				t.Error("editor should have focus after the close action")
			}
			if got := first.Editor.ScrollY(); got != scroll {
				t.Errorf("editor scroll after close action = %g, want %g", got, scroll)
			}
		})
	}
}

func TestTabSidebarDragReorder(t *testing.T) {
	app, _ := newTestApp(t)
	dir := t.TempDir()

	for _, name := range []string{"first.txt", "second.txt", "third.txt"} {
		path := filepath.Join(dir, name)

		if err := os.WriteFile(path, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := app.session.open(path); err != nil {
			t.Fatal(err)
		}
	}

	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Frame()

	firstRect, hasFirstTab := tester.Find("first.txt")
	thirdRect, hasThirdTab := tester.Find("third.txt")

	if !hasFirstTab || !hasThirdTab {
		t.Fatalf("Find tabs: first=%v third=%v", hasFirstTab, hasThirdTab)
	}

	start := ui.Point{X: firstRect.X + 20, Y: firstRect.Y + firstRect.H/2}
	tester.MoveTo(start)

	if got := tester.Cursor(); got != style.CursorPointer {
		t.Errorf("hover tab cursor = %v, want %v", got, style.CursorPointer)
	}

	// 拖到第三行下半部，插在该标签之后。
	target := ui.Point{X: thirdRect.X + 20, Y: thirdRect.Y + thirdRect.H}
	tester.Press(start, 0)
	tester.MoveTo(ui.Point{X: start.X, Y: start.Y + 8})
	tester.MoveTo(target)
	tester.Release(target)

	docs := app.session.documents()
	got := []string{documentTitle(docs[0]), documentTitle(docs[1]), documentTitle(docs[2])}

	if got[0] != "second.txt" || got[1] != "third.txt" || got[2] != "first.txt" {
		t.Fatalf("after drag reorder, tabs = %v, want [second.txt third.txt first.txt]", got)
	}

	// 越过列表上边缘松手，插到首位。
	secondRowRect, _ := tester.Find("third.txt")
	start = ui.Point{X: secondRowRect.X + 20, Y: secondRowRect.Y + secondRowRect.H/2}
	target = ui.Point{X: start.X, Y: -20}
	tester.Press(start, 0)
	tester.MoveTo(ui.Point{X: start.X, Y: start.Y - 10})
	tester.MoveTo(target)
	tester.Release(target)

	docs = app.session.documents()
	got = []string{documentTitle(docs[0]), documentTitle(docs[1]), documentTitle(docs[2])}

	if got[0] != "third.txt" || got[1] != "second.txt" || got[2] != "first.txt" {
		t.Fatalf("after drop above first tab, tabs = %v, want [third.txt second.txt first.txt]", got)
	}

	// 拖动时窗口失焦，原顺序不变。
	secondRowRect, _ = tester.Find("second.txt")
	start = ui.Point{X: secondRowRect.X + 20, Y: secondRowRect.Y + secondRowRect.H/2}
	tester.Press(start, 0)
	tester.MoveTo(ui.Point{X: start.X, Y: start.Y + 15})
	tester.SetFocused(false)
	tester.SetFocused(true)
	docs = app.session.documents()
	got = []string{documentTitle(docs[0]), documentTitle(docs[1]), documentTitle(docs[2])}

	if got[0] != "third.txt" || got[1] != "second.txt" || got[2] != "first.txt" {
		t.Errorf("canceled drag on window blur should not reorder tabs, got %v", got)
	}
}
