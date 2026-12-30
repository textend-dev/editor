package app

import (
	"maps"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/settings"
)

// testSettingsTable 用包含不同类型列的外部工具表验证实际交互。
func testSettingsTable(t *testing.T, width float32, names ...string) (*ui.Tester, *ui.Signal[[]any]) {
	t.Helper()
	columns := []settings.Field{
		{Key: "name", Title: "Name", Type: settings.String, Default: ""},
		{Key: "timeout", Title: "Timeout", Type: settings.Integer, Default: 30},
		{Key: "enabled", Title: "Enabled", Type: settings.Boolean, Default: true},
		{Key: "arguments", Title: "Arguments", Type: settings.Array, Items: &settings.Field{Type: settings.String}, Default: []any{}},
		{Key: "when", Title: "When", Type: settings.String, Default: "save", Choices: []settings.Choice{{Value: "save", Title: "Save"}, {Value: "open", Title: "Open"}}},
		{Key: "command", Title: "Command", Type: settings.String, Default: ""},
	}
	field := settings.Field{Type: settings.Array, Title: "Tools", Items: &settings.Field{Type: settings.Object, Properties: columns}}
	initial := make([]any, len(names))

	for index, name := range names {
		initial[index] = map[string]any{"name": name, "timeout": 30, "enabled": true, "arguments": []any{"--cache"}, "when": "save", "command": "go", "extra": true}
	}
	items := ui.NewSignalFunc(initial, nil)
	tester := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.PaddingX(pageInset)).Children(func() {
			settingsTable(settingField{Field: field}, func() any { return items.Get() }, func(value any) { items.Set(value.([]any)) },
				func() float32 { return width }, func() { ui.Text(field.Title).Style(style.Grow(1)) })
			ui.Text("Below")
		})
	}, width, 380)
	t.Cleanup(tester.Close)
	tester.Frame()
	return tester, items
}

