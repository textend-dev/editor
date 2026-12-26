package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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

	if draft.Editor.Font.Family != "Menlo" || !tester.HasExactText("Restore Defaults") || !tester.Focused("Font Family") {
		t.Fatalf("输入字体时控件失焦或配置未生效：%q，%v", draft.Editor.Font.Family, tester.Texts())
	}
	clickSetting(t, tester, "Stop Scrolling at File End")

	if !draft.Editor.NoScrollPastEnd {
		t.Fatal("复选框未生效")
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

	for _, label := range []string{"常规", "行号", "On", "Left", "Hot Exit", "On Exit"} {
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

// TestExtensionSettingsIgnoreParent 入口旁缺少声明或私有译文时不向包根目录查找。
func TestExtensionSettingsIgnoreParent(t *testing.T) {
	app, _ := newTestApp(t)
	app.initExtensions(t.TempDir())
	host := app.extensions
	t.Cleanup(host.stop)
	pkg := extension.Package{
		Directory: t.TempDir(),
		Manifest:  extension.Manifest{PackageName: "textend-extension-example", ID: "example", Entry: "src/index.ts"},
	}

	for _, dir := range []string{"src", "i18n"} {
		if err := os.Mkdir(filepath.Join(pkg.Directory, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const schema = `{"type":"object","properties":{"size":{"type":"integer","title":"t:size","default":5}}}`
	writeExtensionFile(t, pkg.Directory, pkg.Entry, "export {}")
	writeExtensionFile(t, pkg.Directory, "schema.json", schema)
	writeExtensionFile(t, pkg.Directory, "i18n/en.json", `{"size":"Size"}`)

	if err := host.refreshSettings(pkg, false); err != nil || host.settings[pkg.PackageName] != nil {
		t.Fatalf("不应加载包根目录的声明：%v", err)
	}
	writeExtensionFile(t, pkg.Directory, "src/schema.json", schema)

	if err := host.refreshSettings(pkg, false); err != nil {
		t.Fatal(err)
	}
	if config := host.settings[pkg.PackageName]; config == nil || config.text("t:size") != "size" {
		t.Fatal("入口目录缺少译文时应显示键名")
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
	tester.Type("lo")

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
