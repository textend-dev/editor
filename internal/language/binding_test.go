package language

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// TestMultipleServers 用原生编辑器输入验证通知顺序、诊断合并、补全、悬停和格式化撤销。
func TestMultipleServers(t *testing.T) {
	fixture := newServerFixture(t)
	path := filepath.Join(t.TempDir(), "demo.txt")
	state := &editor.State{Buffer: editor.NewBuffer("x"), TabSize: 2}
	remaining := fixture.provider("second")
	doc := fixture.bind(path, state, fixture.provider("first"), remaining)
	tester := ui.NewTester(func() { editor.View(state).Label("Editor") }, 640, 480)
	defer tester.Close()
	fixture.await(func() bool { return len(state.Diagnostics()) == 2 })
	first, second := doc.connections[0], doc.connections[1]

	if first.ExtensionID() != "first" || second.ExtensionID() != "second" {
		t.Fatal("服务器连接的扩展归属错误", first.ExtensionID(), second.ExtensionID())
	}
	if items := state.Diagnostics(); items[0].Source != "first" || items[1].Source != "second" {
		t.Fatal(items)
	}
	first.publish(publication{URI: doc.uri})

	if items := state.Diagnostics(); len(items) != 1 || items[0].Message != "second" {
		t.Fatal(items)
	}
	state.OnHover(editor.HoverRequest{Version: state.Buffer.Version()})
	fixture.await(func() bool { return doc.pending["hover"] == nil })

	if err := tester.Focus("Editor"); err != nil {
		t.Fatal(err)
	}
	state.Select(0, 1)
	tester.Type("s")
	fixture.await(func() bool {
		tester.Frame()
		return tester.HasExactText("first") && tester.HasExactText("second")
	})
	tester.Key(0, ui.KeyEscape)
	doc.Format(second)
	fixture.await(func() bool { return doc.pending["formatting"] == nil })

	if state.Buffer.String() != "seconds" || !state.Buffer.Undo() || state.Buffer.String() != "s" {
		t.Fatal("格式化没有使用选中的第二台服务器或无法完整撤销", state.Buffer.String())
	}
	doc.Format(first)
	state.Buffer.Set("new draft")
	second.publish(publication{URI: doc.uri, Version: new(uint64), Items: []diagnostic{{Message: "old"}}})

	if len(state.Diagnostics()) != 0 {
		t.Fatal("旧诊断覆盖了新内容")
	}
	second.publish(publication{URI: doc.uri, Items: []diagnostic{{Message: "current"}}})
	survivor := second.process
	fixture.services.Bind(doc, state, path, Mode{ID: "demo"}, remaining)
	doc.Format(first)

	if doc.pending["formatting"] != nil {
		t.Fatal("所选服务器已移除，不应转交其他服务器格式化")
	}
	doc.Format(second)
	fixture.await(func() bool { return doc.pending["formatting"] == nil })

	if second.process != survivor || state.Buffer.String() != "secondnew draft" {
		t.Fatal("移除第一台服务器后，格式化来源或最新正文错误", state.Buffer.String())
	}
	doc.Close()
	fixture.services.Wait()
	methods := map[int][]string{}
	var hover, format, opens int

	for _, entry := range fixture.log() {
		methods[entry.PID] = append(methods[entry.PID], entry.Method)

		switch entry.Method {
		case "textDocument/didOpen":
			opens++
		case "textDocument/hover":
			hover++
		case "textDocument/formatting":
			format++
		}
	}

	if len(methods) != 2 || hover != 2 || opens != 2 || format < 2 {
		t.Fatal("两台服务器的打开、悬停或格式化请求次数异常", methods)
	}
	for _, events := range methods {
		edit := slices.Index(events, "textDocument/didChange")
		complete := slices.Index(events, "textDocument/completion")

		if edit < 0 || complete <= edit {
			t.Fatal("补全没有使用最新编辑", events)
		}
	}
}

