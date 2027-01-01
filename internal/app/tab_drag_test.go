package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/locales"
)

// dragTabs 依次打开独立标签，先让第一项显示，再从侧栏实际拖动。
func dragTabs(t *testing.T, count int) (*tabLayout, []*tab, *ui.Tester) {
	t.Helper()
	app, _ := newTestApp(t)
	directory := t.TempDir()

	for index := range count {
		if _, err := app.session.open(writeTestFile(t, directory, fmt.Sprintf("%d.txt", index))); err != nil {
			t.Fatal(err)
		}
	}
	layout := &app.session.layout
	items := layout.tabs()
	layout.activate(items[0])
	tester := ui.NewTester(app.View, 961, 631)
	t.Cleanup(tester.Close)
	tester.Frame()
	return layout, items, tester
}

// tabRowTop 跳过固定在列表上方的一行工具栏。
func tabRowTop(index int) int {
	return (index + 1) * controlHeight
}

// tabCenter 返回侧栏指定行的拖动起点，避开关闭按钮。
func tabCenter(index int) ui.Point {
	return ui.Point{X: 48, Y: float32(tabRowTop(index) + controlHeight/2)}
}

// TestDragTabBetweenPanes 验证每次只拆分落点所在的叶子，移入和重新排列都聚焦被拖动的文档。
func TestDragTabBetweenPanes(t *testing.T) {
	layout, items, tester := dragTabs(t, 4)
	left, right, moving, other := items[0], items[1], items[2], items[3]
	tester.Drag(tabCenter(1), ui.Point{X: 950, Y: 300})

	if layout.current() != right || !right.document().Editor.Focused() || layout.visible().split == nil {
		t.Fatal("dropping the background tab must reveal and focus its new pane")
	}
	check := func(start int, to ui.Point, want ui.Rect, order ...*tab) {
		t.Helper()
		tester.Drag(tabCenter(start), to)
		var editors []ui.Rect

		for _, node := range tester.AccessAll() {
			if node.Name == locales.EditorLabel() {
				editors = append(editors, node.Bounds)
			}
		}
		if len(editors) != 3 || editors[0] != (ui.Rect{X: 160, W: 400, H: 601}) || editors[slices.Index(order, moving)] != want {
			t.Fatalf("drag to %v: editor positions %v, want moving tab at %v", to, editors, want)
		}
		if layout.current() != moving || !moving.document().Editor.Focused() || !slices.Equal(layout.tabs(), order) {
			t.Fatalf("drag to %v: unexpected focus or tab order", to)
		}
	}
	check(2, ui.Point{X: 750, Y: 8}, ui.Rect{X: 561, W: 400, H: 300}, left, moving, right, other)
	tester.Type("draft")
	check(1, ui.Point{X: 750, Y: 582}, ui.Rect{X: 561, Y: 301, W: 400, H: 300}, left, right, moving, other)
	check(2, ui.Point{X: 572, Y: 150}, ui.Rect{X: 561, W: 199.5, H: 601}, left, moving, right, other)
	check(1, ui.Point{X: 950, Y: 300}, ui.Rect{X: 761.5, W: 199.5, H: 601}, left, right, moving, other)
	tester.Key(ui.Cmd, ui.KeyZ)

	if moving.document().Editor.Buffer.String() != "2.txt" {
		t.Fatal("changing the layout lost undo history")
	}
}

