package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/locales"
)

// TestSplitEditorFocusAndBlankReuse 验证点击跨栏移动键盘焦点，空白页换入文件后仍编辑同一个区域。
func TestSplitEditorFocusAndBlankReuse(t *testing.T) {
	app, dialogs := newTestApp(t)
	layout := &app.session.layout
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	left := layout.current()
	tester.Type("left")
	tester.Key(ui.Cmd, ui.KeyN)
	right := layout.current()

	if !layout.split(right, left, splitRight) {
		t.Fatal("failed to split the blank tab beside the edited document")
	}
	app.session.notify()
	tester.Frame()
	root := layout.visible()
	leftState, rightState := left.document().Editor, right.document().Editor
	leftBuffer, blankBuffer := leftState.Buffer, rightState.Buffer
	rightID := right.id
	var panes []ui.Rect

	for _, item := range tester.AccessAll() {
		if item.Name == locales.EditorLabel() {
			panes = append(panes, item.Bounds)
		}
	}
	if len(panes) != 2 || panes[0].W == 0 || panes[0].H == 0 || panes[1].W == 0 || panes[1].H == 0 || panes[0].X+panes[0].W > panes[1].X {
		t.Fatalf("expected two mounted editors side by side, got %v", panes)
	}
	checkFocus := func(want *tab) {
		t.Helper()

		if layout.visible() != root || layout.current() != want || leftState.Focused() != (want == left) || rightState.Focused() != (want == right) {
			t.Fatalf("expected focus on %q without remounting, current=%v left=%t right=%t", want.id, layout.current(), leftState.Focused(), rightState.Focused())
		}
	}
	checkFocus(right)
	tester.ClickAt(ui.Point{X: panes[0].X + panes[0].W/2, Y: panes[0].Y + 12})
	checkFocus(left)
	tester.Type(" draft")
	tester.Key(ui.Cmd, ui.KeyA)
	selection := leftState.Selection()

	if leftState.SelectedText() != "left draft" || blankBuffer.Len() != 0 {
		t.Fatal("typing after the first click must edit only the left document")
	}
	tester.ClickAt(ui.Point{X: panes[1].X + panes[1].W/2, Y: panes[1].Y + 12})
	checkFocus(right)
	tester.Type("temporary")
	tester.Key(ui.Cmd, ui.KeyZ)

	if blankBuffer.Len() != 0 || !blankBuffer.CanRedo() {
		t.Fatal("undo must return the focused right pane to an empty untitled document")
	}
	// 调整分栏后键盘焦点在分隔线上。两次复用右侧空白页都应能直接输入。
	divider := ui.Point{X: (panes[0].X + panes[0].W + panes[1].X) / 2, Y: 120}
	moved := ui.Point{X: divider.X - 80, Y: divider.Y}
	tester.Drag(divider, moved)
	tester.Key(ui.Cmd, ui.KeyN)
	checkFocus(right)
	tester.Drag(moved, divider)
	dialogs.openPath = filepath.Join(t.TempDir(), "notes.txt")

	if err := os.WriteFile(dialogs.openPath, []byte("disk"), 0o600); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Cmd, ui.KeyO)
	checkFocus(right)

	if app.session.tabCount() != 2 || right.id != rightID || app.session.byPath(dialogs.openPath) != right.document() || right.document().Editor != rightState || rightState.Buffer == blankBuffer || rightState.Buffer.String() != "disk" {
		t.Fatal("opening in the mounted blank pane must keep the tab and editor state and replace only its buffer")
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("new contents")

	if rightState.Buffer.String() != "new contents" || blankBuffer.Len() != 0 || !blankBuffer.CanRedo() {
		t.Fatal("keyboard input reached the old blank buffer instead of the newly loaded file")
	}
	tester.Key(ui.Cmd, ui.KeyZ)

	if rightState.Buffer.String() != "disk" || right.document().IsDirty() || rightState.Buffer.CanUndo() {
		t.Fatal("undo should return to the loaded file and stop at its own history boundary")
	}
	if left.document().Editor != leftState || leftState.Buffer != leftBuffer || leftState.Selection() != selection || leftBuffer.String() != "left draft" || !leftBuffer.CanUndo() {
		t.Fatal("reusing the right pane changed the neighboring document, selection or undo history")
	}

	// 从侧栏切回左栏时按原选区输入，右栏已经加载的文件保持原样。
	if err := tester.Click("Untitled"); err != nil {
		t.Fatal(err)
	}
	checkFocus(left)
	tester.Type("selected")

	if leftBuffer.String() != "selected" || rightState.Buffer.String() != "disk" {
		t.Fatal("sidebar selection must move keyboard input to the matching editor")
	}
	tester.Key(ui.Cmd, ui.KeyZ)

	if leftBuffer.String() != "left draft" {
		t.Fatal("undo in the left pane lost its earlier input")
	}
}
