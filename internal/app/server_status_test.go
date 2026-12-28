package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/language"
)

// TestServerStatusFocus 异常提示出现时保留编辑焦点，用户展开浮层后才接管键盘。
func TestServerStatusFocus(t *testing.T) {
	app, callbacks, deliver := serviceSession(t, t.TempDir())
	defer app.extensions.stop()
	installService(t, app, callbacks, "eg")
	app.openFiles("", writeTestFile(t, t.TempDir(), "draft.eg"))
	tester := ui.NewTester(app.View, 1000, 720)
	defer tester.Close()
	state := app.session.activeDoc().Editor
	tester.Key(ui.Cmd, ui.KeyA)
	selection := state.Selection()
	deliver()
	tester.Frame()

	if !state.Focused() || state.SelectedText() != "draft.eg" || app.window.overlay.Peek() != overlayNone {
		t.Fatal("启动失败时打断了正文编辑")
	}
	label := serverSummary(app.serverIssues(), false)

	for _, key := range []ui.KeyEvent{{Key: ui.KeyEscape}, {Key: ui.KeyTab}, {Key: ui.KeyTab, Mods: ui.Shift}} {
		clickSetting(t, tester, label)

		if state.Focused() || app.window.overlay.Peek() != overlayServers {
			t.Fatal("异常浮层未取得焦点")
		}
		tester.Type("x")
		tester.Key(key.Mods, key.Key)

		if app.window.overlay.Peek() != overlayNone || !state.Focused() || state.Selection() != selection || state.Buffer.String() != "draft.eg" {
			t.Fatalf("按 %v 后浮层=%v，正文焦点=%t，选区=%v，正文=%q", key, app.window.overlay.Peek(), state.Focused(), state.Selection(), state.Buffer.String())
		}
	}
}

// TestServerStatus 用找不到的真实命令触发两个独立的启动错误，手动交付回调以检查重试中的界面。
func TestServerStatus(t *testing.T) {
	var changes []language.Config
	app, config := serverSettingsFixture(t, &changes)
	config.fields[0].Title = "Go Server"
	page := app.session.layout.current().content.(*textPage)
	page.doc.Editor.ReadOnly = true
	dir := t.TempDir()
	services := &app.session.services
	dispatch := make(chan func(), 2)
	services.Dispatch = func(run func()) { dispatch <- run }
	servers := []*language.Server{
		{Section: "server", Languages: []string{"go"}},
		{Section: "lint", Languages: []string{"go"}},
	}
	mode := language.Mode{ID: "go", Language: page.language()}
	bind := func(selected []*language.Server) {
		page.binding = services.Bind(page.binding, page.doc.Editor, filepath.Join(dir, "file.go"), mode, language.Provider{
			ExtensionID: "gopher", Servers: selected,
			Config: func(section string) language.Config {
				return language.Config{Enabled: true, Command: filepath.Join(dir, section)}
			},
		})
		app.invalidateWindow()
	}
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	deliver := func() {
		services.Wait()

		for len(dispatch) > 0 {
			(<-dispatch)()
		}
		tester.Frame()
	}
	before, _ := tester.Find("Spaces: 2")
	bind(servers)
	deliver()
	clickSetting(t, tester, "2 language servers failed")

	if !tester.HasExactText("Executable not found.") || !tester.HasExactText("lint") || !tester.HasExactText("server") {
		t.Fatal(tester.Texts())
	}
	clickSetting(t, tester, "Restart")

	if !tester.HasExactText("Restarting…") || !tester.HasExactText("Restart") {
		t.Fatalf("重试时应只禁用所选服务器：%v", tester.Texts())
	}
	clickSetting(t, tester, "Restart")

	if !tester.HasExactText("Restarting language servers…") {
		t.Fatal(tester.Texts())
	}
	tester.Key(0, ui.KeyEscape)
	deliver()

	if app.window.overlay.Peek() != overlayNone || !tester.HasExactText("2 language servers failed") {
		t.Fatal("收起浮层中断了重试")
	}
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("restart-language-server")
	tester.Key(0, ui.KeyEnter)
	clickSetting(t, tester, "lint")

	if servers := app.documentServers(); servers[0].Restarting() || !servers[1].Restarting() {
		t.Fatal("命令未单独重启所选服务器")
	}
	deliver()
	clickSetting(t, tester, "2 language servers failed")
	bind(servers[:1])
	tester.Frame()
	after, ok := tester.Find("Spaces: 2")

	if !tester.HasExactText("server failed to start") || tester.HasExactText("lint") || !ok || before != after {
		t.Fatalf("移除单个异常后未更新提示或挤动了其他状态项：%v", tester.Texts())
	}
	clickSetting(t, tester, "Settings…")

	if !tester.Focused("Go Server") || tester.HasExactText("server failed to start") {
		t.Fatalf("没有聚焦服务器对应的设置节：%v", tester.Texts())
	}
	app.session.activate(page.doc)
	// 命令面板预览 lint 后，后台配置刷新只留下 server。
	bind(servers)
	deliver()
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("restart-language-server ")
	tester.Key(ui.Shift, ui.KeyTab)
	bind(servers[:1])
	tester.Frame()

	if query, ok := tester.AccessNamed("Command palette query"); !ok || query.Value != "restart-language-server lint" || tester.HasExactText("restart-language-server") {
		t.Fatalf("参数列表消失后应保留完整输入并收起候选：%v", tester.Texts())
	}
	tester.Key(0, ui.KeyEnter)

	if app.window.overlay.Peek() != overlayPalette || app.documentServers()[0].Restarting() {
		t.Fatal("已选的 lint 消失后，回车不应关闭面板或重启 server")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("restart-language-server")
	tester.Key(0, ui.KeyEnter)

	if !tester.HasExactText("Restarting server…") {
		t.Fatalf("单个服务器应该直接重启：%v", tester.Texts())
	}
	deliver()
	clickSetting(t, tester, "server failed to start")
	bind(nil)
	tester.Frame()

	if app.window.overlay.Peek() != overlayNone || tester.HasExactText("server failed to start") {
		t.Fatal("最后一条连接移除后仍显示异常")
	}
}