// TestDragGroupAndSwitchFocus 组内任一标签都能拖动整组，点击组外或组内标签时恢复对应的视图和焦点。
func TestDragGroupAndSwitchFocus(t *testing.T) {
	layout, items, tester := dragTabs(t, 3)
	first, second, other := items[0], items[1], items[2]
	tester.Drag(tabCenter(1), ui.Point{X: 940, Y: 300})
	tester.ClickAt(tabCenter(0))
	root := layout.visible()
	tester.Drag(tabCenter(1), ui.Point{X: 48, Y: 150})

	if layout.current() != first || layout.visible() != root || !slices.Equal(layout.tabs(), []*tab{other, first, second}) {
		t.Fatal("dragging a background member must move the whole group without changing focus")
	}
	tester.Drag(tabCenter(1), ui.Point{X: 48, Y: 36})

	if !slices.Equal(layout.tabs(), items) || layout.visible() != root || !first.document().Editor.Focused() {
		t.Fatal("dragging the focused member should preserve focus and restore the original order")
	}

	for index, item := range items[:2] {
		tester.ClickAt(tabCenter(2))

		if layout.visible().tab != other || !other.document().Editor.Focused() {
			t.Fatal("the independent tab should appear alone")
		}
		tester.ClickAt(tabCenter(index))

		if layout.visible() != root || layout.current() != item || !item.document().Editor.Focused() {
			t.Fatal("clicking a member must restore the split and focus that editor")
		}
	}
	tester.ClickAt(tabCenter(0))
	tester.Drag(tabCenter(1), ui.Point{X: 320, Y: 589})

	if branch := layout.visible().split; branch == nil || !branch.isVertical || branch.first.tab != first || branch.second.tab != second || !second.document().Editor.Focused() {
		t.Fatal("dragging B below A must move and focus B without duplicating a view")
	}
	tester.Key(ui.Cmd, ui.KeyW)

	if layout.visible().tab != first || !first.document().Editor.Focused() || !slices.Equal(layout.tabs(), []*tab{first, other}) {
		t.Fatal("closing B should focus A, leaving the independent tab in the background")
	}
}

// TestDragTabPreview 验证每栏各自的 20% 边界，拖回自身时始终整栏高亮。
func TestDragTabPreview(t *testing.T) {
	layout, _, tester := dragTabs(t, 3)
	tester.Drag(tabCenter(1), ui.Point{X: 950, Y: 300})
	root := layout.visible()
	current := layout.current()
	original := tester.Image()
	check := func(at ui.Point, expected [4]bool) {
		t.Helper()
		tester.MoveTo(at)
		frame := tester.Image()

		for index, x := range []int{260, 460, 660, 860} {
			isHighlighted := frame.RGBAAt(x, 420) != original.RGBAAt(x, 420)

			if isHighlighted != expected[index] {
				t.Fatalf("pointer at %v, highlight at x=%d is %t, want %t", at, x, isHighlighted, expected[index])
			}
		}
	}
	tester.Press(tabCenter(2), 0)
	// 左栏从 160 到 560，左右两侧各 80 像素用于分屏。
	check(ui.Point{X: 240, Y: 300}, [4]bool{true, false, false, false})
	check(ui.Point{X: 241, Y: 300}, [4]bool{true, true, false, false})
	check(ui.Point{X: 479, Y: 300}, [4]bool{true, true, false, false})
	check(ui.Point{X: 480, Y: 300}, [4]bool{false, true, false, false})
	check(ui.Point{X: 580, Y: 300}, [4]bool{false, false, true, false})
	center := ui.Point{X: 760, Y: 300}
	check(center, [4]bool{false, false, true, true})
	tester.Key(0, ui.KeyEscape)
	tester.Release(center)
	check(center, [4]bool{})

	tester.Press(tabCenter(1), 0)
	check(ui.Point{X: 540, Y: 300}, [4]bool{false, true, false, false})
	check(center, [4]bool{false, false, true, true})
	edge := ui.Point{X: 580, Y: 300}
	check(edge, [4]bool{false, false, true, true})
	tester.Release(edge)
	check(edge, [4]bool{})

	if layout.visible() != root || layout.current() != current {
		t.Fatal("dropping onto the focused pane changed layout or focus")
	}
}