// TestFormatters 只有就绪的整篇格式化服务可选，所选服务无修改时直接结束。
func TestFormatters(t *testing.T) {
	fixture := newServerFixture(t)
	state := &editor.State{Buffer: editor.NewBuffer("draft")}
	doc := fixture.bind(filepath.Join(t.TempDir(), "demo"), state, fixture.provider("first"), fixture.provider("lint"), fixture.provider("unchanged"))
	first, lint, last := doc.connections[0], doc.connections[1], doc.connections[2]

	if len(doc.Formatters()) != 0 {
		t.Fatal("尚未初始化的服务器不应参与格式化")
	}
	fixture.await(func() bool { return !first.Restarting() && !lint.Restarting() && !last.Restarting() })

	if !slices.Equal(doc.Formatters(), []*Connection{first, last}) {
		t.Fatal("格式化候选应排除只提供诊断的服务器")
	}
	state.ReadOnly = true
	doc.Format(first)

	if len(doc.Formatters()) != 0 || doc.pending["formatting"] != nil {
		t.Fatal("只读文档不应提供或执行格式化")
	}
	state.ReadOnly = false
	doc.Format(last)
	fixture.await(func() bool { return doc.pending["formatting"] == nil })
	doc.Close()
	fixture.services.Wait()
	var requests int

	for _, event := range fixture.log() {
		if event.Method == "textDocument/formatting" {
			requests++
		}
	}

	if requests != 1 || state.Buffer.String() != "draft" {
		t.Fatalf("空结果后不应请求其他服务器，发送了 %d 次请求，正文为 %q", requests, state.Buffer.String())
	}
}

// TestRebindMode 同一连接下切换模式和另存文件按原顺序关闭再打开。
func TestRebindMode(t *testing.T) {
	fixture := newServerFixture(t)
	dir := t.TempDir()
	state := &editor.State{Buffer: editor.NewBuffer("draft")}
	provider := fixture.provider("ready")
	provider.Server.Languages = []string{"demo", "other"}
	path := filepath.Join(dir, "old.demo")
	doc := fixture.bind(path, state, provider)
	connection := doc.connections[0]
	fixture.await(func() bool { return !connection.Restarting() })
	process := connection.process
	next := fixture.services.Bind(doc, state, filepath.Join(dir, "new.demo"), Mode{ID: "other"}, provider)

	if next.connections[0].process != process {
		t.Fatal("同目录切换模式不应重启共用进程")
	}
	next.Close()
	fixture.services.Wait()
	var messages []string

	for _, entry := range fixture.log() {
		switch entry.Method {
		case "textDocument/didOpen", "textDocument/didClose":
			messages = append(messages, entry.Method)

			if len(messages) == 3 && (!bytes.Contains(entry.Params, []byte("new.demo")) || !bytes.Contains(entry.Params, []byte(`"languageId":"other"`))) {
				t.Fatal(entry.Params.String())
			}
		}
	}

	if !slices.Equal(messages, []string{"textDocument/didOpen", "textDocument/didClose", "textDocument/didOpen", "textDocument/didClose"}) {
		t.Fatal(messages)
	}
}

// TestRebindLanguage 同一模式重载规则时复用服务器，后续折叠和解绑都应保留新注释符。
func TestRebindLanguage(t *testing.T) {
	fixture := newServerFixture(t)
	path := filepath.Join(t.TempDir(), "sample.demo")
	state := &editor.State{Buffer: editor.NewBuffer("alpha\nbeta\n")}
	provider := fixture.provider("outline")
	mode := func(marker string) Mode {
		t.Helper()
		lexer, err := editor.NewLexer(editor.LexerRules{LineComments: []string{marker}})

		if err != nil {
			t.Fatal(err)
		}
		return Mode{ID: "demo", Language: &editor.Language{Tokenizer: lexer, LineComment: marker}}
	}
	first := mode("//")
	state.Buffer.SetLanguage(first.Language)
	doc := fixture.bind(path, state, provider)
	fixture.await(func() bool { return doc.folding.ranges[0] == 1 })
	process := doc.connections[0].process

	if same := fixture.services.Bind(doc, state, path, first, provider); same != doc {
		same.Close()
		t.Fatal("启用服务器折叠后重复绑定了同一语言实例")
	}
	next := mode("#")
	rebound := fixture.services.Bind(doc, state, path, next, provider)
	t.Cleanup(rebound.Close)
	state.Buffer.SetLanguage(next.Language)
	state.Refresh()
	fixture.await(func() bool { return rebound.folding.ranges[0] == 1 })

	if rebound.connections[0].process != process {
		t.Fatal("重载规则时重启了可复用的服务器")
	}
	if rebound.Language() != next.Language {
		t.Fatal("重载后仍绑定旧规则")
	}
	tester := focusedEditor(t, state)
	tester.Key(ui.Cmd, ui.KeySlash)

	if got := state.Buffer.String(); got != "# alpha\nbeta\n" {
		t.Fatalf("折叠响应后的行注释错误：%q", got)
	}
	rebound.Close()

	if state.Buffer.Language() != next.Language {
		t.Fatal("解绑恢复了旧规则")
	}
}

