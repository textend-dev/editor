package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/text"
)

// clickSetting 用可访问名称定位操作，找不到时列出当前页面内容。
func clickSetting(t *testing.T, tester *ui.Tester, title string) {
	t.Helper()

	if err := tester.Click(title); err != nil {
		t.Fatalf("点击 %q 失败：%v，%v", title, err, tester.Texts())
	}
}

// TestSettingsPage 验证应用设置的提交、搜索、布局、单项和分组恢复。
func TestSettingsPage(t *testing.T) {
	app, dialogs := newTestApp(t)
	tester := ui.NewTester(app.View, 1000, 740)
	t.Cleanup(tester.Close)
	draft := app.session.activeDoc()
	tester.Type("draft")
	tester.Key(ui.Cmd, ui.KeyComma)
	item := app.session.layout.current()
	page, ok := item.content.(*settingsPage)

	if !ok || !tester.HasExactText("Application") || !tester.HasExactText("Font Family") || !draft.IsDirty() {
		t.Fatalf("设置页打开错误：%v", tester.Texts())
	}
	if _, err := os.Stat(app.settings.Path); err != nil {
		t.Fatal(err)
	}
	clickSetting(t, tester, "Font Family")
	tester.Type("Men")
	tester.Type("lo")

	if draft.Editor.Font.Family != "" || !tester.Focused("Font Family") {
		t.Fatalf("输入字体时控件失焦或配置提前生效：%q", draft.Editor.Font.Family)
	}
	clickSetting(t, tester, "Stop Scrolling at File End")

	if !draft.Editor.NoScrollPastEnd || draft.Editor.Font.Family != "Menlo" || !tester.HasExactText("Restore Defaults") {
		t.Fatal("字体框失焦或点击复选框后未生效")
	}
	dialogs.confirmResult.Button = 1
	clickSetting(t, tester, "Restore Defaults")

	if !strings.Contains(dialogs.confirmOptions.Message, "Editor") || draft.Editor.Font.Family != "Menlo" {
		t.Fatalf("取消分组恢复失败：%+v", dialogs.confirmOptions)
	}
	clickSetting(t, tester, "Search settings")
	tester.Type("font")

	if tester.HasExactText("Restore Defaults") || tester.HasExactText("Width") {
		t.Fatal(tester.Texts())
	}
	clickSetting(t, tester, "Restore Font Family to System Monospace")

	if draft.Editor.Font.Family != "" || !draft.Editor.NoScrollPastEnd {
		t.Fatal("单项恢复改变了其他配置")
	}
	clickSetting(t, tester, "Extensions")
	empty, found := tester.Find("No extensions with settings")

	if !found {
		t.Fatal(tester.Texts())
	}
	clickSetting(t, tester, "Search settings")
	tester.Type("Minimap")
	filtered, found := tester.Find("No matching settings")

	if !found || empty.Center() != filtered.Center() || tester.HasExactText("Clear search") {
		t.Fatalf("搜索后空状态提示应原位显示：%v → %v，%v", empty.Center(), filtered.Center(), tester.Texts())
	}
	clickSetting(t, tester, "Application")

	if page.application.search.Peek() != "font" || page.extensions.search.Peek() != "Minimap" {
		t.Fatal("搜索词混用")
	}
	clickSetting(t, tester, "Search settings")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Key(0, ui.KeyBackspace)
	dialogs.confirmResult.Button = 0
	clickSetting(t, tester, "Restore Defaults")

	if draft.Editor.NoScrollPastEnd || tester.HasExactText("Restore Defaults") {
		t.Fatal(tester.Texts())
	}
	clickSetting(t, tester, "Width")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("210")
	tester.Key(0, ui.KeyEnter)

	if app.settings.Current().Tabs.Width != 210 {
		t.Fatal(app.settings.Current())
	}
	clickSetting(t, tester, "Restore Width to 160")

	if app.settings.Current().Tabs.Width != 160 {
		t.Fatal(app.settings.Current())
	}
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("open-settings")
	tester.Key(0, ui.KeyEnter)

	if app.session.layout.current() != item || app.session.tabCount() != 2 {
		t.Fatal("命令面板重复创建了设置页")
	}
}

