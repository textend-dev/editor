package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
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

// tabCenter 返回侧栏指定行的拖动起点，避开关闭按钮。
func tabCenter(index int) ui.Point {
	return ui.Point{X: 48, Y: float32(index*tabRowHeight + tabRowHeight/2)}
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
