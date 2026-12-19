package app

import (
	"image/color"
	"os"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestSplitSidebarAppearance 验证相邻分屏的标识、整组底色和单行关闭按钮随焦点、悬停和主题变化。
func TestSplitSidebarAppearance(t *testing.T) {
	app, _ := newTestApp(t)
	directory := t.TempDir()

	for _, name := range []string{"README.md", "main.go", "app.go", "window.go", "editor.go", "buffer.go"} {
		if _, err := app.session.open(writeTestFile(t, directory, name)); err != nil {
			t.Fatal(err)
		}
	}
	layout := &app.session.layout
	items := layout.tabs()
	layout.split(items[2], items[1], splitRight)
	layout.split(items[3], items[2], splitBottom)
	layout.split(items[5], items[4], splitRight)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)

	for _, isRight := range []bool{false, true} {
		sidebarWidth := app.settings.Current().Tabs.Width
		left, edge := 0, sidebarWidth-1

		if isRight {
			if err := os.WriteFile(app.settings.FilePath(), []byte(`{"tabs":{"position":"right"},"theme":"dark"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := app.settings.Load(); err != nil {
				t.Fatal(err)
			}
			left = 900 - sidebarWidth
			edge = left
		}
		app.session.focus(items[1])
		tester.Frame()
		colors := app.window.theme.UI
		muted := colors.TextMuted.Mix(colors.Surface, 0.4)
		hover := func(row int) {
			tester.MoveTo(ui.Point{X: float32(left + 40), Y: float32(row*tabRowHeight + tabRowHeight/2)})
		}
		hover(2)
		frame := tester.Image()
		checkRow := func(row int, background, divider style.Color, hasClose bool) {
			t.Helper()
			top := row * tabRowHeight
			checkPixel := func(x, y int, want style.Color) {
				t.Helper()
				expected := color.RGBA{R: want.R, G: want.G, B: want.B, A: want.A}

				if actual := frame.RGBAAt(x, y); actual != expected {
					t.Fatalf("row %d at (%d,%d) = %v, want %v", row, x, y, actual, expected)
				}
			}
			checkPixel(left+1, top, background)
			checkPixel(left+sidebarWidth-2, top+tabRowHeight-1, background)
			checkPixel(edge, top, divider)
			checkPixel(edge, top+tabRowHeight-1, divider)
			button := ui.Rect{X: float32(left + sidebarWidth - tabCloseSize), Y: float32(top), W: tabCloseSize, H: tabRowHeight}
			isVisible := false

			for _, node := range tester.AccessAll() {
				if node.Name == "Close tab" && node.Bounds == button {
					isVisible = true
				}
			}
			if isVisible != hasClose {
				t.Fatalf("row %d close button visible = %t, want %t", row, isVisible, hasClose)
			}
		}
		checkRow(0, colors.Surface, colors.Border, false)
		checkRow(1, colors.Background, colors.Accent, true)
		checkRow(2, colors.Background, colors.Accent, true)
		checkRow(3, colors.Background, colors.Accent, false)
		checkRow(4, colors.Surface, muted, false)

		app.session.focus(items[0])
		tester.Frame()
		frame = tester.Image()
		checkRow(1, colors.SurfaceHover, muted, false)
		checkRow(2, colors.SurfaceHover, muted, true)
		checkRow(3, colors.SurfaceHover, muted, false)
		checkRow(4, colors.Surface, muted, false)
		hover(4)
		frame = tester.Image()
		checkRow(3, colors.Surface, muted, false)
		checkRow(4, colors.SurfaceHover, muted, true)
		checkRow(5, colors.SurfaceHover, muted, false)

		// 普通标签和分屏标签的竖线都留在侧栏上，不能跟着拖动副本走。
		for _, index := range []int{0, 2} {
			start := tabCenter(index)
			start.X += float32(left)
			at := ui.Point{X: 450, Y: 360}
			original := tester.Image().RGBAAt(edge, int(start.Y))
			tester.Press(start, 0)
			tester.MoveTo(at)
			frame = tester.Image()
			copyEdge := edge + int(at.X-start.X)
			inside := copyEdge - 1

			if isRight {
				inside = copyEdge + 1
			}
			if frame.RGBAAt(edge, int(start.Y)) != original {
				t.Errorf("right=%t row=%d: sidebar divider changed during drag", isRight, index)
			}
			if got, want := frame.RGBAAt(copyEdge, 350), frame.RGBAAt(inside, 350); got != want {
				t.Errorf("right=%t row=%d: drag edge %v, want %v", isRight, index, got, want)
			}
			tester.Key(0, ui.KeyEscape)
			tester.Release(at)
		}
	}
}