// TestSettingsTableEditing 验证单格修改、拖拽和快捷键调序不改写原值，不丢失其他列。
func TestSettingsTableEditing(t *testing.T) {
	tester, items := testSettingsTable(t, 980, "Build", "Test", "Run")
	original := items.Peek()

	clickSetting(t, tester, "Timeout item 1")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("42")
	tester.Key(ui.Alt, ui.KeyDown)
	tester.Frame()
	moved := items.Peek()[1].(map[string]any)

	if moved["name"] != "Build" || moved["timeout"] != 42 || moved["extra"] != true || !tester.Focused("Timeout item 2") {
		t.Fatalf("调序后的列值或焦点错误：%#v", items.Peek())
	}
	if original[0].(map[string]any)["timeout"] != 30 {
		t.Fatal("编辑单元格改动了原行")
	}
	want := maps.Clone(moved)
	want["name"] = "Rebuild"
	clickSetting(t, tester, "Name item 2")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("Rebuild")

	if items.Peek()[1].(map[string]any)["name"] != "Build" {
		t.Fatal("拖动前已保存文本草稿")
	}
	source, _ := tester.Find("Move item 2")
	target, _ := tester.Find("Move item 3")
	tester.Drag(source.Center(), target.Center())
	tester.Frame()

	if !reflect.DeepEqual(items.Peek()[2], want) || items.Peek()[1].(map[string]any)["name"] != "Run" {
		t.Fatalf("手柄拖动没有移动整行：%v", items.Peek())
	}
	clickSetting(t, tester, "Enabled item 3")
	tester.Frame()

	if items.Peek()[2].(map[string]any)["enabled"] != false {
		t.Fatal("布尔单元格未更新")
	}
	clickSetting(t, tester, "Arguments item 3")
	tester.Frame()

	if !tester.Focused("Arguments item 3 item 1") {
		t.Fatal("未打开单元格的数组编辑浮层")
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("--no-cache")

	if !reflect.DeepEqual(items.Peek()[2].(map[string]any)["arguments"], []any{"--cache"}) {
		t.Fatal("嵌套数组在输入时提前保存")
	}
	tester.Key(0, ui.KeyEnter)

	if !reflect.DeepEqual(items.Peek()[2].(map[string]any)["arguments"], []any{"--no-cache"}) {
		t.Fatal("数组单元格未更新")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	clickSetting(t, tester, "When item 3")
	clickSetting(t, tester, "Open")

	if items.Peek()[2].(map[string]any)["when"] != "open" {
		t.Fatal("下拉单元格没有写入选项的实际值")
	}
}

// TestSettingsTableRows 验证添加行使用各列默认值，清空后仍可以继续添加。
func TestSettingsTableRows(t *testing.T) {
	tester, items := testSettingsTable(t, 540)

	clickSetting(t, tester, "Add item")
	tester.Frame()
	want := []any{map[string]any{"name": "", "timeout": 30, "enabled": true, "arguments": []any{}, "when": "save", "command": ""}}

	if !reflect.DeepEqual(items.Peek(), want) || !tester.Focused("Name item 1") {
		t.Fatalf("新增行的初值或焦点错误：%v", items.Peek())
	}
	clickSetting(t, tester, "Remove item 1")
	tester.Frame()

	if !reflect.DeepEqual(items.Peek(), []any{}) || !tester.Focused("Add item") {
		t.Fatalf("删除最后一行后焦点错误：%v", items.Peek())
	}
}

// TestSettingsTableScroll 验证超过四行后表内滚动，首列固定取决于可用宽度。
func TestSettingsTableScroll(t *testing.T) {
	for _, width := range []float32{558, 560} {
		tester, items := testSettingsTable(t, width, "A", "B", "C", "D", "E", "F")
		below, _ := tester.Find("Below")
		header, _ := tester.Find("Name")
		first, _ := tester.Find("Name item 1")
		last, _ := tester.Find("Command item 1")
		remove, _ := tester.Find("Remove item 1")

		clickSetting(t, tester, "Next columns")
		tester.Advance(time.Second)
		firstAfter, _ := tester.Find("Name item 1")
		lastAfter, _ := tester.Find("Command item 1")
		removeAfter, _ := tester.Find("Remove item 1")

		if lastAfter.X >= last.X || (firstAfter.X == first.X) != (width >= 560) || removeAfter != remove {
			t.Fatalf("宽度 %v，翻页前后首列 %v %v，末列 %v %v，删除 %v %v", width, first, firstAfter, last, lastAfter, remove, removeAfter)
		}
		clickSetting(t, tester, "Previous columns")
		tester.Advance(time.Second)
		tester.Scroll(first.Center(), 0, 500)
		tester.Advance(time.Second)
		newHeader, _ := tester.Find("Name")
		bottom, _ := tester.Find("Name item 6")

		if newHeader != header || bottom.Y < header.Y+header.H || bottom.Y+bottom.H > below.Y {
			t.Fatalf("表头或表内滚动错误：%v %v %v %v", header, newHeader, bottom, below)
		}
		clickSetting(t, tester, "Add item")
		tester.Advance(time.Second)
		added, _ := tester.Find("Name item 7")
		after, _ := tester.Find("Below")

		if !tester.Focused("Name item 7") || len(items.Peek()) != 7 || after != below || added.Y+added.H > below.Y {
			t.Fatalf("新增行没有在表内滚动可见：%v %v %v", below, after, added)
		}
	}
}

// TestSettingsTableFocus 验证键盘跨列和调序时，固定的表头和侧边操作区不会遮住焦点。
func TestSettingsTableFocus(t *testing.T) {
	tester, _ := testSettingsTable(t, 560, "Build", "Test", "Run", "Send", "Create", "Do")
	below, _ := tester.Find("Below")
	header, _ := tester.Find("Name")
	first, _ := tester.Find("Name item 1")
	remove, _ := tester.Find("Remove item 1")

	clickSetting(t, tester, "Name item 1")

	for _, modifiers := range []ui.Modifiers{0, ui.Shift} {
		columns := []string{"Timeout", "Enabled", "Arguments", "When", "Command"}

		if modifiers == ui.Shift {
			columns = []string{"When", "Arguments", "Enabled", "Timeout"}
		}

		for _, column := range columns {
			tester.Key(modifiers, ui.KeyTab)
			tester.Advance(time.Second)
			name := column + " item 1"
			cell, ok := tester.Find(name)

			if !ok || !tester.Focused(name) || cell.X < first.X+first.W || cell.X+cell.W > remove.X {
				t.Fatalf("单元格 %s 被挡住或失去焦点：%v", name, cell)
			}
		}
	}

	for range 5 {
		tester.Key(ui.Alt, ui.KeyDown)
		tester.Advance(time.Second)
	}
	bottom, _ := tester.Find("Timeout item 6")

	if !tester.Focused("Timeout item 6") || bottom.Y+bottom.H > below.Y {
		t.Fatalf("调序到最后一行后焦点不可见：%v", bottom)
	}
	for range 4 {
		tester.Key(ui.Alt, ui.KeyUp)
		tester.Advance(time.Second)
	}
	top, _ := tester.Find("Timeout item 2")

	if !tester.Focused("Timeout item 2") || top.Y < header.Y+header.H {
		t.Fatalf("向上调序后焦点被表头遮住：%v", top)
	}
}
