package app

import (
	"bytes"
	"image/color"
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/locales"
)

func pixelColor(c style.Color) color.RGBA {
	return color.RGBA{R: c.R, G: c.G, B: c.B, A: c.A}
}

// TestStatusBarResize 状态项从左侧逐个隐藏。正在操作的按钮离开可视区时，焦点回到正文。
func TestStatusBarResize(t *testing.T) {
	app, _ := newTestApp(t)

	if err := app.settings.Set([]settings.Change{{Path: []string{"tabs", "width"}, Value: 450}}); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	doc.SetLanguage(&editor.Language{Name: "Go Workspace"})
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	tester.Type("draft")
	tester.Key(ui.Cmd, ui.KeyA)
	selection := doc.Editor.Selection()
	mode, ok := tester.Find("Go Workspace")

	if !ok || mode.X+mode.W != 900 {
		t.Fatalf("语言按钮未贴右对齐：%v", mode)
	}
	for _, button := range []string{"UTF-8", "LF"} {
		clickSetting(t, tester, button)
		tester.Resize(600, 600)
		tester.Frame()

		if app.window.overlay.Peek() != overlayNone || !doc.Editor.Focused() || selection != doc.Editor.Selection() {
			t.Fatalf("%s 隐藏后未关闭浮层或未保留正文焦点和选区", button)
		}
		if item, ok := tester.AccessNamed(button); ok && (!item.Offscreen || item.Focusable) {
			t.Fatalf("%s 仍可见或能取得键盘焦点", button)
		}
		if current, ok := tester.Find("Go Workspace"); !ok || current.W != mode.W || current.X+current.W != 600 {
			t.Fatalf("缩窄后语言按钮未保留完整宽度或未贴右对齐：%v", current)
		}
		tester.Resize(900, 600)

		if current, ok := tester.AccessNamed(button); !ok || current.Offscreen || app.window.overlay.Peek() != overlayNone {
			t.Fatalf("放大后应恢复 %s 按钮并保持浮层关闭", button)
		}
	}
}

// TestStatusPickerBorders 切换侧栏位置时，贴边的状态栏浮层与侧栏共用一条分隔线。
func TestStatusPickerBorders(t *testing.T) {
	app, callbacks, deliver := serviceSession(t, t.TempDir())
	defer app.extensions.stop()
	installService(t, app, callbacks, "eg")
	app.openFiles("", writeTestFile(t, t.TempDir(), "draft.eg"))
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	deliver()
	tester.Frame()
	line := pixelColor(app.window.theme.UI.Border)

	for _, picker := range []struct{ button, panel string }{
		{serverSummary(app.serverIssues(), false), locales.ServerErrors()},
		{"UTF-8", locales.PickerReopenAs()},
		{"LF", locales.PickerLineEndings()},
		{"Source", locales.PickerLanguage()},
	} {
		clickSetting(t, tester, picker.button)

		for _, position := range []string{"left", "right"} {
			if err := app.settings.Set([]settings.Change{
				{Path: []string{"tabs", "position"}, Value: position},
				{Path: []string{"tabs", "width"}, Value: 450},
			}); err != nil {
				t.Fatal(err)
			}
			widths := []float32{900}

			if picker.panel == locales.ServerErrors() {
				// 288px 的错误浮层分别与编辑区等宽、覆盖侧栏、完全落在编辑区。
				widths = []float32{450 + 288, 600, 900}
			}
			for _, width := range widths {
				tester.Resize(width, 600)
				box, ok := tester.Find(picker.panel)

				if !ok {
					t.Fatalf("未找到浮层 %s", picker.panel)
				}
				frame := tester.Image()
				left, y := int(box.X+0.5), int(box.Y)+4
				isBorder := func(x int) bool { return frame.RGBAAt(x, y) == line }

				for _, x := range []int{left, left + int(box.W)} {
					if isBorder(x-1) == isBorder(x) {
						t.Errorf("窗口宽 %v，侧栏在 %s 时 %s 在 x=%d 处应只有 1px 边框", width, position, picker.panel, x)
					}
				}
			}
		}
		tester.Key(0, ui.KeyEscape)
	}
}