// TestDragTabFocus 整区松手与点击标签一致，切换独立标签或恢复原组合，不改变标签顺序。
func TestDragTabFocus(t *testing.T) {
	layout, items, tester := dragTabs(t, 3)
	center := ui.Point{X: 560, Y: 300}
	tester.Drag(tabCenter(1), center)

	if layout.visible().tab != items[1] || !items[1].document().Editor.Focused() {
		t.Fatal("center drop did not activate the dragged tab")
	}
	tester.Drag(tabCenter(0), ui.Point{X: 170, Y: 300})
	root := layout.visible()
	check := func(index int, at ui.Point, want pane) {
		t.Helper()
		tester.Drag(tabCenter(index), at)

		if layout.visible() != want || layout.current() != items[index] || !items[index].document().Editor.Focused() || !slices.Equal(layout.tabs(), items) {
			t.Fatalf("dropping tab %d at %v did not preserve layout, order and keyboard focus", index, at)
		}
	}
	check(1, ui.Point{X: 950, Y: 300}, root)
	check(0, ui.Point{X: 760, Y: 300}, root)
	check(2, ui.Point{X: 250, Y: 300}, pane{tab: items[2]})
	check(1, center, root)
}

// TestSelectAfterResize 拖动分隔线后，点选当前标签或将它拖回原区都能继续输入。
func TestSelectAfterResize(t *testing.T) {
	layout, items, tester := dragTabs(t, 2)
	right := ui.Point{X: 940, Y: 300}
	tester.Drag(tabCenter(1), right)
	root := layout.visible()
	editor := items[1].document().Editor
	center, left := ui.Point{X: 560.5, Y: 120}, ui.Point{X: 410.5, Y: 120}
	tester.Drag(center, left)
	tester.ClickAt(tabCenter(1))

	if !editor.Focused() {
		t.Fatal("clicking the selected tab did not return focus from the divider")
	}
	tester.Drag(left, center)
	tester.Drag(tabCenter(1), right)

	if !editor.Focused() || layout.visible() != root {
		t.Fatal("dropping onto the current pane must return focus without changing the split")
	}
}

// TestDragTabCancel 验证窗口失焦和 Escape 都不会改变布局、焦点和草稿。
func TestDragTabCancel(t *testing.T) {
	layout, items, tester := dragTabs(t, 2)
	tester.Type("draft")
	root := layout.visible()
	edge := ui.Point{X: 175, Y: 290}
	before := tester.Image().RGBAAt(300, 420)

	for _, cancel := range []func(){
		func() { tester.Key(0, ui.KeyEscape) },
		func() { tester.SetFocused(false); tester.SetFocused(true) },
	} {
		tester.Press(tabCenter(1), 0)
		tester.MoveTo(edge)

		if tester.Image().RGBAAt(300, 420) == before {
			t.Fatal("missing split preview")
		}
		cancel()
		tester.Release(edge)

		if tester.Image().RGBAAt(300, 420) != before || layout.visible() != root || layout.current() != items[0] || !slices.Equal(layout.tabs(), items) || !items[0].document().IsDirty() {
			t.Fatal("cancelling the drag must clear the preview and keep the layout and draft")
		}
	}
}

// TestDragTabSidebarEdge 在调宽手柄上松手不重排，越过列表底边仍可移到末尾。
func TestDragTabSidebarEdge(t *testing.T) {
	layout, items, tester := dragTabs(t, 3)

	// 工具栏和第一行上半部对应的调宽手柄都不应接收排序。
	for _, y := range []float32{15, 36} {
		tester.Drag(tabCenter(1), ui.Point{X: 159, Y: y})

		if !slices.Equal(layout.tabs(), items) {
			t.Fatalf("dropping on the resize handle at y=%g reordered the tabs", y)
		}
	}
	tester.Drag(tabCenter(1), ui.Point{X: 48, Y: 615})

	if !slices.Equal(layout.tabs(), []*tab{items[0], items[2], items[1]}) || layout.current() != items[0] {
		t.Fatal("dropping below the list should move the tab to the end without focusing it")
	}
}

