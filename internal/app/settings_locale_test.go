package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/locales"
)

// TestApplicationSettingsLocale 切换界面语言时，宽度输入框保留草稿、选区和焦点。
func TestApplicationSettingsLocale(t *testing.T) {
	app, _ := newTestApp(t)
	installChinesePack(t)
	tester := ui.NewTester(app.View, 1000, 820)
	t.Cleanup(tester.Close)
	defer tester.SetLocale("")
	tester.Key(ui.Cmd, ui.KeyComma)
	clickSetting(t, tester, "Width")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("222")
	tester.Key(ui.Shift, ui.KeyLeft)
	tester.SetLocale("zh")
	input, ok := tester.AccessByRole(ui.RoleTextField, "宽度")

	if !ok || !input.Focused || input.Value != "222" || input.SelStart != 2 || input.SelEnd != 3 {
		t.Fatalf("切换语言后应仍选中末位数字，得到 %+v", input)
	}
	if width := app.settings.Current().Tabs.Width; width != 160 {
		t.Fatalf("切换语言提前提交了宽度 %d", width)
	}
	tester.Type("4")
	tester.Key(0, ui.KeyEnter)

	if width := app.settings.Current().Tabs.Width; width != 224 {
		t.Fatalf("替换末位数字后应提交 224，得到 %d", width)
	}
	clickSetting(t, tester, "搜索设置")
	tester.Type("像素")

	if !tester.HasExactText("标签页") || !tester.HasExactText("宽度") || tester.HasExactText("位置") {
		t.Fatalf("按中文说明搜索得到 %v", tester.Texts())
	}
	tester.SetLocale("en")

	if !tester.HasExactText("No matching settings") {
		t.Fatalf("未按英文重新匹配搜索词：%v", tester.Texts())
	}
}

// TestExtensionSettingsLocale 与文档分屏时，切换语言保留禁用扩展的数字草稿、选区和焦点。
func TestExtensionSettingsLocale(t *testing.T) {
	app, _ := newTestApp(t)
	root := filepath.Dir(filepath.Dir(app.settings.Path))
	const name = "textend-extension-minimap"
	dir := filepath.Join(root, "extensions", name)

	for _, sub := range []string{"src", "i18n"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	for file, contents := range map[string]string{
		"src/index.ts": "throw new Error('never run')",
		"package.json": `{"name":"textend-extension-minimap","version":"1.0.0","textend":{"id":"minimap","name":"Minimap"},"exports":"./src/index.ts"}`,
		"schema.json": `{"type":"object","properties":{
			"view":{"type":"object","title":"t:appearance","properties":{
				"size":{"type":"integer","title":"t:width","description":"t:hint","x-prefix":"t:limit","x-suffix":"t:unit","default":80}
			}},
			"side":{"type":"string","title":"Position","default":"left","oneOf":[
				{"const":"left","title":"t:left"},{"const":"right","title":"t:right"}
			]},
			"rules":{"type":"array","title":"t:missingTitle","default":[{"pattern":"t:width"}],
				"items":{"type":"object","properties":{
					"pattern":{"type":"string","title":"t:pattern","default":""}
				}}
			}
		}}`,
		"i18n/en.json": `{"appearance":"Appearance","width":"Width","hint":"Width in pixels","limit":"Max","unit":"px","left":"Left","right":"Right","pattern":"Pattern"}`,
		"i18n/zh.json": `{"appearance":"外观","width":"宽度","hint":"按像素设置宽度","unit":"像素","left":"左侧","right":"右侧","pattern":"匹配规则"}`,
	} {
		writeExtensionFile(t, dir, file, contents)
	}
	app.initExtensions(root)
	t.Cleanup(app.extensions.stop)
	config := app.extensions.settings[name]

	if config == nil || len(locales.Catalog.Languages()) != 1 {
		t.Fatal("未读取设置或扩展私有翻译改变了应用语言列表")
	}
	installChinesePack(t)
	layout := &app.session.layout
	document := layout.current()

	if err := app.openSettings(nil); err != nil {
		t.Fatal(err)
	}
	if !layout.split(layout.current(), document, splitRight) {
		t.Fatal("设置与文档分屏失败")
	}
	// 模拟恢复包含设置页的窗口，首次挂载时 Dock 就要读取本地化的标签标题。
	var dock *mygo.Menu
	tester := ui.NewTester(func() {
		app.View()
		app.watchDockTabs(func(menu *mygo.Menu) { dock = menu })
	}, 1280, 720)
	t.Cleanup(tester.Close)
	defer tester.SetLocale("")
	clickSetting(t, tester, "Extensions")
	clickSetting(t, tester, "Width")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("123")
	tester.Key(ui.Shift, ui.KeyLeft)

	if input, ok := tester.AccessByRole(ui.RoleTextField, "Width"); !ok || !input.Focused || input.Value != "123" {
		t.Fatalf("输入失败 %+v", input)
	}
	tester.SetLocale("zh")

	for _, label := range []string{"已禁用", "外观", "宽度", "按像素设置宽度", "Max", "像素", "Position", "左侧", "missingTitle", "匹配规则"} {
		if !tester.HasExactText(label) {
			t.Fatalf("缺少文案 %q，实际显示 %v", label, tester.Texts())
		}
	}
	if cell, ok := tester.AccessByRole(ui.RoleTextField, "匹配规则 第 1 项"); !ok || cell.Value != "t:width" {
		t.Fatalf("表头和单元格标签应翻译，默认值应保持原文，得到 %+v", cell)
	}
	size := []string{"view", "size"}
	input, ok := tester.AccessByRole(ui.RoleTextField, "宽度")

	if !ok || !input.Focused || input.Value != "123" || config.value(size) != 80 {
		t.Fatalf("切换语言后焦点为 %v，草稿为 %q，设置值为 %v", input.Focused, input.Value, config.value(size))
	}
	if items := dock.Items(); len(items) != 2 || items[1].Label != "设置" {
		t.Fatalf("Dock 中的设置标签没有随语言更新，得到 %+v", items)
	}
	tester.Type("4")
	tester.Key(0, ui.KeyEnter)

	if config.value(size) != 124 {
		t.Fatalf("切换语言丢失草稿或选区，实际提交 %v", config.value(size))
	}
	clickSetting(t, tester, "左侧")
	clickSetting(t, tester, "右侧")

	if config.value([]string{"side"}) != "right" {
		t.Fatal("选择翻译后的选项应写入原始 const")
	}
	clickSetting(t, tester, "搜索设置")
	tester.Type("按像素")

	if !tester.HasExactText("宽度") || tester.HasExactText("Position") {
		t.Fatalf("按翻译后的说明搜索得到 %v", tester.Texts())
	}
	tester.SetLocale("en")

	if !tester.HasExactText("No matching settings") {
		t.Fatalf("原搜索词没有按当前语言重新匹配 %v", tester.Texts())
	}
}