// next 暂存主线程回调，便于在收到响应和应用结果之间重启服务器。
func (fixture *serverFixture) next() func() {
	fixture.t.Helper()
	select {
	case run := <-fixture.dispatch:
		return run
	case <-time.After(5 * time.Second):
		fixture.t.Fatal("未收到服务器结果")
		return nil
	}
}

// TestResultSources 第一台返回空悬停和定义，第二台给出结果。格式化只请求第一台。
func TestResultSources(t *testing.T) {
	for index, test := range []struct{ restart, target, text string }{
		{"first", "file:///second", "draft"},
		{"second", "", "firstdraft"},
	} {
		t.Run(test.restart, func(t *testing.T) {
			fixture := newServerFixture(t)
			var target string
			fixture.services.Definition = func(location Location) { target = location.URI }
			state := &editor.State{Buffer: editor.NewBuffer("draft")}
			doc := fixture.bind(filepath.Join(t.TempDir(), "demo"), state, fixture.provider("first"), fixture.provider("second"))
			fixture.await(func() bool { return len(doc.reports) == 2 })
			doc.connections[1].publish(publication{URI: doc.uri})
			tester := ui.NewTester(func() { editor.View(state) }, 640, 480)
			defer tester.Close()
			state.OnHover(editor.HoverRequest{Version: state.Buffer.Version()})
			hover := fixture.next()
			state.OnDefinition(0)
			definition := fixture.next()
			doc.Format(doc.connections[0])
			format := fixture.next()

			doc.connections[index].Restart()
			hover()
			definition()
			tester.Frame()
			if tester.HasExactText("second") != (test.target != "") || target != test.target {
				t.Fatal("悬停或定义跳转使用了错误的来源", tester.Texts(), target)
			}
			format()
			if got := state.Buffer.String(); got != test.text {
				t.Fatalf("格式化得到 %q，期望 %q", got, test.text)
			}
		})
	}
}

func focusedEditor(t *testing.T, state *editor.State) *ui.Tester {
	t.Helper()
	tester := ui.NewTester(func() { editor.View(state).Label("Editor") }, 640, 480)
	t.Cleanup(tester.Close)

	if err := tester.Focus("Editor"); err != nil {
		t.Fatal(err)
	}
	return tester
}

// TestCompletionFocus 控制请求和结果的交付顺序，模拟补全期间切走又切回。
func TestCompletionFocus(t *testing.T) {
	fixture := newServerFixture(t)
	state := &editor.State{Buffer: editor.NewBuffer("")}
	doc := fixture.bind(filepath.Join(t.TempDir(), "demo"), state, fixture.provider("ready"))
	tester := ui.NewTester(func() {
		editor.View(state).Label("Editor").OnFocus(func(isFocused bool) {
			if !isFocused {
				doc.CancelCompletion()
			}
		})
		ui.Box().Focusable().Label("Other")
	}, 640, 480)
	defer tester.Close()
	fixture.await(func() bool { return state.OnCompletion != nil })
	focus := func(label string) {
		t.Helper()

		if err := tester.Focus(label); err != nil {
			t.Fatal(err)
		}
	}
	focus("Editor")
	tester.Type("r")
	start := fixture.next()
	focus("Other")
	start()

	if doc.pending["completion"] != nil {
		t.Fatal("失焦后仍发出了排队的补全请求")
	}
	focus("Editor")
	tester.Type("e")
	start = fixture.next()
	focus("Other")
	focus("Editor")
	start()

	if doc.pending["completion"] != nil {
		t.Fatal("切回后仍发出了失焦前排队的补全请求")
	}
	tester.Type("a")
	fixture.await(func() bool { return doc.pending["completion"] != nil })
	deliver := fixture.next()
	focus("Other")
	focus("Editor")
	deliver()
	tester.Frame()
	tester.Key(0, ui.KeyEnter)

	if got := state.Buffer.String(); got != "rea\n" {
		t.Fatalf("切回后按 Enter 应换行，实际正文为 %q", got)
	}
	tester.Key(ui.Ctrl, ui.KeySpace)
	fixture.await(func() bool {
		tester.Frame()
		return tester.HasExactText("ready")
	})

	if err := tester.Click("ready"); err != nil || state.Buffer.String() != "rea\nready" {
		t.Fatal("无法点击新请求返回的候选", err, state.Buffer.String())
	}
}

