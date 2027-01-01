package app

import (
	"reflect"
	"slices"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/settings"
)

// TestArrayPreview 验证分隔符、重复元素和易混淆的空白只影响预览文字。
func TestArrayPreview(t *testing.T) {
	items := []any{"", "a,b", "a ", " x", "a\nb", `a"b`, "ok", "ok", true, false, 1, 1.5}

	field := settingField{Field: settings.Field{Items: &settings.Field{}}}

	if got := field.arrayPreview(items); got != `"", "a,b", "a ", " x", "a\nb", "a\"b", ok, ok, On, Off, 1, 1.5` || field.arrayPreview(nil) != "None" {
		t.Fatalf("数组预览错误：%q", got)
	}
}

// testArrayEditor 让浮层复用实际控件，用独立信号记录提交后的数组。
func testArrayEditor(t *testing.T, item settings.Field, initial []any) (*ui.Tester, *ui.Signal[[]any]) {
	t.Helper()
	values := ui.NewSignalFunc(initial, nil)
	field := settings.Field{Type: settings.Array, Title: "Arguments", Items: &item}
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(240)).Children(func() {
			settingControl(settingField{Field: field}, nil, func() any { return values.Get() }, func(next any) { values.Set(next.([]any)) })
			ui.Text("Below")
		})
	}, 360, 640)
	t.Cleanup(tester.Close)
	tester.Frame()
	below, _ := tester.Find("Below")

	if err := tester.Click("Arguments"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	anchor, _ := tester.Find("Arguments")
	add, ok := tester.Find("Add item")

	if !ok || anchor.H != controlHeight || anchor.W != add.W+2 {
		t.Fatalf("预览行或面板宽度错误：%v，%v", anchor, add)
	}
	if current, _ := tester.Find("Below"); current != below {
		t.Fatal("浮层改变了下方元素位置")
	}
	return tester, values
}