// TestSettingsGroupEdit 修改已经打开的 JSON 时保留手动输入、未知键、换行和一次撤销的边界。
func TestSettingsGroupEdit(t *testing.T) {
	app, _ := newTestApp(t)

	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	source := "{\r\n  \"editor\":{\"lineNumbers\":\"off\",\n \"custom\":1,\r\n \"fontFamily\":\"Menlo\",\"noScrollPastEnd\":true},\r\n \"unknown\":5, \"theme\":\"light\"\n}"
	doc.Editor.Buffer.EditWithLineEndings(editor.Edit{End: doc.Editor.Buffer.Len(), Text: source})

	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	draft := strings.Replace(source, "unknown", "handEdited", 1)
	doc.Editor.Buffer.EditWithLineEndings(editor.Edit{End: doc.Editor.Buffer.Len(), Text: draft})
	tester := ui.NewTester(app.View, 1000, 750)
	t.Cleanup(tester.Close)
	tester.Key(ui.Cmd, ui.KeyComma)
	clickSetting(t, tester, "Restore Defaults")
	expected := strings.NewReplacer("off", "on", "Menlo", "", "true", "false").Replace(draft)
	saved, err := os.ReadFile(doc.Path)

	if err != nil || string(saved) != expected || doc.IsDirty() || !doc.Editor.Buffer.Undo() || text.WithLineEndings(doc.Editor.Buffer) != draft {
		t.Fatalf("分组写盘或撤销错误：%v，%q，%q", err, saved, text.WithLineEndings(doc.Editor.Buffer))
	}
}

// TestSettingsSession 验证两个内置页面单独组成的分屏也能恢复，重复打开只切换焦点。
func TestSettingsSession(t *testing.T) {
	app, _ := newTestApp(t)
	blank := app.session.layout.current()

	if err := app.openSettings(nil); err != nil {
		t.Fatal(err)
	}
	item := app.session.layout.current()

	if err := app.openExtensions(nil); err != nil {
		t.Fatal(err)
	}
	layout := &app.session.layout

	if !layout.split(item, layout.current(), splitRight) {
		t.Fatal("无法分屏")
	}
	if err := app.closeTab(nil, blank); err != nil {
		t.Fatal(err)
	}
	expected := layout.saveGroups()

	if err := app.saveSession(); err != nil {
		t.Fatal(err)
	}
	next, _ := newTestApp(t)
	next.sessionStore = app.sessionStore

	if restored, err := next.restoreSession(); !restored || err != nil {
		t.Fatalf("会话恢复失败：%v", err)
	}
	if !reflect.DeepEqual(expected, next.session.layout.saveGroups()) || next.session.activeDoc() != nil {
		t.Fatal("页面焦点或分屏布局丢失")
	}
	action := next.menu().ItemByID("open-settings")
	action.Click(action, nil)

	if next.session.layout.current().id != item.id || next.session.tabCount() != 2 {
		t.Fatal("重复打开了设置标签")
	}
}