func TestEncodingSearchBorder(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	clickSetting(t, tester, "UTF-8")
	line := pixelColor(app.window.theme.UI.Border)
	check := func(hasResults bool) {
		t.Helper()
		panel, ok := tester.Find(locales.PickerReopenAs())

		if !ok {
			t.Fatal("编码选择器已关闭")
		}
		frame := tester.Image()
		x, y := int(panel.Center().X), int(panel.Y)+controlHeight

		if (frame.RGBAAt(x, y) == line) != hasResults || frame.RGBAAt(x, int(panel.Y+panel.H)-1) != line {
			t.Errorf("有匹配项=%v，搜索栏只应在有结果时画分隔线，选择器应始终保留下边框", hasResults)
		}
	}
	tester.Type("utf")
	check(true)
	tester.Type("notfound")
	check(false)
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Key(0, ui.KeyBackspace)
	check(true)
}

func TestSettingsRestoreAlignment(t *testing.T) {
	installChinesePack(t)
	app, _ := newTestApp(t)

	if err := app.settings.Set([]settings.Change{{Path: []string{"editor", "lineNumbers"}, Value: "relative"}}); err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 900, 700)
	defer tester.Close()
	tester.SetLocale("zh")
	defer tester.SetLocale("")
	tester.Key(ui.Cmd, ui.KeyComma)
	clickSetting(t, tester, locales.SettingsSearch())
	name := locales.SettingsRestore(locales.SettingsLineNumbers(), "On")
	button, ok := tester.Find(name)
	label, _ := tester.AccessByRole(ui.RoleText, locales.SettingsLineNumbers())
	left := float32(app.settings.Current().Tabs.Width)

	if !ok || button.X != left || button.W != 28 || button.H != 28 || label.Bounds.X != left+28 {
		t.Fatalf("恢复按钮 %v 与字段 %v 的位置或尺寸错误", button, label.Bounds)
	}
	frame := tester.Image()
	x, y := int(left)+15, int(button.Center().Y)

	if frame.RGBAAt(x-1, y) != frame.RGBAAt(x, y) || frame.RGBAAt(x, y) == frame.RGBAAt(x+1, y) {
		t.Error("非默认标记应与搜索图标共用中心线")
	}
	clickSetting(t, tester, locales.SettingsFontFamily())
	tester.Key(0, ui.KeyTab)
	frame = tester.Image()
	x, y = int(label.Bounds.X), int(button.Y)+4

	if !tester.Focused(name) || frame.RGBAAt(x+1, y) != frame.RGBAAt(x, y) {
		t.Error("恢复按钮取得键盘焦点时不应在字段上绘制外框")
	}
	tester.Key(0, ui.KeyEnter)

	if app.settings.Current().Editor.LineNumbers != "on" {
		t.Error("回车未恢复默认行号模式")
	}
}

func TestExtensionToolbarFocus(t *testing.T) {
	app, _ := newTestApp(t)
	app.initExtensions(t.TempDir())
	defer app.extensions.stop()
	app.openExtensions(nil)
	tester := ui.NewTester(app.View, 900, 700)
	defer tester.Close()
	tester.SetSystemMenus(true)

	check := func(name string, mods ui.Modifiers, bottom int) {
		t.Helper()
		clickSetting(t, tester, locales.ExtensionsSearch())
		tester.Key(mods, ui.KeyTab)
		button, ok := tester.Find(name)

		if !ok || !tester.Focused(name) || button.W != 30 || button.H != 30 {
			t.Fatalf("键盘应聚焦 30×30 的 %s 按钮，实际范围 %v", name, button)
		}
		frame := tester.Image()
		y := bottom - 1

		for x := int(button.X) - 4; x < int(button.X+button.W); x++ {
			if frame.RGBAAt(x, y) != frame.RGBAAt(int(button.Center().X), y) {
				t.Fatalf("%s 的焦点框覆盖了底线 (%d, %d)", name, x, y)
			}
		}
		tester.Key(0, ui.KeyEnter)

		if len(tester.Menu()) == 0 {
			t.Fatalf("回车未打开 %s 菜单", name)
		}
		tester.CloseMenu()
	}
	check(locales.ExtensionsAdd(), ui.Shift, controlHeight)
	check(locales.ExtensionsSort(), 0, 2*controlHeight)
}

