package app

import (
	"github.com/egoist/mygo/style"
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
		if offset < float32(start+row)*tabRowHeight/2 {
			return index, start
		}
	}
	return len(layout.groups), row
}

// sidebarDrop 让排序和分屏共用同一个拖动源。列表自动滚动时按当前滚动位置计算落点。
func (app *App) sidebarDrop(list *ui.ListElement[*tab, *tab]) {
	scroll := ui.NewScrollState()
	list.TrackScroll(scroll)
	var pointerY float32
	var isOver bool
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
		line := top + float32(row)*tabRowHeight

		if line >= bounds.Y && line <= bounds.Y+bounds.H {
			painter.Fill(ui.Rect{X: bounds.X, Y: min(line, bounds.Y+bounds.H-2), W: bounds.W, H: 2}, style.Palette.Accent, 0)
		}
	})
	list.OnDrop(func(item *tab, at ui.Point) {
		before, _ := app.session.layout.sidebarInsertion(at.Y - list.Bounds().Y + scroll.Y())
		app.session.reorder(item, before)
	})
}