// TestCompletionAfterRestart 交付前重启的服务器不能贡献旧候选。
func TestCompletionAfterRestart(t *testing.T) {
	fixture := newServerFixture(t)
	state := &editor.State{Buffer: editor.NewBuffer("s")}
	doc := fixture.bind(filepath.Join(t.TempDir(), "demo"), state, fixture.provider("suffix"), fixture.provider("second"))
	fixture.await(func() bool { return len(doc.providers("completion")) == 2 && len(doc.reports) == 1 })
	tester := focusedEditor(t, state)
	state.Select(1, 1)
	doc.complete(editor.CompletionRequest{Version: state.Buffer.Version(), Offset: 1, Prefix: "s", Explicit: true})
	complete := fixture.next()
	doc.connections[0].Restart()
	complete()
	tester.Frame()

	if tester.HasExactText("suffix") || !tester.HasExactText("second") {
		t.Fatal("旧进程的候选未被排除", tester.Texts())
	}
	tester.Key(0, ui.KeyEnter)

	if got := state.Buffer.String(); got != "second" {
		t.Fatalf("接受补全后得到 %q，期望 second", got)
	}
}

// TestCompletionWithdrawal 在原生菜单显示后重启服务器，只撤回它提供的候选。
func TestCompletionWithdrawal(t *testing.T) {
	for _, test := range []struct {
		name     string
		servers  int
		prefix   string
		isClosed bool
		want     string
	}{
		{"single", 1, "r", false, "re\n"},
		{"merged", 2, "r", false, "result"},
		{"dismissed", 2, "r", true, "re\n"},
		{"no matches", 2, "x", false, "\nx"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newServerFixture(t)
			state := &editor.State{Buffer: editor.NewBuffer("")}
			providers := []Provider{fixture.provider("ready"), fixture.provider("result")}
			doc := fixture.bind(filepath.Join(t.TempDir(), "example.demo"), state, providers[:test.servers]...)
			fixture.await(func() bool { return len(doc.providers("completion")) == test.servers })
			tester := focusedEditor(t, state)
			tester.Type(test.prefix)
			fixture.await(func() bool { return doc.pending["completion"] != nil })
			fixture.await(func() bool { return doc.pending["completion"] == nil })
			tester.Frame()

			if test.prefix == "x" {
				// 移到词首后，断连也不能让原本就没有匹配项的菜单弹出来。
				tester.Key(0, ui.KeyLeft)
			} else {
				tester.Type("e")

				if !tester.HasExactText("ready") || tester.HasExactText("result") != (test.servers == 2) {
					t.Fatal("继续输入后未显示预期候选", tester.Texts())
				}
				if test.isClosed {
					tester.Key(0, ui.KeyEscape)
				}
			}
			doc.connections[0].Restart()
			tester.Frame()

			if tester.HasExactText("ready") || tester.HasExactText("result") != (test.want == "result") {
				t.Fatal("断开后补全候选错误", tester.Texts())
			}
			tester.Key(0, ui.KeyEnter)

			if got := state.Buffer.String(); got != test.want {
				t.Fatalf("按 Enter 后正文为 %q，期望 %q", got, test.want)
			}
		})
	}
}

