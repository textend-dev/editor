package app

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/language"
)

// serverSettingsFixture 用真实扩展和设置页记录宿主收到的配置，测试不启动外部进程。
func serverSettingsFixture(t *testing.T) (*App, *extensionSettings) {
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
	return app, config
}

// TestServerSettingsSchemaChange 扩展撤销宿主选项后保留用户文件，服务器自己的设置仍完整传递。
func TestServerSettingsSchemaChange(t *testing.T) {
	app, config := serverSettingsFixture(t)
	host := app.extensions
	pkg := host.statuses.Peek()[0].Selected()
	const original = `{"server":{"command":"gopls","arguments":["--stdio"],"trace":"verbose",
		"diagnostics":{"enabled":false,"delay":125},"settings":{"gopls":{"semanticTokens":true,"extra":true}}}}`

	if err := os.WriteFile(config.path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	writeExtensionFile(t, pkg.Directory, "schema.json", `{"type":"object","properties":{
		"server":{"type":"object","properties":{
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
	want := language.Config{Command: "gopls", Settings: map[string]any{"gopls": map[string]any{"semanticTokens": true, "extra": true}}}
	want.Diagnostics.Delay = 125

	if !reflect.DeepEqual(got, want) {
		t.Errorf("声明变更后服务器配置为 %+v，期望 %+v", got, want)
	}
	if data, err := os.ReadFile(config.path); err != nil || string(data) != original {
		t.Fatalf("重新读取声明改写了用户配置：%s，%v", data, err)
	}
}