func TestDragFilteredTabs(t *testing.T) {
	layout, items, tester := dragTabs(t, 3)
	clickSetting(t, tester, locales.TabSearch())
	tester.Type("1.txt")

	// 唯一结果在完整列表中位于中间，拖回本行或拖出列表都不能移动它。
	for _, y := range []float32{55, 15, 615} {
		tester.Drag(tabCenter(0), ui.Point{X: 48, Y: y})

		if !slices.Equal(layout.tabs(), items) {
			t.Errorf("筛选时在 y=%g 松手改变了标签顺序", y)
		}
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type(".txt")

	// 所有标签都匹配时，对比清空前后同一位置的插入线。
	end := ui.Point{X: 48, Y: 210}
	drop := func() bool {
		before := tester.Image().RGBAAt(10, tabRowTop(3))
		tester.Press(tabCenter(0), 0)
		tester.MoveTo(end)
		marker := tester.Image().RGBAAt(10, tabRowTop(3)) != before
		tester.Release(end)
		return marker
	}

	if drop() || !slices.Equal(layout.tabs(), items) {
		t.Fatal("有搜索词时不应显示插入线或重排标签")
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Key(0, ui.KeyBackspace)

	if !tester.Focused(locales.TabSearch()) || !drop() || !slices.Equal(layout.tabs(), []*tab{items[1], items[2], items[0]}) {
		t.Fatal("删空搜索词后应立即恢复插入线和排序")
	}
}

// TestDragTabAutoScroll 拖到视口底边，原行离开视口后仍按滚动后的实际落点排序。
func TestDragTabAutoScroll(t *testing.T) {
	layout, items, tester := dragTabs(t, 36)
	last := ui.Point{X: 48, Y: 599}
	tester.Press(tabCenter(1), 0)
	tester.MoveTo(last)

	for range 80 {
		tester.Advance(16 * time.Millisecond)
	}
	tester.Release(last)
	tabs := layout.tabs()

	if tabs[len(tabs)-1] != items[1] || layout.current() != items[0] {
		t.Fatalf("after scrolling, tab landed at %d instead of the end", slices.Index(tabs, items[1]))
	}
}

// splitTestPage 用一个可聚焦的原生控件检查非文本标签和文档之间的拖放与焦点。
type splitTestPage struct{}

func (splitTestPage) title() string { return "Panel" }

func (splitTestPage) mount() ui.Element {
	return ui.Box().Focusable()
}

// TestDragOntoPage 在非文本页四边放置文档，点击页面后命令应重新指向该页。
func TestDragOntoPage(t *testing.T) {
	for _, test := range []struct {
		at                  ui.Point
		isVertical, isFirst bool
	}{
		{ui.Point{X: 170, Y: 300}, false, true},
		{ui.Point{X: 950, Y: 300}, false, false},
		{ui.Point{X: 520, Y: 10}, true, true},
		{ui.Point{X: 520, Y: 590}, true, false},
	} {
		app, _ := newTestApp(t)
		layout := &app.session.layout
		textTab := layout.current()
		pageTab := &tab{id: "panel", content: splitTestPage{}}
		layout.add(pageTab)
		tester := ui.NewTester(app.View, 961, 631)
		t.Cleanup(tester.Close)
		tester.Drag(tabCenter(0), test.at)
		branch := layout.visible().split

		if branch == nil || branch.isVertical != test.isVertical || (branch.first.tab == textTab) != test.isFirst || layout.current() != textTab {
			t.Fatalf("incorrect split when dropping onto page at %v", test.at)
		}
		tester.ClickAt(ui.Point{X: 1121 - test.at.X, Y: 601 - test.at.Y})

		if layout.current() != pageTab || app.session.activeDoc() != nil {
			t.Fatalf("clicking the page across from %v must target the page", test.at)
		}
		tester.ClickAt(tabCenter(slices.Index(layout.tabs(), textTab)))
		tester.ClickAt(tabCenter(slices.Index(layout.tabs(), pageTab)))
		tester.Type("input")

		if layout.current() != pageTab || textTab.document().Editor.Buffer.Len() != 0 {
			t.Fatal("selecting a non-text tab must prevent typing in the adjacent document")
		}
	}
}
