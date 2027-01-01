package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestLanguagePickerPlainText 没有扩展时仍可查看纯文本选项。界面页不借用文本标签的语言。
func TestLanguagePickerPlainText(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()

	if err := tester.Click("Plain Text"); err != nil {
		t.Fatal(err)
	}
	if _, ok := tester.Find("Language mode"); !ok || app.window.overlay.Peek() != overlayLanguage {
		t.Fatal("仅有纯文本时无法打开语言选择器")
	}
	if items := app.resolvePalette("language ", app.paletteContext()).Items; len(items) != 1 || items[0].Label != "Plain Text" || !items[0].IsActive {
		t.Fatalf("没有语言扩展时应只列出当前的纯文本模式：%+v", items)
	}
	tester.Key(0, ui.KeyEscape)

	if app.window.overlay.Peek() != overlayNone || !app.session.activeDoc().Editor.Focused() {
		t.Fatal("取消选择后焦点未回到编辑器")
	}
	if err := app.openSettings(nil); err != nil {
		t.Fatal(err)
	}
	tester.Frame()

	if tester.HasExactText("Plain Text") || len(app.resolvePalette("language", app.paletteContext()).Items) > 0 {
		t.Fatal("设置页仍提供文档语言选择入口")
	}
}

// TestLanguagePickerAndPalette 在只读文档中通过两个入口互相切换，候选导航不改变当前语言。
func TestLanguagePickerAndPalette(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	defer app.extensions.stop()
	callbacks := extensionCallbacks(app.extensions)
	installLuaExtension(t, app, dialogs, callbacks)
	doc := app.session.activeDoc()
	state := doc.Editor
	const draft = "local value = 1"
	state.Buffer.Set(draft)
	state.Select(6, 11)
	selection := state.Selection()
	state.ReadOnly = true
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	plain, ok := tester.Find("Plain Text")

	if !ok {
		t.Fatal("未找到状态栏的语言模式按钮")
	}
	if err := tester.Click("Plain Text"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("Lua"); err != nil {
		t.Fatal(err)
	}
	mode := state.Buffer.Language()
	items := app.resolvePalette("language ", app.paletteContext()).Items

	if mode == nil || mode.Name != "Lua" || !tester.HasExactText("Lua") || len(items) != 2 ||
		items[0].Label != "Plain Text" || items[0].IsActive || items[1].Label != "Lua" || !items[1].IsActive {
		t.Fatalf("状态栏选择 Lua 后命令面板未同步：%+v", items)
	}
	if lua, ok := tester.Find("Lua"); !ok || lua.W >= plain.W || lua.X+lua.W != plain.X+plain.W {
		t.Fatalf("切换到 Lua 后，语言模式按钮应缩短且右端保持原位：%v → %v", plain, lua)
	}
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("language ")

	for index, key := range []ui.Key{ui.KeyTab, ui.KeyUp, ui.KeyDown} {
		tester.Key(0, key)
		want := "language " + items[index%2].Label

		if query, ok := tester.AccessNamed("Command palette query"); !ok || query.Value != want || state.Buffer.Language() != mode {
			t.Fatalf("浏览 %q 时应只补全输入，保留原有 Lua 模式", want)
		}
	}
	tester.Key(0, ui.KeyEnter)

	if state.Buffer.Language() != nil || !tester.HasExactText("Plain Text") || !state.Focused() {
		t.Fatal("命令面板确认后未切回纯文本或未恢复编辑器焦点")
	}
	// 方向键移到 Lua 后，无关主题完成注册不应重置菜单中的键盘选择。
	if err := tester.Click("Plain Text"); err != nil {
		t.Fatal(err)
	}
	tester.Key(0, ui.KeyDown)
	installTestTheme(t, app, dialogs, callbacks)
	tester.Frame()

	if app.menu().ItemByID("theme-ayu-mirage") == nil || app.window.overlay.Peek() != overlayLanguage || state.Buffer.Language() != nil {
		t.Fatal("主题未加载，或加载期间语言菜单被关闭或提前确认")
	}
	tester.Key(0, ui.KeyEnter)

	if state.Buffer.Language() != mode {
		t.Fatal("主题加载后按回车未选中 Lua")
	}
	if !state.ReadOnly || !tester.HasExactText("Untitled") || state.Selection() != selection || state.Buffer.String() != draft || !doc.IsDirty() {
		t.Fatal("切换语言影响了只读状态、文档标题、选区或草稿")
	}
	if !state.Buffer.Undo() || state.Buffer.String() != "" {
		t.Fatal("切换语言破坏了原有撤销记录")
	}
}
