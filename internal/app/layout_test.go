package app

import (
	"slices"
	"testing"
)

// layoutWithTabs 按给定顺序创建独立标签，返回原引用以核对移动后的身份。
func layoutWithTabs(ids ...string) (tabLayout, []*tab) {
	var layout tabLayout

	for _, id := range ids {
		layout.add(&tab{id: id})
	}
	return layout, layout.tabs()
}

// TestLayoutMoveGroup 保证侧栏里的任一行都能移动整个组而不改变焦点和挂载键。
func TestLayoutMoveGroup(t *testing.T) {
	layout, items := layoutWithTabs("a", "b", "c")
	first, second, other := items[0], items[1], items[2]
	layout.split(second, first, splitRight)
	root := layout.visible()
	layout.activate(first)
	root.split.firstPercent = 34

	if !layout.reorder(second, 2) || !slices.Equal(layout.tabs(), []*tab{other, first, second}) {
		t.Fatal("dragging a member should move its entire split")
	}
	if layout.current() != first || layout.visible() != root || root.split.firstPercent != 34 {
		t.Fatal("focus, divider movement and reordering must preserve the mounted root")
	}
	layout.activate(other)
	layout.reorder(first, 0)

	if layout.current() != other || layout.visible().tab != other || !slices.Equal(layout.tabs(), items) {
		t.Fatal("moving a background split should preserve the visible tab and move each group once")
	}
	if layout.groups[0].current() != first || layout.groups[0].root != root {
		t.Fatal("the hidden split lost its focus or root")
	}
}

// TestLayoutSplitEdges 验证每个方向只拆分目标区域，改变内层方向时替换路径上的分支。
func TestLayoutSplitEdges(t *testing.T) {
	layout, items := layoutWithTabs("a", "b", "c", "d")
	left, right, moved, extra := items[0], items[1], items[2], items[3]
	layout.split(right, left, splitRight)
	layout.split(extra, left, splitBottom)
	original := layout.visible().split
	original.firstPercent = 38
	original.first.split.firstPercent = 62

	for _, test := range []struct {
		edge       splitEdge
		isVertical bool
		isBefore   bool
	}{
		{splitTop, true, true},
		{splitLeft, false, true},
		{splitRight, false, false},
		{splitBottom, true, false},
	} {
		previous := layout.visible()

		if !layout.split(moved, right, test.edge) || layout.current() != moved {
			t.Fatalf("drop at edge %d did not focus the moved tab", test.edge)
		}
		outer := layout.visible().split
		inner := outer.second.split

		if outer == previous.split || outer.first != original.first || outer.firstPercent != 38 || outer.first.split.firstPercent != 62 {
			t.Fatal("editing the inner split should only replace branches along its path")
		}
		before, after := right, moved

		if test.isBefore {
			before, after = moved, right
		}
		if inner == nil || inner.isVertical != test.isVertical || inner.firstPercent != 50 || inner.first.tab != before || inner.second.tab != after {
			t.Fatalf("unexpected nested split at edge %d: %+v", test.edge, inner)
		}
		if !slices.Equal(layout.tabs(), []*tab{left, extra, before, after}) {
			t.Fatalf("sidebar order after drop at edge %d differs from leaf order", test.edge)
		}
	}
}

// TestLayoutMoveBetweenGroups 保证移走独立标签时不改写途经的后台分屏焦点。
func TestLayoutMoveBetweenGroups(t *testing.T) {
	layout, items := layoutWithTabs("a", "b", "c", "d")
	first, second, third, fourth := items[0], items[1], items[2], items[3]
	layout.split(third, second, splitRight)
	background := layout.active
	layout.activate(first)
	layout.split(first, fourth, splitTop)

	if background.current() != third || layout.current() != first || !slices.Equal(layout.tabs(), []*tab{second, third, first, fourth}) {
		t.Fatal("moving an active standalone tab changed the background split or the target focus")
	}
	layout.split(second, fourth, splitRight)

	if layout.current() != second || background.root.tab != third || background.focused != nil || !slices.Equal(layout.tabs(), []*tab{third, first, fourth, second}) {
		t.Fatal("a content drop should move only the dragged tab across groups")
	}
}