// Retina 下按钮越过内容区半个逻辑像素就会遮住半条底线。
func TestTabSearchBorder(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	tester.SetScale(2)
	line := pixelColor(app.window.theme.UI.Accent)

	for _, side := range []string{"left", "right"} {
		if err := app.settings.Set([]settings.Change{
			{Path: []string{"tabs", "position"}, Value: side},
			{Path: []string{"tabs", "width"}, Value: 80},
		}); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
		clickSetting(t, tester, locales.TabSearch())
		field, _ := tester.Find(locales.TabSearch())
		panel := app.window.sidebar.panel.Bounds()

		if panel.W != 90 || field.X != panel.X+30 || field.W != 30 || field.H != 30 || app.settings.Current().Tabs.Width != 80 {
			t.Fatalf("%s 侧栏最窄时搜索栏应三等分且保留配置值，侧栏 %v，输入框 %v", side, panel, field)
		}
		search, action := field.X-controlHeight/2, field.X+field.W+controlHeight/2
		check := func(x float32) {
			t.Helper()
			tester.MoveTo(ui.Point{X: x, Y: controlHeight / 2})
			frame := tester.Image()

			for y := 2 * (controlHeight - 1); y < 2*controlHeight; y++ {
				if got := frame.RGBAAt(int(2*x), y); got != line {
					t.Errorf("%s 搜索栏在 (%v, %d) 的底线颜色为 %v，期望 %v", side, 2*x, y, got, line)
				}
			}
		}
		check(search)
		check(action)
		tester.Type("tab")
		check(action)
		tester.Key(0, ui.KeyEscape)
	}
}

// TestSidebarResize 验证两侧整条边缘都能调宽，悬停时只改变分隔线，松手才保存。
func TestSidebarResize(t *testing.T) {
	for _, position := range []string{"left", "right"} {
		t.Run(position, func(t *testing.T) {
			app, _ := newTestApp(t)

			if err := app.settings.Set([]settings.Change{{Path: []string{"tabs", "position"}, Value: position}}); err != nil {
				t.Fatal(err)
			}
			tester := ui.NewTester(app.View, 900, 600)
			t.Cleanup(tester.Close)
			tester.Type("draft")
			edge, direction := 160, 1

			if position == "right" {
				edge, direction = 740, -1
			}
			line := min(edge, edge-direction)
			highlight := pixelColor(app.window.theme.UI.Accent)
			checkWidth := func(want int) {
				t.Helper()

				if bounds, ok := tester.Find(locales.EditorLabel()); !ok || bounds.W != float32(900-want) {
					t.Fatalf("侧栏宽度应为 %d，实际编辑器范围为 %v", want, bounds)
				}
			}

			for _, point := range []ui.Point{{X: float32(edge - 2), Y: 15}, {X: float32(edge + 2), Y: 260}, {X: float32(edge), Y: 585}} {
				tester.MoveTo(point)

				if tester.Cursor() != style.CursorResizeEW {
					t.Fatalf("悬停在 %v 时光标未切换为水平调整", point)
				}
				frame := tester.Image()

				if frame.RGBAAt(line, 15) != highlight || frame.RGBAAt(line, 585) != highlight ||
					frame.RGBAAt(line-1, 15) == highlight || frame.RGBAAt(line+1, 15) == highlight {
					t.Fatal("悬停应只高亮贯穿侧栏的 1px 分隔线")
				}
			}
			start := ui.Point{X: float32(edge + 2), Y: 15}
			end := ui.Point{X: start.X + float32(direction*72), Y: 250}
			before, err := os.ReadFile(app.settings.Path)

			if err != nil {
				t.Fatal(err)
			}
			tester.Press(start, 0)
			tester.MoveTo(end)
			checkWidth(232)

			if data, err := os.ReadFile(app.settings.Path); err != nil || !bytes.Equal(data, before) {
				t.Fatal("拖动途中不应写盘")
			}
			tester.CancelPress()
			checkWidth(160)
			tester.Drag(start, end)
			checkWidth(232)

			if app.settings.Current().Tabs.Width != 232 {
				t.Fatal("松手未保存宽度")
			}
			tester.ClickCount(end, 2)
			checkWidth(160)

			if err := app.settings.Load(); err != nil || app.settings.Current().Tabs.Width != 160 {
				t.Fatal("双击未恢复并保存默认宽度")
			}
			tester.Type("!")

			if got := app.session.activeDoc().Editor.Buffer.String(); got != "draft!" {
				t.Fatalf("调整宽度后编辑器丢失焦点或正文，得到 %q", got)
			}
			tester.Drag(start, ui.Point{X: start.X - float32(direction*100), Y: 250})
			checkWidth(90)

			if app.settings.Current().Tabs.Width != 90 {
				t.Fatal("拖到最窄后应保存 90px")
			}
			start.X = float32(edge - direction*70)
			tester.Drag(start, ui.Point{X: start.X + float32(direction*760), Y: 250})
			checkWidth(750)
			tester.Resize(600, 600)

			if bounds, ok := tester.Find(locales.EditorLabel()); !ok || bounds.W != 150 || app.settings.Current().Tabs.Width != 750 {
				t.Fatalf("缩窗应为编辑区保留 150px 且不改写侧栏宽度，实际 %v，配置 %d", bounds, app.settings.Current().Tabs.Width)
			}
			tester.Resize(900, 600)
			checkWidth(750)
		})
	}
}

