package app

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/language"
)

// serverSettingsFixture 用真实扩展和设置页记录宿主收到的配置，测试不启动外部进程。
func serverSettingsFixture(t *testing.T, changes *[]language.Config) (*App, *extensionSettings) {
	t.Helper()
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	host := app.extensions
	t.Cleanup(host.stop)
	callbacks := extensionCallbacks(host)
	dir := t.TempDir()
	const name = "@textend/extension-language-gopher"
	writeExtensionFile(t, dir, "package.json", `{"name":"`+name+`","textend":{"id":"gopher","name":"Gopher"}}`)
	writeExtensionFile(t, dir, "index.ts", `
		import { defineLanguage, defineLanguageServer } from "@textend/core"
		defineLanguage({ id: "go", name: "Go", src: import.meta.resolve("./languages/go.json") })
		defineLanguageServer({ languages: ["go"] })
	`)

	if err := os.Mkdir(filepath.Join(dir, "languages"), 0700); err != nil {
		t.Fatal(err)
	}
	writeExtensionFile(t, dir, "languages/go.json", `{"lineComments":["//"]}`)
	writeExtensionFile(t, dir, "schema.json", `{"type":"object","properties":{
		"enabled":{"type":"boolean","title":"Enable Language Server","default":true},
		"command":{"type":"string","title":"Command","default":""},
		"arguments":{"type":"array","title":"Arguments","items":{"type":"string"},"default":["--stdio"]},
		"trace":{"type":"string","title":"Trace","default":"off"},
		"diagnostics":{"type":"object","properties":{
			"delay":{"type":"integer","title":"Delay","default":500,"minimum":0}
		}},
		"settings":{"type":"object","properties":{
			"gopls":{"type":"object","properties":{
				"semanticTokens":{"type":"boolean","title":"Semantic Tokens","default":false}
			}}
		}},
		"verbose":{"type":"boolean","title":"Verbose","default":false}
	}}`)
	dialogs.openPath = dir
	app.installExtension(extension.Development)
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)
	config := host.settings[name]

	if len(dialogs.errors) != 0 || config == nil {
		t.Fatal(dialogs.errors)
	}
	host.refreshModes = func() { *changes = append(*changes, host.settings[name].serverConfig()) }
	return app, config
}

// TestJSONServerSettings 从设置表格添加关联，核对初始化参数和服务器设置各自的层级。
func TestJSONServerSettings(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	defer app.extensions.stop()
	callbacks := extensionCallbacks(app.extensions)
	dialogs.openPath = "../../extensions/json"
	app.installExtension(extension.Development)
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)
	const name = "@textend/extension-json"
	config := app.extensions.settings[name]

	if len(dialogs.errors) > 0 || config == nil {
		t.Fatal(dialogs.errors)
	}
	status, _ := app.extensions.loader.Status(name)

	if server := status.Server(); server == nil || !slices.Contains(server.Languages, "json") || !slices.Contains(server.Languages, "jsonc") {
		t.Fatalf("语言服务器应同时支持 JSON 和 JSONC：%+v", server)
	}
	options := config.serverConfig()

	if options.Enabled || options.Command != "vscode-json-language-server" || !slices.Equal(options.Arguments, []string{"--stdio"}) ||
		!reflect.DeepEqual(options.InitializationOptions, map[string]any{"provideFormatter": true}) {
		t.Fatalf("JSON 语言服务器预设错误：%+v", options)
	}
	tester := ui.NewTester(app.View, 1000, 800)
	defer tester.Close()
	tester.Key(ui.Cmd, ui.KeyComma)
	clickSetting(t, tester, "Extensions")
	clickSetting(t, tester, "Add item")
	clickSetting(t, tester, "File Match item 1")
	clickSetting(t, tester, "Add item")
	tester.Type("*.config.json")
	tester.Key(0, ui.KeyEnter)
	tester.Key(0, ui.KeyEscape)
	clickSetting(t, tester, "URL item 1")
	tester.Type("file:///schema.json")
	tester.Key(0, ui.KeyEnter)
	want := map[string]any{"json": map[string]any{
		"validate": map[string]any{"enable": true},
		"schemas":  []any{map[string]any{"fileMatch": []any{"*.config.json"}, "url": "file:///schema.json"}},
	}}

	if got := config.serverConfig().Settings; !reflect.DeepEqual(got, want) {
		t.Fatalf("Schema 关联未写入服务器设置：%#v", got)
	}
}