// TestExtensionSettingsPage 从禁用扩展进入配置，检查共享控件、嵌套键、搜索和恢复。
func TestExtensionSettingsPage(t *testing.T) {
	app, dialogs := newTestApp(t)
	root := filepath.Dir(filepath.Dir(app.settings.Path))
	dir := t.TempDir()
	const name = "@textend/extension-minimap"

	for file, contents := range map[string]string{
		"main.ts":      "const minimap: boolean = true",
		"package.json": `{"name":"@textend/extension-minimap","textend":{"id":"minimap","name":"Minimap"},"exports":"./main.ts"}`,
		"schema.json": `{"type":"object","properties":{
			"view":{"type":"object","title":"View","properties":{
				"inner":{"type":"object","properties":{
					"size":{"type":"object","title":"Size","properties":{
						"width":{"type":"integer","title":"Width","minimum":1,"default":80,"x-suffix":"px"}
					}}
				}}
			}},
			"enabled":{"type":"boolean","title":"Show Minimap","default":true},
			"arguments":{"type":"array","title":"Arguments","items":{"type":"string"},"default":["--a","--a","x,y"]}
		}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	app.initExtensions(root)
	t.Cleanup(app.extensions.stop)
	callbacks := extensionCallbacks(app.extensions)
	app.extensions.run("", manageExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		return loader.Add(ctx, dir, extension.Development)
	}, func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)
	tester := ui.NewTester(app.View, 1000, 700)
	t.Cleanup(tester.Close)
	tester.Key(ui.Cmd, ui.KeyComma)
	page := app.session.layout.current().content.(*settingsPage)
	page.application.search.Set("font")
	page.extensions.search.Set("unmatched")

	if err := app.openExtensions(nil); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	clickSetting(t, tester, "Enabled")
	clickSetting(t, tester, "Disable")
	receiveExtension(t, callbacks)
	tester.Frame()
	config := app.extensions.settings[name]

	if config == nil || config.path != filepath.Join(root, "config", "extensions", "minimap.json") {
		t.Fatal("未读取扩展设置")
	}
	path := []string{"view", "inner", "size", "width"}
	data, err := os.ReadFile(config.path)

	if err != nil || !json.Valid(data) || !strings.Contains(string(data), `"width": 80`) || !strings.Contains(string(data), `"enabled": true`) {
		t.Fatalf("初始化配置失败：%v，%s", err, data)
	}
	clickSetting(t, tester, "Disabled")
	clickSetting(t, tester, "Settings…")
	tester.Frame()

	if page.application.search.Peek() != "font" || page.extensions.search.Peek() != "" || !tester.HasExactText("View › Size") || !tester.HasExactText("Show Minimap") {
		t.Fatal(tester.Texts())
	}
	clickSetting(t, tester, "Width")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("120")
	tester.Key(0, ui.KeyEnter)

	if config.value(path) != 120 || app.settings.Current().Tabs.Width != 160 {
		t.Fatalf("宽度值混用：%v", config.value(path))
	}
	clickSetting(t, tester, "Restore Width to 80")

	if config.value(path) != 80 {
		t.Fatal(config.value(path))
	}
	clickSetting(t, tester, "Show Minimap")
	clickSetting(t, tester, "Restore Defaults")

	if !strings.Contains(dialogs.confirmOptions.Message, "Minimap") || config.value([]string{"enabled"}) != true {
		t.Fatal("按扩展恢复失败")
	}
	clickSetting(t, tester, "Search settings")
	tester.Type("view")

	if !tester.HasExactText("Width") || tester.HasExactText("Show Minimap") {
		t.Fatal(tester.Texts())
	}
}

// TestSettingsGeneral 主题写入根键，界面语言仍由 MyGo 保存。切换语言和搜索不改变窄屏布局。
func TestSettingsGeneral(t *testing.T) {
	app, _ := newTestApp(t)
	app.initExtensions(filepath.Dir(filepath.Dir(app.settings.Path)))
	t.Cleanup(app.extensions.stop)
	tester := ui.NewTester(app.View, 900, 768)
	t.Cleanup(tester.Close)
	tester.Key(ui.Cmd, ui.KeyComma)
	installChinesePack(t)
	app.extensions.statuses.Set(app.extensions.statuses.Peek())
	tester.Frame()
	clickSetting(t, tester, "English")

	if !tester.HasExactText("中文") {
		t.Fatal("安装语言包后下拉框仍然只显示原有选项")
	}
	tester.Key(0, ui.KeyEscape)
	clickSetting(t, tester, "Light")
	tester.Key(0, ui.KeyDown)
	tester.Key(0, ui.KeyEnter)
	data, err := os.ReadFile(app.settings.Path)
	var root map[string]any

	if err != nil || json.Unmarshal(data, &root) != nil || root["theme"] != "dark" || root["general"] != nil || root["locale"] != nil {
		t.Fatalf("主题或语言写入位置错误：%s，%v", data, err)
	}
	for _, width := range []float32{900, 600, 520} {
		tester.Resize(width, 768)
		tester.Frame()
		left := float32(app.settings.Current().Tabs.Width)
		tab, _ := tester.AccessByRole(ui.RoleText, "Application")
		group, _ := tester.AccessByRole(ui.RoleText, "General")
		search, _ := tester.AccessByRole(ui.RoleTextField, "Search settings")
		label, _ := tester.AccessByRole(ui.RoleText, "Font Family")

		if tab.Bounds.X != left+8 || group.Bounds.X != tab.Bounds.X || search.Bounds.X != left+28 || label.Bounds.X != search.Bounds.X {
			t.Fatalf("宽度 %v，标签、分组、搜索框和字段的起点为 %v、%v、%v、%v", width, tab.Bounds.X, group.Bounds.X, search.Bounds.X, label.Bounds.X)
		}
		family, _ := tester.AccessByRole(ui.RoleTextField, "Font Family")
		position, _ := tester.AccessByRole(ui.RolePopUpButton, "Position")
		number, _ := tester.AccessByRole(ui.RoleTextField, "Width")

		if family.Bounds.W == 0 || position.Bounds.W != family.Bounds.W+16 || number.Bounds.X != family.Bounds.X || number.Bounds.W >= family.Bounds.W {
			t.Fatalf("宽度 %v 的输入区域不一致：字体 %v，选项 %v，数字 %v", width, family.Bounds, position.Bounds, number.Bounds)
		}
	}
	tester.SetLocale("zh")
	defer tester.SetLocale("")
	tester.Frame()

	if !tester.HasExactText("常规") || !tester.HasExactText("字体") || !tester.HasExactText("Dark") {
		t.Fatal(tester.Texts())
	}
}

// TestSettingValueLanguage 中文界面保留固定选项、字体占位和恢复提示中的默认值。
func TestSettingValueLanguage(t *testing.T) {
	app, _ := newTestApp(t)
	installChinesePack(t)
	tester := ui.NewTester(app.View, 1000, 900)
	defer tester.Close()
	tester.SetLocale("zh")
	defer tester.SetLocale("")
	tester.Key(ui.Cmd, ui.KeyComma)
	const font = "字体"
	family, ok := tester.AccessByRole(ui.RoleTextField, font)

	if !ok || family.Placeholder != "System Monospace" {
		t.Fatalf("字体输入框的占位错误：%+v", family)
	}

	for _, label := range []string{"常规", "行号", "On", "Left", "退出时保留会话", "On Exit"} {
		if !tester.HasExactText(label) {
			t.Fatalf("缺少 %q：%v", label, tester.Texts())
		}
	}
	clickSetting(t, tester, "On")
	clickSetting(t, tester, "Relative")
	clickSetting(t, tester, font)
	tester.Type("Menlo")
	clickSetting(t, tester, "滚动到文件末尾时停止")

	for _, label := range []string{"将“行号”恢复为 On", "将“字体”恢复为 System Monospace", "将“滚动到文件末尾时停止”恢复为 Off"} {
		clickSetting(t, tester, label)
	}
	if current := app.settings.Current(); current.Editor != app.settings.Defaults().Editor {
		t.Fatalf("恢复默认值后配置错误：%+v", current.Editor)
	}
}

// TestExtensionSettingsRoot 设置声明和私有译文只从包根目录读取。
func TestExtensionSettingsRoot(t *testing.T) {
	app, _ := newTestApp(t)
	app.initExtensions(t.TempDir())
	host := app.extensions
	t.Cleanup(host.stop)
	pkg := extension.Package{
		Directory: t.TempDir(),
		Manifest:  extension.Manifest{PackageName: "textend-extension-example", ID: "example", Entry: "src/index.ts"},
	}

	if err := os.MkdirAll(filepath.Join(pkg.Directory, "src", "i18n"), 0o700); err != nil {
		t.Fatal(err)
	}
	const schema = `{"type":"object","properties":{"size":{"type":"integer","title":"t:size","default":5}}}`
	writeExtensionFile(t, pkg.Directory, pkg.Entry, "export {}")
	writeExtensionFile(t, pkg.Directory, "src/schema.json", schema)
	writeExtensionFile(t, pkg.Directory, "src/i18n/en.json", `{"size":"Size"}`)

	if err := host.refreshSettings(pkg, false); err != nil || host.settings[pkg.PackageName] != nil {
		t.Fatalf("根目录缺少 schema.json 时不应加载设置：%v", err)
	}
	writeExtensionFile(t, pkg.Directory, "schema.json", schema)

	if err := host.refreshSettings(pkg, false); err != nil {
		t.Fatal(err)
	}
	if config := host.settings[pkg.PackageName]; config == nil || config.text("t:size") != "size" {
		t.Fatal("根目录缺少私有译文时应显示键名")
	}
}

// TestExtensionSettingsFile 验证版本切换、更新补项、直接修复配置及分组恢复共用同一份正文。
func TestExtensionSettingsFile(t *testing.T) {
	app, _ := newTestApp(t)
	app.initExtensions(filepath.Dir(filepath.Dir(app.settings.Path)))
	host := app.extensions
	t.Cleanup(host.stop)
	const name = "textend-extension-maps"
	pkg := extension.Package{Directory: t.TempDir(), Manifest: extension.Manifest{PackageName: name, ID: "maps", Name: "Maps", Entry: "index.ts"}}
	path := host.settingsPath(pkg.ID)
	declaration := `{"type":"object","properties":{
		"map":{"type":"object","properties":{"zoom":{"type":"integer","title":"Zoom","default":5}}},
		"labels":{"type":"boolean","title":"Labels","default":true}
	}}`

	if err := os.WriteFile(filepath.Join(pkg.Directory, "schema.json"), []byte(declaration), 0600); err != nil {
		t.Fatal(err)
	}
	if err := host.refreshSettings(pkg, false); err != nil {
		t.Fatal(err)
	}
	write := func(source string) {
		t.Helper()

		if err := os.WriteFile(path, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	old := `{"other":1,"map":{"zoom":10,"extra":"keep"}}`
	write(old)

	if err := host.refreshSettings(pkg, false); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != old {
		t.Fatalf("切换来源不应修改磁盘配置：%s，%v", data, err)
	}
	if err := host.refreshSettings(pkg, true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)

	if err != nil || !strings.Contains(string(data), `"labels"`) || !strings.Contains(string(data), `"zoom":10`) {
		t.Fatalf("更新扩展时未保留原值或补齐缺项：%s，%v", data, err)
	}
	write(`{"map":,}`)

	if err := host.refreshSettings(pkg, true); err == nil || host.settings[name] == nil {
		t.Fatal("无效的用户配置应报告错误并保留声明")
	}
	if err := app.openDocument(nil, path, "Maps"); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	doc.Editor.Buffer.Set(string(data))

	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	config := host.settings[name]
	zoom := []string{"map", "zoom"}

	if config.value(zoom) != 10 {
		t.Fatal("保存修复后的 JSON 没有更新设置")
	}
	draft := strings.Replace(string(data), "keep", "modified", 1)
	doc.Editor.Buffer.Set(draft)
	host.statuses.Set([]extension.Status{{Installation: extension.Installation{Source: extension.Release, Release: pkg}}})
	tester := ui.NewTester(app.View, 900, 580)
	t.Cleanup(tester.Close)
	tester.Key(ui.Cmd, ui.KeyComma)
	clickSetting(t, tester, "Extensions")
	clickSetting(t, tester, "Restore Defaults")
	saved, err := os.ReadFile(path)

	if err != nil || config.value(zoom) != 5 || string(saved) != strings.Replace(draft, `"zoom":10`, `"zoom":5`, 1) {
		t.Fatalf("恢复时未保留未知键或手动输入：%s，%v", saved, err)
	}
	if doc.IsDirty() || !doc.Editor.Buffer.Undo() || text.WithLineEndings(doc.Editor.Buffer) != draft {
		t.Fatal("撤销没有回到操作前的手动草稿")
	}
}

// arraySettingsApp 准备同一个扩展的表格和嵌套数组，用打开文件命令编辑它的配置。
func arraySettingsApp(t *testing.T) (*App, *extensionSettings) {
	t.Helper()
	app, dialogs := newTestApp(t)
	root := t.TempDir()
	const name = "textend-extension-tools"
	dir := filepath.Join(root, "extensions", name)

	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeExtensionFile(t, dir, "package.json", `{"name":"textend-extension-tools","version":"1.0.0","textend":{"id":"tools","name":"Tools"}}`)
	writeExtensionFile(t, dir, "index.ts", "export {}")
	writeExtensionFile(t, dir, "schema.json", `{"type":"object","properties":{
		"tools":{"type":"array","title":"Commands","default":[{"name":"a"},{"name":"b"}],
			"items":{"type":"object","properties":{"name":{"type":"string","title":"Name","default":""}}}},
		"server":{"type":"object","properties":{
			"arguments":{"type":"array","title":"Arguments","items":{"type":"string"},"default":["a","b"]}
		}}
	}}`)
	app.initExtensions(root)
	t.Cleanup(app.extensions.stop)
	config := app.extensions.settings[name]

	if config == nil {
		t.Fatal("未加载扩展设置")
	}
	dialogs.openPath = config.path
	return app, config
}

func linkSettingsFile(t *testing.T, path string) string {
	t.Helper()
	target := filepath.Join(t.TempDir(), "shared.json")

	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("无法创建软链接：%v", err)
		}
		t.Fatal(err)
	}
	return target
}

// TestExtensionSettingsSymlink 配置改成软链接后，无论何时打开都能连续保存，移回原处后也能刷新。
func TestExtensionSettingsSymlink(t *testing.T) {
	for _, test := range []struct {
		name       string
		openBefore bool
	}{
		{"already open", true},
		{"open through link", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, config := arraySettingsApp(t)
			tester := ui.NewTester(app.View, 1000, 740)
			t.Cleanup(tester.Close)

			if test.openBefore {
				tester.Key(ui.Cmd, ui.KeyO)
			}
			target := linkSettingsFile(t, config.path)

			if !test.openBefore {
				tester.Key(ui.Cmd, ui.KeyO)
			}
			save := func(arg string) {
				t.Helper()
				tester.Key(ui.Cmd, ui.KeyA)
				tester.Type(`{"server":{"arguments":["` + arg + `"]}}`)
				tester.Key(ui.Cmd, ui.KeyS)

				if got := config.value([]string{"server", "arguments"}); !reflect.DeepEqual(got, []any{arg}) {
					t.Fatalf("保存 %q 后扩展仍使用 %q", arg, got)
				}
			}
			save("first")
			save("second")

			if got, err := os.Readlink(config.path); err != nil || got != target {
				t.Fatalf("配置软链接指向 %q，%v", got, err)
			}
			tester.Key(ui.Cmd, ui.KeyW)

			if err := os.Remove(config.path); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(target, config.path); err != nil {
				t.Fatal(err)
			}
			tester.Key(ui.Cmd, ui.KeyO)
			save("third")
			tester.Key(ui.Cmd, ui.KeyComma)
			clickSetting(t, tester, "Extensions")

			if !tester.HasExactText("third") || !tester.HasExactText("Restore Defaults") {
				t.Fatal(tester.Texts())
			}
		})
	}
}

// TestArraySettingsDraft 表格和浮层从未保存正文取值。改第二项保存整份草稿，撤销只撤回本次编辑。
func TestArraySettingsDraft(t *testing.T) {
	for _, test := range []struct{ label, draft string }{
		{"Name", `{"tools":[{"name":"draft","new":5},{"name":"b"}]}`},
		{"Arguments", `{"server":{"arguments":["draft","b","a,b","b"]}}`},
	} {
		for _, mode := range []string{"regular", "open through link", "move after open", "reload after move"} {
			t.Run(test.label+"/"+mode, func(t *testing.T) {
				app, config := arraySettingsApp(t)
				tester := ui.NewTester(app.View, 1000, 740)
				t.Cleanup(tester.Close)

				if mode == "open through link" {
					linkSettingsFile(t, config.path)
				}
				tester.Key(ui.Cmd, ui.KeyO)
				doc := app.session.activeDoc()

				if mode == "move after open" || mode == "reload after move" {
					linkSettingsFile(t, config.path)
					tester.Key(ui.Cmd, ui.KeyA)
					tester.Type(`{"tools":[{"name":"a"},{"name":"b"}],"server":{"arguments":["a","b"]}}`)
					tester.Key(ui.Cmd, ui.KeyS)
				}
				tester.Key(ui.Cmd, ui.KeyA)
				tester.Type(test.draft)

				if mode == "reload after move" {
					host := app.extensions
					pkg := host.statuses.Peek()[0].Selected()

					if err := host.refreshSettings(pkg, false); err != nil {
						t.Fatal(err)
					}
					config = host.settings[pkg.PackageName]
				}
				tester.Key(ui.Cmd, ui.KeyComma)
				clickSetting(t, tester, "Extensions")

				if test.label == "Arguments" {
					clickSetting(t, tester, `draft, b, "a,b", b`)
				}
				if config.value([]string{"tools"}).([]any)[0].(map[string]any)["name"] != "a" ||
					!reflect.DeepEqual(config.value([]string{"server", "arguments"}), []any{"a", "b"}) {
					t.Fatal("未保存的草稿提前生效")
				}
				clickSetting(t, tester, test.label+" item 2")
				tester.Key(ui.Cmd, ui.KeyA)
				tester.Type("c")

				if doc.Editor.Buffer.String() != test.draft {
					t.Fatal("回车前不应改写打开的 JSON 草稿")
				}
				tester.Key(0, ui.KeyEnter)
				saved, err := os.ReadFile(config.path)
				want := strings.Replace(test.draft, `"b"`, `"c"`, 1)

				if err != nil || string(saved) != want || doc.Editor.Buffer.String() != want || doc.IsDirty() {
					t.Fatalf("修改第二项后磁盘 %s，正文 %s，期望 %s，错误 %v", saved, doc.Editor.Buffer.String(), want, err)
				}
				if !doc.Editor.Buffer.Undo() || doc.Editor.Buffer.String() != test.draft {
					t.Fatal("未能撤销到手动编辑后的正文")
				}
				if saved, err = os.ReadFile(config.path); err != nil || string(saved) != want {
					t.Fatal("撤销不应自动保存")
				}
			})
		}
	}
}

// TestArraySettingsSplit 分屏里重排行、删除行和修正非法草稿时，控件应跟随同一份配置正文。
func TestArraySettingsSplit(t *testing.T) {
	app, config := arraySettingsApp(t)
	layout := &app.session.layout

	if err := app.openFile(nil); err != nil {
		t.Fatal(err)
	}
	item := layout.current()

	if err := app.openSettings(nil); err != nil || !layout.split(layout.current(), item, splitRight) {
		t.Fatalf("打开设置分屏失败：%v", err)
	}
	tester := ui.NewTester(app.View, 1340, 760)
	t.Cleanup(tester.Close)
	clickSetting(t, tester, "Extensions")
	buffer := item.document().Editor.Buffer
	edit := func(source string) {
		buffer.Set(source)
		tester.Frame()
	}
	edit(`{"tools":[{"name":"b"},{"name":"a"}]}`)

	if cell, ok := tester.AccessByRole(ui.RoleTextField, "Name item 1"); !ok || cell.Value != "b" {
		t.Fatalf("调序后仍显示旧行：%+v", cell)
	}
	edit(`{"tools":[]}`)

	if _, ok := tester.AccessNamed("Name item 1"); ok {
		t.Fatal("删除全部行后仍显示旧表格")
	}
	for _, source := range []string{`{"tools":`, `{"tools":[{"name":3}],"server":false}`, ` `} {
		edit(source)

		if cell, ok := tester.AccessByRole(ui.RoleTextField, "Name item 1"); !ok || !cell.Disabled {
			t.Fatalf("非法草稿仍可编辑表格：%s，%+v", source, cell)
		}
		if args, ok := tester.AccessNamed("a, b"); !ok || !args.Disabled {
			t.Fatalf("非法草稿仍可编辑数组：%s，%+v", source, args)
		}
	}
	edit(`{"tools":[{"name":1}],"server":{"arguments":["safe"]}}`)

	if args, ok := tester.AccessNamed("safe"); !ok || args.Disabled {
		t.Fatal("表格字段无效时，合法的基础类型数组仍应可编辑")
	}
	edit(`{"tools":[{"name":"only","extra":42}]}`)
	clickSetting(t, tester, "Name item 1")
	app.session.files.dispatch = func(func()) {}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("fi")
	tester.Type("nal")
	tester.Key(0, ui.KeyEnter)

	if config.value([]string{"tools"}).([]any)[0].(map[string]any)["name"] != "a" {
		t.Fatal("排队写盘期间提前使用了草稿")
	}
	app.session.files.flush()
	tester.Frame()
	saved, err := os.ReadFile(config.path)

	if err != nil || string(saved) != `{"tools":[{"extra":42,"name":"final"}]}` || string(saved) != buffer.String() {
		t.Fatalf("修正后连续输入丢失了修改：%s，%s，%v", saved, buffer.String(), err)
	}
	if config.value([]string{"tools"}).([]any)[0].(map[string]any)["name"] != "final" {
		t.Fatal("写盘成功后设置未生效")
	}
}

// TestSettingsPendingEdit 手动延后两次保存，第一份正文到达磁盘时不应打断第二次输入。
func TestSettingsPendingEdit(t *testing.T) {
	app, _ := newTestApp(t)

	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	callbacks := make(chan func(), 4)
	app.session.files.dispatch = func(apply func()) { callbacks <- apply }
	tester := ui.NewTester(app.View, 900, 720)
	t.Cleanup(tester.Close)
	tester.Key(ui.Cmd, ui.KeyComma)
	clickSetting(t, tester, "Font Family")
	tester.Type("Men")
	tester.Key(0, ui.KeyEnter)
	clickSetting(t, tester, "Font Family")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("Menlo")
	tester.Key(0, ui.KeyEnter)

	if app.settings.Current().Editor.FontFamily != "" {
		t.Fatal("设置页同步阻塞了写盘队列")
	}
	for _, saved := range []string{"Men", "Menlo"} {
		(<-callbacks)()
		(<-callbacks)()
		tester.Frame()
		input, ok := tester.AccessByRole(ui.RoleTextField, "Font Family")

		if !ok || input.Value != "Menlo" || app.settings.Current().Editor.FontFamily != saved {
			t.Fatalf("较早的写盘结果覆盖了正在输入的值：%q，%q", input.Value, app.settings.Current().Editor.FontFamily)
		}
	}
}

// TestSettingsWithDraft 在两个内置页面之间恢复草稿，聚焦设置分屏后文档命令不得影响相邻正文。
func TestSettingsWithDraft(t *testing.T) {
	app, _ := newTestApp(t)
	layout := &app.session.layout
	draft := layout.current()
	draft.document().Editor.Buffer.Set("unsaved")

	if err := app.openExtensions(nil); err != nil {
		t.Fatal(err)
	}
	layout.reorder(layout.current(), 0)

	if err := app.openSettings(nil); err != nil {
		t.Fatal(err)
	}
	if !layout.split(layout.current(), draft, splitRight) {
		t.Fatal("无法分屏")
	}
	if err := app.saveSession(); err != nil {
		t.Fatal(err)
	}
	next, dialogs := newTestApp(t)
	next.sessionStore = app.sessionStore

	if ok, err := next.restoreSession(); err != nil || !ok {
		t.Fatalf("未恢复混合会话：%v", err)
	}
	if !reflect.DeepEqual(layout.saveGroups(), next.session.layout.saveGroups()) || next.session.activeDoc() != nil {
		t.Fatal("重启时丢失布局或焦点")
	}
	tester := ui.NewTester(next.View, 1200, 720)
	t.Cleanup(tester.Close)
	clickSetting(t, tester, "Search settings")
	tester.Type("font")
	tester.Key(ui.Cmd, ui.KeyS)
	tester.Key(ui.Cmd, ui.KeyF)
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Key(0, ui.KeyEscape)

	if next.session.activeDoc() != nil || dialogs.saveDefaultPath != "" || tester.HasExactText("Width") {
		t.Fatal("文档命令越过了设置页或搜索状态丢失")
	}
	tester.Key(ui.Cmd, ui.KeyW)
	doc := next.session.activeDoc()

	if doc == nil || text.WithLineEndings(doc.Editor.Buffer) != "unsaved" || !doc.IsDirty() || next.session.tabCount() != 2 {
		t.Fatal("关闭设置页后未保留相邻草稿")
	}
}