// TestLayoutDetachAndUnsplit 验证移出首尾和中间标签的位置，解除分屏仍保留原焦点。
func TestLayoutDetachAndUnsplit(t *testing.T) {
	for index := range 3 {
		layout, items := layoutWithTabs("a", "b", "c", "d")
		first, middle, last, other := items[0], items[1], items[2], items[3]
		layout.split(last, first, splitRight)
		layout.split(middle, last, splitTop)
		layout.activate(middle)
		group := layout.active

		if !layout.detach(items[index]) || layout.current() != middle || layout.groupFor(items[index]).root.tab != items[index] {
			t.Fatalf("detaching tab %d should preserve focus and make that tab independent", index)
		}
		want := items

		if index == 1 {
			want = []*tab{first, last, middle, other}
		}
		if !slices.Equal(layout.tabs(), want) || group.root.split == nil {
			t.Fatalf("detaching tab %d changed the remaining split or sidebar order", index)
		}
		if !layout.unsplit(group.root.firstTab()) || len(layout.groups) != 4 || layout.current() != middle || !slices.Equal(layout.tabs(), want) {
			t.Fatalf("unsplit after detaching tab %d changed the order or focus", index)
		}
	}
}

// TestLayoutClosePromotesSibling 区分同方向嵌套的两种父子关系，焦点始终交给下一行。
func TestLayoutClosePromotesSibling(t *testing.T) {
	for _, isPairedWithFirst := range []bool{true, false} {
		layout, items := layoutWithTabs("a", "b", "c", "d")
		first, middle, last, other := items[0], items[1], items[2], items[3]
		layout.split(last, first, splitRight)
		sibling, edge := last, splitLeft

		if isPairedWithFirst {
			sibling, edge = first, splitRight
		}
		layout.split(middle, sibling, edge)
		layout.visible().split.firstPercent = 40

		if !layout.close(middle) || layout.current() != last || layout.visible().split.firstPercent != 40 {
			t.Fatal("closing the middle tab should focus the following row and keep the outer divider")
		}
		layout.close(other)

		if layout.current() != last || !slices.Equal(layout.tabs(), []*tab{first, last}) {
			t.Fatal("closing a background tab moved the focus")
		}
		layout.close(first)

		if layout.current() != last || layout.visible().tab != last || layout.active.focused != nil {
			t.Fatal("the final member should become a standalone tab")
		}
		layout.close(last)

		if layout.current() != nil || layout.visible() != (pane{}) || len(layout.groups) != 0 || layout.activate(middle) {
			t.Fatal("an empty layout retained a tab or reactivated a closed tab")
		}
	}
}

// TestLayoutClosePreservesNestedSplit 验证嵌套分屏接替父区域时保留内部比例和原有分支。
func TestLayoutClosePreservesNestedSplit(t *testing.T) {
	layout, items := layoutWithTabs("a", "b", "c")
	layout.split(items[1], items[0], splitRight)
	layout.split(items[2], items[1], splitBottom)
	sibling := layout.visible().split.second
	sibling.split.firstPercent = 60
	layout.activate(items[0])
	layout.close(items[0])

	if layout.visible() != sibling || sibling.split.firstPercent != 60 || layout.current() != items[1] {
		t.Fatal("the promoted split should keep its subtree, ratio and focus within the replacement region")
	}
}

// TestLayoutCloseFocusOrder 验证关闭最后一栏时选中左侧分屏末项，关闭中间项时优先选下一行。
func TestLayoutCloseFocusOrder(t *testing.T) {
	layout, items := layoutWithTabs("a", "b", "c", "d", "e")
	first, above, middle, right, other := items[0], items[1], items[2], items[3], items[4]
	layout.split(right, first, splitRight)
	layout.split(above, first, splitBottom)
	layout.split(middle, above, splitBottom)
	before := layout.visible().split.first.split
	before.firstPercent = 42
	layout.close(middle)
	left := layout.visible().split.first

	if layout.current() != right || left.split.firstPercent != 42 || left.split.second.tab != above {
		t.Fatal("closing the middle row should promote the pane above but focus the next row")
	}
	layout.close(right)

	if layout.visible() != left || layout.current() != above {
		t.Fatal("closing the last pane should focus the preceding leaf of the remaining subtree")
	}
	layout.close(above)

	if layout.current() != first || layout.visible().tab != first {
		t.Fatal("the final split member should receive focus before an unrelated group")
	}
	layout.close(first)

	if layout.current() != other {
		t.Fatal("closing a standalone tab should select the next group")
	}
}