// TestArrayEditing 验证焦点、可重复的值及键盘和鼠标调序，不更改原始切片。
func TestArrayEditing(t *testing.T) {
	initial := []any{"a", "b", "a"}
	tester, values := testArrayEditor(t, settings.Field{Type: settings.String}, initial)

	if !tester.Focused("Arguments item 1") {
		t.Fatal("打开浮层未聚焦首行")
	}
	tester.Key(ui.Alt, ui.KeyDown)
	tester.Frame()

	if !slices.Equal(values.Peek(), []any{"b", "a", "a"}) || !tester.Focused("Arguments item 2") {
		t.Fatalf("键盘调序后未聚焦对应行：%v", values.Peek())
	}
	source, _ := tester.Find("Move item 1")
	target, _ := tester.Find("Move item 3")
	tester.Drag(source.Center(), target.Center())
	tester.Frame()

	if !slices.Equal(values.Peek(), []any{"a", "a", "b"}) || !tester.Focused("Arguments item 3") {
		t.Fatalf("拖动调序失败：%v", values.Peek())
	}
	if err := tester.Click("Remove item 3"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()

	if !slices.Equal(values.Peek(), []any{"a", "a"}) || !tester.Focused("Arguments item 2") {
		t.Fatalf("删除末行后未聚焦上一行：%v", values.Peek())
	}
	if err := tester.Click("Add item"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Type("one,two")
	tester.Key(0, ui.KeyEnter)
	tester.Key(0, ui.KeyEscape)
	tester.Frame()

	if !slices.Equal(values.Peek(), []any{"a", "a", "one,two"}) || !tester.Focused("Arguments") {
		t.Fatalf("新增项或焦点错误：%v", values.Peek())
	}
	if !slices.Equal(initial, []any{"a", "b", "a"}) {
		t.Fatalf("默认数组被改写：%v", initial)
	}
	if err := tester.Click("Arguments"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()

	if _, ok := tester.Find("Arguments item 3"); !ok || !tester.Focused("Arguments item 1") {
		t.Fatal("重新打开时没有恢复已修改的列表")
	}
}

// TestArrayTextDraft 有草稿时 Esc 只取消输入，点击浮层外部时提交新值。
func TestArrayTextDraft(t *testing.T) {
	tester, values := testArrayEditor(t, settings.Field{Type: settings.String}, []any{"--stdio"})
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("--temp")

	if values.Peek()[0] != "--stdio" {
		t.Fatalf("输入中提前保存：%v", values.Peek())
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()

	if input, _ := tester.AccessNamed("Arguments item 1"); !input.Focused || input.Value != "--stdio" || values.Peek()[0] != "--stdio" {
		t.Fatalf("取消草稿后应在原输入框中恢复原值：%+v，%v", input, values.Peek())
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("--verbose")
	tester.ClickAt(ui.Point{X: 300, Y: 300})
	tester.Frame()

	if values.Peek()[0] != "--verbose" || !tester.HasExactText("--verbose") {
		t.Fatalf("关闭浮层时未提交文本：%v", values.Peek())
	}
}

// TestArrayTypes 验证空数组可添加不同类型的项，删除最后一项后焦点回到添加按钮。
func TestArrayTypes(t *testing.T) {
	for _, test := range []struct {
		item settings.Field
		want any
	}{
		{settings.Field{Type: settings.Boolean}, false},
		{settings.Field{Type: settings.Integer, Minimum: new(2)}, 2},
		{settings.Field{Type: settings.Number}, 0.0},
		{settings.Field{Type: settings.String, Default: "x"}, "x"},
	} {
		t.Run(string(test.item.Type), func(t *testing.T) {
			tester, values := testArrayEditor(t, test.item, []any{})

			if err := tester.Click("Add item"); err != nil {
				t.Fatal(err)
			}
			tester.Frame()

			if !reflect.DeepEqual(values.Peek(), []any{test.want}) || !tester.Focused("Arguments item 1") {
				t.Fatalf("添加项目的类型、值或焦点错误：%#v", values.Peek())
			}
			if err := tester.Click("Remove item 1"); err != nil {
				t.Fatal(err)
			}
			tester.Frame()

			if !reflect.DeepEqual(values.Peek(), []any{}) || !tester.Focused("Add item") {
				t.Fatalf("移除全部元素后未保留空数组或焦点：%#v", values.Peek())
			}
		})
	}
}

// TestArrayScroll 验证长数组只滚动浮层的内部列表，添加按钮始终可见。
func TestArrayScroll(t *testing.T) {
	tester, values := testArrayEditor(t, settings.Field{Type: settings.String}, []any{"1", "2", "3", "4", "5", "6", "7", "8"})
	before, _ := tester.Find("Add item")

	if err := tester.Click("Add item"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	after, _ := tester.Find("Add item")
	last, _ := tester.Find("Arguments item 9")

	if before != after || last.Y+last.H > after.Y || len(values.Peek()) != 9 || !tester.Focused("Arguments item 9") {
		t.Fatalf("长数组新增后滚动或焦点错误：%v，%v，%v", before, after, last)
	}
}

// TestArrayEditThenMove 验证编辑中的数值调序时随原项一起移动。
func TestArrayEditThenMove(t *testing.T) {
	tester, values := testArrayEditor(t, settings.Field{Type: settings.Integer}, []any{10, 20})
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("14")
	tester.Key(ui.Alt, ui.KeyDown)
	tester.Frame()

	if !slices.Equal(values.Peek(), []any{20, 14}) || !tester.Focused("Arguments item 2") {
		t.Fatalf("调序丢失正在编辑的数值：%#v", values.Peek())
	}
}

// TestArrayDismiss 点击浮层外部要先提交正在编辑的数字。
func TestArrayDismiss(t *testing.T) {
	tester, values := testArrayEditor(t, settings.Field{Type: settings.Number}, []any{1.0, 2.0})
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("3.5")
	tester.ClickAt(ui.Point{X: 300, Y: 300})
	tester.Frame()

	if !slices.Equal(values.Peek(), []any{3.5, 2.0}) || !tester.HasExactText("3.5, 2") {
		t.Fatalf("关闭浮层时没有提交正在输入的数字：%#v", values.Peek())
	}
}
