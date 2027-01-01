package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// sidebarInsertion 按整组的中线决定插在组前还是组后，返回组序号和提示线所在的行。
func (layout *tabLayout) sidebarInsertion(offset float32) (int, int) {
	row := 0

	for index, group := range layout.groups {
		start := row

		for range group.all {
			row++
		}
		if offset < float32(start+row)*controlHeight/2 {
			return index, start
		}
	}
	return len(layout.groups), row
}

// sidebarDrop 让排序和分屏共用同一个拖动源。列表自动滚动时按当前滚动位置计算落点。
func (app *App) sidebarDrop(bar *tabBar) {
	list := bar.list
	scroll := bar.scroll
	var pointerY float32
	var isOver bool
	list.OnDropOperation(func(*tab, transfer.Offer) transfer.Operation {
		if bar.isFiltered.Peek() {
			return transfer.None
		}
		return transfer.Move
	})
	list.OnDragOver(func(_ *tab, over bool) {
		isOver = over
		list.Repaint()
	})
	list.OnDragMove(func(_ *tab, at ui.Point) {
		pointerY = at.Y
		list.Repaint()
	})
	list.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
		if !isOver {
			return
		}
		top := bounds.Y - scroll.Y()
		_, row := app.session.layout.sidebarInsertion(pointerY - top)
		line := top + float32(row)*controlHeight

		if line >= bounds.Y && line <= bounds.Y+bounds.H {
			painter.Fill(ui.Rect{X: bounds.X, Y: min(line, bounds.Y+bounds.H-2), W: bounds.W, H: 2}, style.Palette.Accent, 0)
		}
	})
	list.OnDrop(func(item *tab, at ui.Point) {
		before, _ := app.session.layout.sidebarInsertion(at.Y - list.Bounds().Y + scroll.Y())
		app.session.reorder(item, before)
	})
}

// splitEdgeAt 按目标页可见部分的外侧 20% 判断分屏。角落按横纵相对距离选择较近的一边。
func (bar *tabBar) splitEdgeAt(item, target *tab, bounds ui.Rect, at ui.Point) splitEdge {
	if item == target {
		return noSplit
	}
	// 临时展开的侧栏只影响落点，预览和分屏仍平分原区域。
	covered := bounds.Intersect(bar.panel.Bounds())

	if covered.X == bounds.X {
		bounds.X += covered.W
	}
	bounds.W -= covered.W
	x := (at.X - bounds.X) / bounds.W
	y := (at.Y - bounds.Y) / bounds.H
	nearest := min(x, 1-x, y, 1-y)

	switch {
	case nearest > 0.2:
		return noSplit
	case nearest == x:
		return splitLeft
	case nearest == 1-x:
		return splitRight
	case nearest == y:
		return splitTop
	default:
		return splitBottom
	}
}

// paneDrop 预览和松手共用落点规则。整区高亮时聚焦标签，半区高亮时分屏。
func (app *App) paneDrop(area ui.Element, target *tab) {
	var isOver bool
	var preview splitEdge
	bar := app.window.sidebar
	area.OnDragOver(func(_ *tab, over bool) {
		isOver = over
		area.Repaint()
	})
	area.OnDragMove(func(item *tab, at ui.Point) {
		if edge := bar.splitEdgeAt(item, target, area.Bounds(), at); edge != preview {
			preview = edge
			area.Repaint()
		}
	})
	area.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
		if !isOver {
			return
		}
		switch preview {
		case splitLeft, splitRight:
			bounds.W /= 2

			if preview == splitRight {
				bounds.X += bounds.W
			}
		case splitTop, splitBottom:
			bounds.H /= 2

			if preview == splitBottom {
				bounds.Y += bounds.H
			}
		}
		painter.Fill(bounds, style.Palette.Accent.Alpha(0.16), 0)
	})
	area.OnDrop(func(item *tab, at ui.Point) {
		if edge := bar.splitEdgeAt(item, target, area.Bounds(), at); edge == noSplit {
			app.chooseTab(bar, item)
		} else if app.session.layout.split(item, target, edge) {
			bar.isSearchFocused.Set(false)
			app.session.notify()
		}
	})
}
