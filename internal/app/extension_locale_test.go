package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestExtensionLocale 通过扩展面板管理中文包，切换语言后仍能撤销和重做原文档的输入。
func TestExtensionLocale(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	defer app.extensions.stop()
	callbacks := extensionCallbacks(app.extensions)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	defer tester.SetLocale("")
	tester.SetSystemMenus(true)
	click := func(label string) { clickExtension(t, tester, label) }
	checkLanguages := func(want ...string) {
		t.Helper()
		var labels []string

		for _, item := range app.menu().ItemByID("locale").Submenu {
			labels = append(labels, item.Label)
		}

		if !slices.Equal(labels, want) {
			t.Fatalf("语言菜单为 %v，预期 %v", labels, want)
		}
	}
	finish := func(status string) {
		t.Helper()
		receiveExtension(t, callbacks)
		tester.Frame()

		if len(dialogs.errors) != 0 || !tester.HasExactText(status) {
			t.Fatalf("未看到 %q，页面为 %v，错误为 %v", status, tester.Texts(), dialogs.errors)
		}
	}
	doc := app.session.activeDoc()
	tester.Type("draft")
	checkLanguages("English")

	if err := app.openExtensions(nil); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	dialogs.openPath = "../../extensions/locale-zh"
	click("Add Extension")

	if err := tester.ChooseMenuItem("Load Development Extension…"); err != nil {
		t.Fatal(err)
	}
	finish("Enabling…")
	checkLanguages("English")
	finish("Enabled")
	checkLanguages("English", "中文")

	// 仅切换测试窗口的语言，避免覆盖本机保存的语言选择。
	tester.SetLocale("zh")
	click("已启用")
	click("重新加载")
	finish("已启用")
	checkLanguages("English", "中文")
	click("已启用")
	click("禁用")
	finish("Disabled")
	checkLanguages("English")
	click("Untitled")

	if app.session.activeDoc() != doc || !doc.IsDirty() || doc.Editor.Buffer.String() != "draft" {
		t.Fatal("重载或禁用中文扩展后原文档的草稿丢失")
	}
	tester.Key(ui.Cmd, ui.KeyZ)

	if doc.Editor.Buffer.Len() != 0 {
		t.Fatal("语言扩展状态改变后无法撤销原来的输入")
	}
	tester.SetLocale("en")
	click("Extensions")
	click("Disabled")
	click("Enable")
	finish("Enabled")
	checkLanguages("English", "中文")
	tester.SetLocale("zh")
	click("Untitled")
	tester.Key(ui.Cmd|ui.Shift, ui.KeyZ)

	if !tester.HasExactText("新建标签页") || app.session.activeDoc() != doc || !doc.IsDirty() || doc.Editor.Buffer.String() != "draft" {
		t.Fatalf("再次启用中文扩展后界面或重做结果有误：%v", tester.Texts())
	}
}
