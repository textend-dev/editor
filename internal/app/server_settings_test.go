package app

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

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
		defineLanguageServer({ languages: ["go"], section: "server" })
	`)

	if err := os.Mkdir(filepath.Join(dir, "languages"), 0700); err != nil {
		t.Fatal(err)
	}
	writeExtensionFile(t, dir, "languages/go.json", `{"lineComments":["//"]}`)
	writeExtensionFile(t, dir, "schema.json", `{"type":"object","properties":{
		"server":{"type":"object","properties":{
			"enabled":{"type":"boolean","title":"Enable Language Server","default":true},
			"command":{"type":"string","title":"Command","default":""},
			"arguments":{"type":"array","title":"Arguments","items":{"type":"string"},"default":["--stdio"]},
			"trace":{"type":"string","title":"Trace","default":"off"},
			"diagnostics":{"type":"object","properties":{
				"enabled":{"type":"boolean","title":"Show Diagnostics","default":true},
				"delay":{"type":"integer","title":"Delay","default":500,"minimum":0}
			}},
			"settings":{"type":"object","properties":{
				"gopls":{"type":"object","properties":{
					"semanticTokens":{"type":"boolean","title":"Semantic Tokens","default":false}
				}}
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
	host.refreshModes = func() { *changes = append(*changes, host.settings[name].serverConfig("server")) }
	return app, config
}

// TestServerSettingsSchemaChange 扩展撤销宿主选项后保留用户文件，服务器自己的设置仍完整传递。
func TestServerSettingsSchemaChange(t *testing.T) {
	var changes []language.Config
	app, config := serverSettingsFixture(t, &changes)
	host := app.extensions
	pkg := host.statuses.Peek()[0].Selected()
	const original = `{"server":{"enabled":true,"command":"gopls","arguments":["--stdio"],"trace":"verbose",
		"diagnostics":{"enabled":false,"delay":125},"settings":{"gopls":{"semanticTokens":true,"extra":true}}}}`

	if err := os.WriteFile(config.path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	writeExtensionFile(t, pkg.Directory, "schema.json", `{"type":"object","properties":{
		"server":{"type":"object","properties":{
			"enabled":{"type":"boolean","title":"Enable Language Server","default":false},
			"command":{"type":"string","title":"Command","default":""},
			"diagnostics":{"type":"object","properties":{
				"delay":{"type":"integer","title":"Delay","default":500}
			}}
		}}
	}}`)

	if err := host.refreshSettings(pkg, false); err != nil {
		t.Fatal(err)
	}
	config = host.settings[pkg.PackageName]
	got := config.serverConfig("server")
	want := language.Config{Enabled: true, Command: "gopls", Settings: map[string]any{"gopls": map[string]any{"semanticTokens": true, "extra": true}}}
	want.Diagnostics.Delay = 125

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

	if len(changes) != 1 || changes[0].Diagnostics.Delay != 250 {
		t.Fatalf("修改仍声明的设置后应只刷新一次：%+v", changes)
	}
}

// TestServerSettings 命令与参数逐次写盘，在操作结束时才应用。其他设置按所属配置段即时生效。
func TestServerSettings(t *testing.T) {
	var changes []language.Config
	app, config := serverSettingsFixture(t, &changes)
	tester := ui.NewTester(app.View, 1000, 720)
	defer tester.Close()
	tester.Key(ui.Cmd, ui.KeyComma)
	clickSetting(t, tester, "Extensions")
	clickSetting(t, tester, "Command")
	tester.Type("go")
	saved, err := os.ReadFile(config.path)

	if err != nil || !strings.Contains(string(saved), `"go"`) || len(changes) != 0 || config.serverConfig("server").Command != "" {
		t.Fatalf("命令输入应已保存但暂未生效：%v，%s，%+v", err, saved, changes)
	}
	tester.Type("pls")
	tester.Key(0, ui.KeyEnter)

	if len(changes) != 1 || changes[0].Command != "gopls" || changes[0].Trace != "off" ||
		changes[0].Diagnostics.Delay != 500 || changes[0].Diagnostics.Enabled == nil || !*changes[0].Diagnostics.Enabled {
		t.Fatalf("提交命令未使用最终值或缺少默认值：%+v", changes)
	}
	tester.Type("2")
	clickSetting(t, tester, "--stdio")

	if len(changes) != 2 || changes[1].Command != "gopls2" {
		t.Fatalf("命令失焦后未应用：%+v", changes)
	}
	clickSetting(t, tester, "Add item")
	tester.Type("a b")

	if len(changes) != 2 || !slices.Equal(config.serverConfig("server").Arguments, []string{"--stdio"}) {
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
	clickSetting(t, tester, "Show Diagnostics")

	if len(changes) != 4 || changes[3].Diagnostics.Enabled == nil || *changes[3].Diagnostics.Enabled {
		t.Fatalf("未即时关闭诊断：%+v", changes)
	}
	clickSetting(t, tester, "Semantic Tokens")
	updated := map[string]any{"gopls": map[string]any{"semanticTokens": true}}

	if len(changes) != 5 || !reflect.DeepEqual(changes[4].Settings, updated) || reflect.DeepEqual(changes[3].Settings, updated) {
		t.Fatalf("修改嵌套设置后未产生独立的服务器配置：%+v", changes)
	}
	clickSetting(t, tester, "Restore Defaults")

	if len(changes) != 6 || changes[5].Command != "" || !slices.Equal(changes[5].Arguments, []string{"--stdio"}) ||
		!reflect.DeepEqual(changes[5].Settings, changes[0].Settings) {
		t.Fatalf("恢复默认值应一次性生效：%+v", changes)
	}
}

// TestServerSettingsQueue 手动保存 JSON 立即生效，控件的多次后台保存只提交最后一份命令。
func TestServerSettingsQueue(t *testing.T) {
	var changes []language.Config
	app, config := serverSettingsFixture(t, &changes)

	if err := app.openDocument(nil, config.path, "Gopher"); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	doc.Editor.Buffer.Set(`{"server":{
		"command":"first",
		"diagnostics":{"delay":125},
		"settings":{"gopls":{"semanticTokens":true}}
	}}`)

	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"gopls": map[string]any{"semanticTokens": true}}

	if len(changes) != 1 || changes[0].Command != "first" || changes[0].Diagnostics.Delay != 125 || !reflect.DeepEqual(changes[0].Settings, want) {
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
	tester.Key(0, ui.KeyEnter)

	if len(changes) != 1 || config.serverConfig("server").Command != "first" {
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

	if len(app.dialogs.(*fakeDialogs).errors) == 0 || len(changes) != 2 || config.serverConfig("server").Command != "gopls" {
		t.Fatal("写入失败后不应应用新的命令")
	}
}
