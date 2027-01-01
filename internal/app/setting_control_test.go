package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/settings"
)

// TestSettingControlText 验证文本仅在回车或失焦时提交，长文本不挤动前后缀。
func TestSettingControlText(t *testing.T) {
	field := settings.Field{Type: settings.String, Title: "Font Family", Prefix: "A", Suffix: "B"}
	family := ui.NewSignal("")
	writes := 0
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(200)).Children(func() {
			settingControl(settingField{Field: field}, func() string { return "System Monospace" }, func() any { return family.Get() }, func(value any) {
				writes++

				if value != "Rejected" {
					family.Set(value.(string))
				}
			})
		})
	}, 320, 140)
	t.Cleanup(tester.Close)
	initial, ok := tester.AccessNamed(field.Title)

	if !ok || initial.Placeholder != "System Monospace" || initial.Bounds.H != controlHeight || !tester.HasExactText("A") || !tester.HasExactText("B") {
		t.Fatalf("初始输入框错误：%+v", initial)
	}
	if err := tester.Click(field.Title); err != nil {
		t.Fatal(err)
	}
	tester.Type("Melo")
	tester.Key(0, ui.KeyLeft)
	tester.Key(0, ui.KeyLeft)
	tester.Type("n")
	tester.Type("x")

	if draft, _ := tester.AccessNamed(field.Title); draft.Value != "Menxlo" || !draft.Focused || writes != 0 {
		t.Fatalf("输入时丢失光标位置或提前提交：%+v，%d", draft, writes)
	}
	tester.Key(0, ui.KeyEnter)

	if family.Peek() != "Menxlo" || writes != 1 {
		t.Fatalf("回车后应只提交一次：%q，%d", family.Peek(), writes)
	}
	clickSetting(t, tester, field.Title)
	tester.Key(ui.Cmd, ui.KeyA)
	long := strings.Repeat("W", 100)
	tester.Type(long)

	if next, _ := tester.AccessNamed(field.Title); next.Bounds != initial.Bounds || next.Value != long {
		t.Fatalf("长文本改变了输入框位置或宽度：%+v", next)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Key(0, ui.KeyEnter)

	if next, _ := tester.AccessNamed(field.Title); next.Value != "Menxlo" || writes != 1 {
		t.Fatalf("取消后提交原值不应写入：%+v，%d", next, writes)
	}
	family.Set("Menlo")
	tester.Frame()
	clickSetting(t, tester, field.Title)
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("Rejected")
	tester.SetFocused(false)

	if restored, _ := tester.AccessNamed(field.Title); restored.Value != "Menlo" || writes != 2 {
		t.Fatalf("外部更新触发了保存或写入失败后没有恢复：%+v，%d", restored, writes)
	}
}

// TestSettingControlNumbers 验证整数和小数保留原类型，失焦与回车提交，取消和无效值不写入。
func TestSettingControlNumbers(t *testing.T) {
	width := ui.NewSignal[any](160)
	scale := ui.NewSignal[any](0.5)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(200)).Children(func() {
			settingControl(settingField{Field: settings.Field{Type: settings.Integer, Title: "Width", Minimum: new(1), Suffix: "px"}}, nil, width.Get, width.Set)
			settingControl(settingField{Field: settings.Field{Type: settings.Number, Title: "Scale"}}, nil, scale.Get, scale.Set)
		})
	}, 320, 140)
	t.Cleanup(tester.Close)
	edit := func(title, text string) {
		t.Helper()

		if err := tester.Click(title); err != nil {
			t.Fatal(err)
		}
		tester.Key(ui.Cmd, ui.KeyA)
		tester.Type(text)
	}
	edit("Width", "228")
	input, _ := tester.AccessNamed("Width")
	caret, _ := tester.TextCaret()

	if width.Peek() != 160 || !tester.HasExactText("px") || caret.X < input.Bounds.X+input.Bounds.W-4 {
		t.Fatalf("编辑期间应右对齐并保留原值：%+v，光标 %+v", input, caret)
	}
	tester.Key(0, ui.KeyEscape)

	if input, _ := tester.AccessNamed("Width"); input.Value != "160" {
		t.Fatalf("取消后宽度为 %q", input.Value)
	}

	for _, invalid := range []string{"0", "1.5", "x"} {
		edit("Width", invalid)

		if input, _ := tester.AccessNamed("Width"); !input.Invalid {
			t.Errorf("应标记无效输入 %q", invalid)
		}
		tester.Key(0, ui.KeyEnter)

		if input, _ := tester.AccessNamed("Width"); input.Value != "160" || width.Peek() != 160 || input.Focused {
			t.Fatalf("无效宽度提交后未恢复：%+v", input)
		}
	}
	edit("Width", "240")
	edit("Scale", "1.25")
	tester.Key(0, ui.KeyEnter)

	if width.Peek() != 240 || scale.Peek() != 1.25 {
		t.Fatalf("数值提交的值或类型不符：%#v，%#v", width.Peek(), scale.Peek())
	}
	edit("Width", "320")
	tester.SetFocused(false)

	if width.Peek() != 320 {
		t.Fatal("窗口失去焦点时未保存最新宽度")
	}
}

// TestSettingControlChoices 验证下拉键盘操作、选项值与文案分离以及复选框同步。
func TestSettingControlChoices(t *testing.T) {
	field := settings.Field{Type: settings.String, Title: "Position", Choices: []settings.Choice{
		{Value: "left", Title: "左侧"}, {Value: "right", Title: "右侧"},
	}}
	position := ui.NewSignal[any]("left")
	enabled := ui.NewSignal[any](false)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(200)).Children(func() {
			settingControl(settingField{Field: field}, nil, position.Get, position.Set)
			settingControl(settingField{Field: settings.Field{Type: settings.Boolean, Title: "Enabled"}}, nil, enabled.Get, enabled.Set)
		})
	}, 320, 220)
	t.Cleanup(tester.Close)

	if err := tester.Click("Position"); err != nil {
		t.Fatal(err)
	}
	if trigger, _ := tester.AccessNamed("Position"); !trigger.Expanded || trigger.Bounds.W != 200 || trigger.Bounds.H != controlHeight || !tester.HasExactText("右侧") {
		t.Fatalf("菜单未展开或控件宽高错误：%+v", trigger)
	}
	tester.Key(0, ui.KeyDown)
	tester.Key(0, ui.KeyEnter)

	if trigger, _ := tester.AccessNamed("Position"); trigger.Expanded || trigger.Value != "右侧" || position.Peek() != "right" {
		t.Fatalf("选项映射错误：%+v，%v", trigger, position.Peek())
	}
	if err := tester.Click("Enabled"); err != nil {
		t.Fatal(err)
	}
	if box, _ := tester.AccessNamed("Enabled"); !box.Checked || enabled.Peek() != true || box.Bounds.W != 14 || box.Bounds.H != 14 {
		t.Fatalf("勾选状态或尺寸错误：%+v", box)
	}
	enabled.Set(false)
	position.Set("left")
	tester.Frame()

	if box, _ := tester.AccessNamed("Enabled"); box.Checked || !tester.HasExactText("左侧") {
		t.Fatal("恢复默认值后控件没有同步")
	}
}
