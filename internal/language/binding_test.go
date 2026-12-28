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

// TestMultipleServers 用原生编辑器输入验证通知顺序、诊断合并、补全、能力排除和格式化撤销。
func TestMultipleServers(t *testing.T) {
	fixture := newServerFixture(t)
	path := filepath.Join(t.TempDir(), "demo.txt")
	state := &editor.State{Buffer: editor.NewBuffer("x"), TabSize: 2}
	servers := []*Server{
		{Languages: []string{"demo"}, Section: "first", ExcludeFeatures: []string{"hover"}},
		{Languages: []string{"demo"}, Section: "second"},
	}
	doc := fixture.bind(path, state, servers, fixture.config)
	tester := ui.NewTester(func() { editor.View(state).Label("Editor") }, 640, 480)
	defer tester.Close()
	fixture.await(func() bool { return len(state.Diagnostics()) == 2 })
	first, second := doc.connections[0], doc.connections[1]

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
	doc.Format()
	fixture.await(func() bool { return doc.pending["formatting"] == nil })

	if state.Buffer.String() != "firsts" || !state.Buffer.Undo() || state.Buffer.String() != "s" {
		t.Fatal("格式化没有选用第一个服务器或无法完整撤销", state.Buffer.String())
	}
	doc.Format()
	state.Buffer.Set("new draft")
	second.publish(publication{URI: doc.uri, Version: new(uint64), Items: []diagnostic{{Message: "old"}}})

	if len(state.Diagnostics()) != 0 {
		t.Fatal("旧诊断覆盖了新内容")
	}
	second.publish(publication{URI: doc.uri, Items: []diagnostic{{Message: "current"}}})
	survivor := second.process
	fixture.services.Bind(doc, state, path, Mode{ID: "demo"}, Provider{"test", servers[1:], fixture.config})
	doc.Format()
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

	if len(methods) != 2 || hover != 1 || opens != 2 || format < 2 {
		t.Fatal("重复打开或未过滤被排除的能力", methods)
	}
	for _, events := range methods {
		edit := slices.Index(events, "textDocument/didChange")
		complete := slices.Index(events, "textDocument/completion")

		if edit < 0 || complete <= edit {
			t.Fatal("补全没有使用最新编辑", events)
		}
	}
}

// TestRebindMode 同一连接下切换模式和另存文件按原顺序关闭再打开。
func TestRebindMode(t *testing.T) {
	fixture := newServerFixture(t)
	dir := t.TempDir()
	state := &editor.State{Buffer: editor.NewBuffer("draft")}
	servers := []*Server{{Languages: []string{"demo", "other"}, Section: "ready"}}
	path := filepath.Join(dir, "old.demo")
	doc := fixture.bind(path, state, servers, fixture.config)
	connection := doc.connections[0]
	fixture.await(func() bool { return !connection.Restarting() })
	process := connection.process
	next := fixture.services.Bind(doc, state, filepath.Join(dir, "new.demo"), Mode{ID: "other"}, Provider{"test", servers, fixture.config})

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
	servers := []*Server{{Section: "outline", Languages: []string{"demo"}}}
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
	doc := fixture.bind(path, state, servers, fixture.config)
	fixture.await(func() bool { return doc.folding.ranges[0] == 1 })
	process := doc.connections[0].process

	if same := fixture.services.Bind(doc, state, path, first, Provider{"test", servers, fixture.config}); same != doc {
		same.Close()
		t.Fatal("启用服务器折叠后重复绑定了同一语言实例")
	}
	next := mode("#")
	rebound := fixture.services.Bind(doc, state, path, next, Provider{"test", servers, fixture.config})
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
	tester := ui.NewTester(func() { editor.View(state).Label("Editor") }, 640, 480)
	defer tester.Close()

	if err := tester.Focus("Editor"); err != nil {
		t.Fatal(err)
	}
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

// TestResultSources 第一台返回空悬停和定义，第二台给出结果。只有第一台提供格式化。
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
			servers := []*Server{
				{Section: "first", Languages: []string{"demo"}},
				{Section: "second", Languages: []string{"demo"}, ExcludeFeatures: []string{"formatting"}},
			}
			doc := fixture.bind(filepath.Join(t.TempDir(), "demo"), state, servers, fixture.config)
			fixture.await(func() bool { return len(doc.reports) == 2 })
			doc.connections[1].publish(publication{URI: doc.uri})
			tester := ui.NewTester(func() { editor.View(state) }, 640, 480)
			defer tester.Close()
			state.OnHover(editor.HoverRequest{Version: state.Buffer.Version()})
			hover := fixture.next()
			state.OnDefinition(0)
			definition := fixture.next()
			doc.Format()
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

// TestCompletionAfterRestart 失效的首批候选不能决定另一台服务器的替换范围。
func TestCompletionAfterRestart(t *testing.T) {
	fixture := newServerFixture(t)
	state := &editor.State{Buffer: editor.NewBuffer("s")}
	servers := []*Server{
		{Section: "suffix", Languages: []string{"demo"}},
		{Section: "second", Languages: []string{"demo"}},
	}
	doc := fixture.bind(filepath.Join(t.TempDir(), "demo"), state, servers, fixture.config)
	fixture.await(func() bool { return len(doc.providers("completion")) == 2 && len(doc.reports) == 1 })
	tester := ui.NewTester(func() { editor.View(state).Label("Editor") }, 640, 480)
	defer tester.Close()
	if err := tester.Focus("Editor"); err != nil {
		t.Fatal(err)
	}
	state.Select(1, 1)
	doc.complete(editor.CompletionRequest{Version: state.Buffer.Version(), Offset: 1, Prefix: "s", Explicit: true})
	complete := fixture.next()
	doc.connections[0].Restart()
	complete()
	tester.Frame()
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
			servers := []*Server{
				{Section: "ready", Languages: []string{"demo"}},
				{Section: "result", Languages: []string{"demo"}},
			}
			doc := fixture.bind(filepath.Join(t.TempDir(), "example.demo"), state, servers[:test.servers], fixture.config)
			tester := ui.NewTester(func() { editor.View(state).Label("Editor") }, 640, 480)
			defer tester.Close()
			fixture.await(func() bool { return len(doc.providers("completion")) == test.servers })

			if err := tester.Focus("Editor"); err != nil {
				t.Fatal(err)
			}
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
	servers := []*Server{{Section: "outline", Languages: []string{"demo"}}}
	doc := fixture.bind(path, state, servers, fixture.config)
	server := doc.connections[0]
	fixture.await(func() bool { return doc.CanFormat() })
	doc.Format()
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

	doc.Format()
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

	doc.Format()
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
	doc := fixture.bind(filepath.Join(t.TempDir(), "demo"), state, []*Server{{Section: "unresponsive", Languages: []string{"demo"}}}, fixture.config)
	fixture.await(func() bool { return doc.CanFormat() })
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