// TestSidebarResizeOpenSettings 验证预览保持到异步写盘完成，拖动只记一次编辑，撤销保留手动输入。
func TestSidebarResizeOpenSettings(t *testing.T) {
	app, _ := newTestApp(t)

	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	buffer := doc.Editor.Buffer
	draft := strings.Replace(buffer.String(), `"fontFamily": ""`, `"fontFamily": "Menlo"`, 1)
	buffer.Set(draft)
	queue := &app.session.files
	callbacks := make(chan func(), 1)
	queue.dispatch = func(complete func()) { callbacks <- complete }
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Press(ui.Point{X: 159, Y: 90}, 0)
	tester.MoveTo(ui.Point{X: 171, Y: 90})
	end := ui.Point{X: 199, Y: 90}
	tester.MoveTo(end)
	tester.Release(end)

	if bounds, ok := tester.Find(locales.EditorLabel()); !ok || bounds.X != 200 || queue.result == nil {
		t.Fatal("等待文件写盘时应保持预览宽度")
	}

	for queue.result != nil {
		(<-callbacks)()
	}
	tester.Frame()
	config := app.settings.Current()

	if config.Tabs.Width != 200 || config.Editor.FontFamily != "Menlo" || doc.IsDirty() {
		t.Fatalf("保存后的设置有误 %v", config)
	}
	tester.Key(ui.Cmd, ui.KeyZ)

	if buffer.String() != draft {
		t.Fatalf("撤销未还原拖动前的草稿 %q", buffer.String())
	}
}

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
			if err := os.WriteFile(app.settings.Path, []byte(`{"tabs":{"position":"right"},"theme":"dark"}`), 0o600); err != nil {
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
			tester.MoveTo(ui.Point{X: float32(left + 40), Y: tabCenter(row).Y})
		}
		hover(2)
		frame := tester.Image()
		checkRow := func(row int, background, divider style.Color, hasClose bool) {
			t.Helper()
			top := tabRowTop(row)
			checkPixel := func(x, y int, want style.Color) {
				t.Helper()
				expected := pixelColor(want)

				if actual := frame.RGBAAt(x, y); actual != expected {
					t.Fatalf("row %d at (%d,%d) = %v, want %v", row, x, y, actual, expected)
				}
			}
			checkPixel(left+1, top, background)
			checkPixel(left+sidebarWidth-2, top+controlHeight-1, background)
			checkPixel(edge, top, divider)
			checkPixel(edge, top+controlHeight-1, divider)
			button := ui.Rect{X: float32(left + sidebarWidth - controlHeight), Y: float32(top), W: controlHeight, H: controlHeight}
			isVisible := false

			for _, node := range tester.AccessAll() {
				if node.Name == locales.MenuCloseTab() && node.Bounds == button {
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