// TestServerSettingsSchemaChange 扩展撤销宿主选项后保留用户文件，服务器自己的设置仍完整传递。
func TestServerSettingsSchemaChange(t *testing.T) {
	var changes []language.Config
	app, config := serverSettingsFixture(t, &changes)
	host := app.extensions
	pkg := host.statuses.Peek()[0].Selected()
	const original = `{"enabled":true,"command":"gopls","arguments":["--stdio"],"trace":"verbose",
		"diagnostics":{"delay":125},"settings":{"gopls":{"semanticTokens":true,"extra":true}}}`

	if err := os.WriteFile(config.path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	writeExtensionFile(t, pkg.Directory, "schema.json", `{"type":"object","properties":{
		"enabled":{"type":"boolean","title":"Enable Language Server","default":false},
		"command":{"type":"string","title":"Command","default":""},
		"diagnostics":{"type":"object","properties":{
			"delay":{"type":"integer","title":"Delay","default":500}
		}}
	}}`)

	if err := host.refreshSettings(pkg, false); err != nil {
		t.Fatal(err)
	}
	config = host.settings[pkg.PackageName]
	got := config.serverConfig()
	want := language.Config{Enabled: true, Command: "gopls", Settings: map[string]any{"gopls": map[string]any{"semanticTokens": true, "extra": true}}}
	want.DiagnosticDelay = 125 * time.Millisecond

	if !reflect.DeepEqual(got, want) {
		t.Errorf("声明变更后服务器配置为 %+v，期望 %+v", got, want)
	}
	if data, err := os.ReadFile(config.path); err != nil || string(data) != original {
		t.Fatalf("重新读取声明改写了用户配置：%s，%v", data, err)
	}
	if err := app.openDocument(nil, config.path, "Gopher"); err != nil {
		t.Fatal(err)
	}
	save := func(contents string) {
		t.Helper()
		app.session.activeDoc().Editor.Buffer.Set(contents)

		if err := app.saveActive(nil); err != nil {
			t.Fatal(err)
		}
	}
	edited := strings.Replace(original, "--stdio", "--unused", 1)
	save(edited)

	if len(changes) != 0 {
		t.Errorf("修改已撤销的参数触发了刷新：%+v", changes)
	}
	save(strings.Replace(edited, "125", "250", 1))

	if len(changes) != 1 || changes[0].DiagnosticDelay != 250*time.Millisecond {
		t.Fatalf("修改仍声明的设置后应只刷新一次：%+v", changes)
	}
}

// TestServerSettings 命令只保存最终值，参数在浮层关闭时一起应用。
func TestServerSettings(t *testing.T) {
	var changes []language.Config
	app, config := serverSettingsFixture(t, &changes)
	tester := ui.NewTester(app.View, 1000, 720)
	defer tester.Close()
	tester.Key(ui.Cmd, ui.KeyComma)
	clickSetting(t, tester, "Extensions")
	clickSetting(t, tester, "Command")
	original, err := os.ReadFile(config.path)

	if err != nil {
		t.Fatal(err)
	}
	tester.Type("go")
	saved, err := os.ReadFile(config.path)

	if err != nil || string(saved) != string(original) || len(changes) != 0 || config.serverConfig().Command != "" {
		t.Fatalf("命令草稿不应写盘或启动服务器：%v，%s，%+v", err, saved, changes)
	}
	tester.Type("pls")
	tester.Key(0, ui.KeyEnter)

	if len(changes) != 1 || changes[0].Command != "gopls" || changes[0].Trace != "off" || changes[0].DiagnosticDelay != 500*time.Millisecond {
		t.Fatalf("提交命令未使用最终值或缺少默认值：%+v", changes)
	}
	clickSetting(t, tester, "Command")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("gopls2")
	clickSetting(t, tester, "--stdio")

	if len(changes) != 2 || changes[1].Command != "gopls2" {
		t.Fatalf("命令失焦后未应用：%+v", changes)
	}
	clickSetting(t, tester, "Add item")
	tester.Type("a b")
	tester.Key(0, ui.KeyEnter)

	if len(changes) != 2 || !slices.Equal(config.serverConfig().Arguments, []string{"--stdio"}) {
		t.Fatalf("参数浮层关闭前改变了服务器：%+v", changes)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()

	if len(changes) != 3 || !slices.Equal(changes[2].Arguments, []string{"--stdio", "a b"}) {
		t.Fatalf("参数浮层关闭后未按原顺序应用参数：%+v", changes)
	}
	clickSetting(t, tester, "Verbose")

	if len(changes) != 3 {
		t.Fatalf("无关配置导致重新匹配服务器：%+v", changes)
	}
	clickSetting(t, tester, "Delay")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("0")
	tester.Key(0, ui.KeyEnter)

	if len(changes) != 4 || changes[3].DiagnosticDelay != 0 {
		t.Fatalf("修改显示延迟未即时生效：%+v", changes)
	}
	clickSetting(t, tester, "Semantic Tokens")
	updated := map[string]any{"gopls": map[string]any{"semanticTokens": true}}

	if len(changes) != 5 || !reflect.DeepEqual(changes[4].Settings, updated) || reflect.DeepEqual(changes[3].Settings, updated) {
		t.Fatalf("修改嵌套设置后未产生独立的服务器配置：%+v", changes)
	}
	clickSetting(t, tester, "Restore Defaults")

	if len(changes) != 6 || changes[5].Command != "" || !slices.Equal(changes[5].Arguments, []string{"--stdio"}) ||
		changes[5].DiagnosticDelay != changes[0].DiagnosticDelay || !reflect.DeepEqual(changes[5].Settings, changes[0].Settings) {
		t.Fatalf("恢复默认值应一次性生效：%+v", changes)
	}
}

// TestServerSettingsQueue 手动保存 JSON 和修改命令都在保存成功后生效。
func TestServerSettingsQueue(t *testing.T) {
	var changes []language.Config
	app, config := serverSettingsFixture(t, &changes)

	if err := app.openDocument(nil, config.path, "Gopher"); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	doc.Editor.Buffer.Set(`{
		"command":"first",
		"diagnostics":{"delay":125},
		"settings":{"gopls":{"semanticTokens":true}}
	}`)

	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"gopls": map[string]any{"semanticTokens": true}}

	if len(changes) != 1 || changes[0].Command != "first" || changes[0].DiagnosticDelay != 125*time.Millisecond || !reflect.DeepEqual(changes[0].Settings, want) {
		t.Fatalf("保存 JSON 后未按层级区分宿主选项与服务器设置：%+v", changes)
	}
	tester := ui.NewTester(app.View, 1000, 720)
	defer tester.Close()
	tester.Key(ui.Cmd, ui.KeyComma)
	clickSetting(t, tester, "Extensions")
	clickSetting(t, tester, "Command")
	app.session.files.dispatch = func(func()) {}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("go")
	tester.Type("pls")

	if app.session.files.hasWork() || !strings.Contains(doc.Editor.Buffer.String(), `"command":"first"`) {
		t.Fatal("回车前不应提交保存或改写已打开的配置文件")
	}
	tester.Key(0, ui.KeyEnter)

	if len(changes) != 1 || config.serverConfig().Command != "first" {
		t.Fatalf("写盘完成前使用了输入中的命令：%+v", changes)
	}
	app.session.files.flush()
	tester.Frame()

	if len(changes) != 2 || changes[1].Command != "gopls" || doc.IsDirty() {
		t.Fatalf("异步保存未一次性应用最终命令：%+v", changes)
	}
	doc.Editor.ReadOnly = true
	clickSetting(t, tester, "Command")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("invalid")
	tester.Key(0, ui.KeyEnter)
	app.session.files.flush()

	if len(app.dialogs.(*fakeDialogs).errors) == 0 || len(changes) != 2 || config.serverConfig().Command != "gopls" {
		t.Fatal("写入失败后不应应用新的命令")
	}
}
