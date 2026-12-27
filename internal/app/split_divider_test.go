package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/locales"
)

// newNestedSplit 在左栏旁再拆分右栏，挂载三个可编辑的文档。
func newNestedSplit(t *testing.T, edge splitEdge) (*tabLayout, *ui.Tester) {
	t.Helper()
	app, _ := newTestApp(t)

	for _, text := range []string{"one", "two", "three"} {
		app.session.openUntitled().Editor.Buffer.Set(text)
	}
	layout := &app.session.layout
	items := layout.tabs()
	layout.split(items[1], items[0], splitRight)
	layout.split(items[2], items[1], edge)
	// 扣除侧栏、状态栏和分隔线后，横向和纵向分别有 800px、600px 可分配。
	tester := ui.NewTester(app.View, 961, 631)
	t.Cleanup(tester.Close)
	tester.Frame()
	return layout, tester
}

// TestNestedSplitDividers 验证拖动时实时改变区域尺寸，双击仅重置当前层，保留组内焦点和选区。
func TestNestedSplitDividers(t *testing.T) {
	layout, tester := newNestedSplit(t, splitBottom)
	root := layout.visible()
	active := layout.current()
	editor := active.document().Editor
	editor.Select(1, 3)
	selection := editor.Selection()
	check := func(leftWidth, topHeight float32) {
		t.Helper()
		var panes []ui.Rect

		for _, item := range tester.AccessAll() {
			if item.Name == locales.EditorLabel() {
				panes = append(panes, item.Bounds)
			}
		}
		rightX := 160 + leftWidth + 1
		expected := []ui.Rect{
			{X: 160, W: leftWidth, H: 601},
			{X: rightX, W: 800 - leftWidth, H: topHeight},
			{X: rightX, Y: topHeight + 1, W: 800 - leftWidth, H: 600 - topHeight},
		}

		if !slices.Equal(panes, expected) {
			t.Fatalf("expected editor bounds %v, got %v", expected, panes)
		}
		if layout.visible() != root || layout.current() != active || editor.Selection() != selection {
			t.Fatal("resizing a pane changed the layout identity, active tab or selection")
		}
	}
	check(400, 300)
	inner := ui.Point{X: 800, Y: 300.5}
	tester.Press(inner, 0)

	if tester.Cursor() != style.CursorResizeNS {
		t.Fatal("horizontal divider should resize vertically")
	}
	inner.Y += 60
	tester.MoveTo(inner)
	check(400, 360)
	tester.Release(inner)
	outer := ui.Point{X: 560.5, Y: 120}
	tester.Press(outer, 0)

	if tester.Cursor() != style.CursorResizeEW {
		t.Fatal("vertical divider should resize horizontally")
	}
	outer.X -= 80
	tester.MoveTo(outer)
	check(320, 360)
	tester.Release(outer)
	saved := layout.saveGroups().Groups[0].Root.Split

	if saved.FirstPercent != 40 || saved.Second.Split.FirstPercent != 60 {
		t.Fatalf("session should retain both divider positions, got %v, %v", saved.FirstPercent, saved.Second.Split.FirstPercent)
	}
	tester.ClickAt(outer)
	tester.ClickCount(outer, 2)
	check(400, 360)
	tester.Drag(ui.Point{X: 560.5, Y: 120}, outer)
	tester.ClickAt(inner)
	tester.ClickCount(inner, 2)
	check(320, 300)
}

// TestNestedSplitMinimum 验证同向嵌套时外层给内层保留两个最小区域和一条分隔线。
func TestNestedSplitMinimum(t *testing.T) {
	layout, tester := newNestedSplit(t, splitRight)
	tester.Drag(ui.Point{X: 560.5, Y: 100}, ui.Point{X: 960, Y: 100})
	outer := layout.visible().split

	if outer.firstPercent != 719*100.0/800 || outer.second.split.firstPercent != 50 {
		t.Fatalf("outer divider failed to reserve 81px for the nested pair, got %v%%", outer.firstPercent)
	}
}