// TestCompletionRanges 两行同时输入，撤回一台服务器后，另一台的替换范围仍应跟随两个光标的编辑。
func TestCompletionRanges(t *testing.T) {
	for _, test := range []struct {
		name        string
		restart     int
		backspace   bool
		label, want string
	}{
		{"replace", 1, false, "port", `{"port": 0}`},
		{"insert", 0, false, "ort", `{"port"}`},
		{"replace after backspace", 1, true, "port", `{"port": 0}`},
		{"insert after backspace", 0, true, "ort", `{"port"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newServerFixture(t)
			state := &editor.State{Buffer: editor.NewBuffer("{\"p\"}\n{\"p\"}")}
			doc := fixture.bind(filepath.Join(t.TempDir(), "demo"), state, fixture.provider("property"), fixture.provider("insert"))
			fixture.await(func() bool { return len(doc.providers("completion")) == 2 })
			tester := focusedEditor(t, state)
			state.SetSelections(editor.Selection{Anchor: 3, Head: 3}, editor.Selection{Anchor: 9, Head: 9})
			tester.Key(ui.Ctrl, ui.KeySpace)
			fixture.await(func() bool { return doc.pending["completion"] != nil })
			fixture.await(func() bool { return doc.pending["completion"] == nil })
			tester.Frame()
			tester.Type("o")

			if !tester.HasExactText("port") || !tester.HasExactText("ort") || tester.HasExactText("factor") {
				t.Fatal("输入后候选错误", tester.Texts())
			}

			if test.backspace {
				tester.Key(0, ui.KeyBackspace)
			}
			before, selections := state.Buffer.String(), state.Selections()
			doc.connections[test.restart].Restart()
			tester.Frame()

			if doc.completionMenu == nil {
				t.Fatal("重启后菜单已关闭")
			}

			if items := doc.completionMenu.Items(); len(items) != 1 || items[0].Label != test.label {
				t.Fatalf("重启后剩余候选为 %v", items)
			}
			tester.Key(0, ui.KeyTab)

			if got := state.Buffer.String(); got != test.want+"\n"+test.want {
				t.Fatalf("接受 %q 后得到 %q", test.label, got)
			}
			state.Run(editor.Undo)

			if state.Buffer.String() != before || !slices.Equal(state.Selections(), selections) {
				t.Fatal("撤销补全没有恢复原文和光标")
			}
			doc.Close()
			fixture.services.Wait()
			var requests int

			for _, entry := range fixture.log() {
				if entry.Method == "textDocument/completion" {
					requests++
				}
			}

			if requests != 2 {
				t.Fatalf("两台服务器应各收到一次补全请求，实际共 %d 次", requests)
			}
		})
	}
}

// TestStaleResults 延迟交付旧版本的响应，覆盖编辑、服务器重启和解除绑定三个边界。
func TestStaleResults(t *testing.T) {
	fixture := newServerFixture(t)
	state := &editor.State{Buffer: editor.NewBuffer("a🙂b\nbody\nend")}
	tokenizer, err := editor.NewLexer(editor.LexerRules{Words: map[string]editor.TokenKind{"body": editor.TokenKeyword}})

	if err != nil {
		t.Fatal(err)
	}
	language := &editor.Language{Name: "Demo", Tokenizer: tokenizer}
	state.Buffer.SetLanguage(language)
	path := filepath.Join(t.TempDir(), "demo")
	doc := fixture.bind(path, state, fixture.provider("outline"))
	server := doc.connections[0]
	fixture.await(func() bool { return len(doc.Formatters()) == 1 })
	doc.Format(server)
	late := []func(){fixture.next(), fixture.next(), fixture.next()}
	state.Buffer.Edit(editor.Edit{Start: 0, End: 1, Text: "demo"}, editor.Edit{Start: 5, End: 6, Text: "test"})
	doc.Saved(state.Buffer.Snapshot())

	for _, run := range late {
		run()
	}

	if state.Buffer.String() != "demo🙂test\nbody\nend" || len(state.SemanticTokens) > 0 || len(doc.folding.ranges) > 0 {
		t.Fatal("旧格式化、折叠或语义标记覆盖了新版本")
	}
	fixture.await(func() bool { return len(doc.pending) == 0 })

	if len(state.SemanticTokens) != 1 || doc.folding.ranges[0] != 1 {
		t.Fatal("当前版本的结果没有生效")
	}

	doc.Format(server)
	stale := fixture.next()
	server.Restart()
	stale()

	if len(state.SemanticTokens) > 0 || len(doc.folding.ranges) > 0 {
		t.Fatal("断开后残留服务器结果")
	}
	fixture.await(func() bool { return !server.Restarting() && len(doc.pending) == 0 })

	if len(state.SemanticTokens) != 1 || doc.folding.ranges[0] != 1 {
		t.Fatal("重新连接后未恢复高亮和折叠")
	}

	doc.Format(server)
	stale = fixture.next()
	doc.Close()
	stale()

	if state.Buffer.Language() != language || state.Buffer.String() != "demo🙂test\nbody\nend" || len(state.SemanticTokens) > 0 {
		t.Fatal("解除绑定未恢复原始语言或过期响应修改了文档")
	}
	fixture.services.Wait()
	var changed, saved bool

	for _, entry := range fixture.log() {
		switch entry.Method {
		case "textDocument/didChange":
			changed = bytes.Contains(entry.Params, []byte(`"character":3`)) && bytes.Index(entry.Params, []byte(`"text":"test"`)) < bytes.Index(entry.Params, []byte(`"text":"demo"`))
		case "textDocument/didSave":
			saved = bytes.Contains(entry.Params, []byte(`"text":"demo🙂test\nbody\nend"`))
		}
	}

	if !changed || !saved {
		t.Fatal("增量位置、编辑顺序或保存正文错误", fixture.log())
	}
}

// TestStalledShutdown 无响应的服务器不能让退出流程一直等待。
func TestStalledShutdown(t *testing.T) {
	fixture := newServerFixture(t)
	state := &editor.State{Buffer: editor.NewBuffer("draft")}
	doc := fixture.bind(filepath.Join(t.TempDir(), "demo"), state, fixture.provider("unresponsive"))
	fixture.await(func() bool { return !doc.connections[0].Restarting() })
	doc.Close()
	done := make(chan struct{})
	go func() {
		fixture.services.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("未回收不响应 shutdown 的服务器进程")
	}
}
