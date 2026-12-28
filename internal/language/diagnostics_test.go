package language

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
	"github.com/go-json-experiment/json"
	"go.lsp.dev/jsonrpc2"
)

// diagnosticResponse 通过上次报告的 ID 区分首次请求、结果未变和清空。
func diagnosticResponse(t *testing.T, call *jsonrpc2.Call) *jsonrpc2.Response {
	t.Helper()
	var params diagnosticParams

	if err := json.Unmarshal(call.Params(), &params); err != nil || params.Identifier != "test" || params.TextDocument.URI == "" {
		t.Fatalf("诊断请求参数错误：%s", call.Params())
	}
	var result string

	switch params.PreviousResultID {
	case "", "empty":
		result = `{"kind":"full","resultId":"one","items":[{"range":{"start":{"line":0,"character":2},"end":{"line":0,"character":3}},"message":"error"}]}`
	case "one":
		result = `{"kind":"unchanged","resultId":"two"}`
	case "two":
		result = `{"kind":"full","resultId":"empty","items":[]}`
	default:
		t.Fatal(params.PreviousResultID)
	}
	return jsonrpc2.NewResponse(call.ID(), []byte(result), nil)
}

func TestPullDiagnostics(t *testing.T) {
	fixture := newServerFixture(t)
	state := &editor.State{Buffer: editor.NewBuffer("🙂x")}
	servers := []*Server{
		{Section: "pull", Languages: []string{"demo"}},
		{Section: "first", Languages: []string{"demo"}},
	}
	doc := fixture.bind(filepath.Join(t.TempDir(), "example"), state, servers, fixture.config)
	connection := doc.connections[0]
	fixture.await(func() bool { return len(state.Diagnostics()) == 2 })

	if items := state.Diagnostics(); items[0].Source != "first" || items[1].Start != 4 || items[1].End != 5 {
		t.Fatal(items)
	}
	connection.publish(publication{URI: doc.uri, Items: []diagnostic{{Message: "push"}}})

	if len(state.Diagnostics()) != 3 {
		t.Fatal("同一服务器的推送覆盖了拉取结果")
	}
	connection.publish(publication{URI: doc.uri})

	// 测试服务器收到保存通知后主动要求刷新。
	doc.Saved(state.Buffer.Snapshot())
	fixture.await(func() bool { return doc.reports[connection].resultID == "two" })

	if len(state.Diagnostics()) != 2 {
		t.Fatal("unchanged 清除了现有报告")
	}
	doc.Saved(state.Buffer.Snapshot())
	fixture.await(func() bool { return doc.reports[connection].resultID == "empty" })

	if items := state.Diagnostics(); len(items) != 1 || items[0].Source != "first" {
		t.Fatal("空报告误清除了其他服务器的诊断", items)
	}
	connection.Restart()
	fixture.await(func() bool { return len(state.Diagnostics()) == 2 })
}

func TestCrossFileDiagnostics(t *testing.T) {
	fixture := newServerFixture(t)
	dir := t.TempDir()
	servers := []*Server{
		{Section: "pull", Languages: []string{"demo"}},
		{Section: "lint", Languages: []string{"demo"}},
	}
	bind := func(name string) *Binding {
		return fixture.bind(filepath.Join(dir, name), &editor.State{Buffer: editor.NewBuffer("abx")}, servers, fixture.config)
	}
	left, right := bind("left"), bind("right")
	project, lint := right.connections[0], right.connections[1]
	fixture.await(func() bool { return len(left.state.Diagnostics()) == 2 && len(right.state.Diagnostics()) == 2 })

	// 空闲后的首次跨文件拉取立即发出。暂缓交付，模拟右侧的慢请求。
	report := right.reports[project]
	report.nextPull = time.Time{}
	right.scheduleCrossFileDiagnostics(project)
	deliver := fixture.next()
	left.buffer.Set("new")
	left.buffer.Set("newer")
	right.ResumeDiagnostics()
	deliver()

	if report.resultID != "two" || len(right.state.Diagnostics()) != 2 {
		t.Fatal("持续修改左侧时，右侧仍应接收在途的 unchanged 报告")
	}
	fixture.await(func() bool { return report.resultID == "empty" })

	if report.cancel != nil || right.reports[lint].resultID != "one" || len(right.state.Diagnostics()) != 1 {
		t.Fatal("右侧应只向声明跨文件依赖的服务器补拉一次")
	}
	isHidden := true
	fixture.services.IsVisible = func(state *editor.State) bool { return state != right.state || !isHidden }
	left.Close()

	if !report.isPending || report.cancel != nil {
		t.Fatal("后台文档应推迟到重新显示时刷新")
	}
	isHidden = false
	right.ResumeDiagnostics()
	fixture.await(func() bool { return len(right.state.Diagnostics()) == 2 })
}

func TestDiagnosticThrottle(t *testing.T) {
	fixture := newServerFixture(t)
	state := &editor.State{Buffer: editor.NewBuffer("abx")}
	servers := []*Server{{Section: "pull", Languages: []string{"demo"}}}
	doc := fixture.bind(filepath.Join(t.TempDir(), "example"), state, servers, fixture.config)
	connection := doc.connections[0]
	fixture.await(func() bool { return len(state.Diagnostics()) == 1 })
	report := doc.reports[connection]

	// 定时器到期但主线程尚未处理时又收到变更，不能推迟本轮或多发一轮。
	report.nextPull = time.Now().Add(crossFileInterval)
	doc.scheduleCrossFileDiagnostics(connection)
	due := fixture.next()
	doc.scheduleCrossFileDiagnostics(connection)
	doc.ResumeDiagnostics()
	due()
	deliver := fixture.next()
	deliver()

	if report.resultID != "two" || report.cancel != nil {
		t.Fatal("节流窗口内的变更应在原定时间合并拉取")
	}

	// 目标文档自己的正文已变，不能再交付旧版本的结果。
	doc.scheduleDiagnostics(connection, 0)
	stale := fixture.next()
	state.Buffer.Set("new")
	stale()

	if report.resultID != "two" || doc.reports[connection].resultID != "" {
		t.Fatal("目标文档已修改，仍接收了旧报告")
	}
	fixture.await(func() bool { return len(state.Diagnostics()) == 1 })
}

func TestDiagnosticPreferences(t *testing.T) {
	fixture := newServerFixture(t)
	state := &editor.State{Buffer: editor.NewBuffer("xyz")}
	servers := []*Server{
		{Section: "pull", Languages: []string{"demo"}},
		{Section: "lint", Languages: []string{"demo"}, ExcludeFeatures: []string{"diagnostics"}},
	}
	doc := fixture.bind(filepath.Join(t.TempDir(), "test"), state, servers, func(section string) Config {
		config := fixture.config(section)
		config.Diagnostics.Enabled = new(section == "lint")
		return config
	})
	connection := doc.connections[0]
	fixture.await(func() bool { return !connection.Restarting() && !doc.connections[1].Restarting() })

	if !doc.reports[connection].isPending || len(doc.reports) != 1 {
		t.Fatal("禁用诊断时应延后拉取，排除能力时不应发请求")
	}
	config := connection.config
	config.Diagnostics.Enabled = new(true)
	config.Diagnostics.Delay = 60000
	connection.update(config)
	fixture.await(func() bool { return len(state.Diagnostics()) == 1 })
	state.Buffer.Set("abc")
	fixture.await(func() bool { return doc.showLater != nil })

	if len(state.Diagnostics()) != 0 {
		t.Fatal("未遵守显示延迟")
	}
	config.Diagnostics.Delay = 0
	connection.update(config)

	if len(state.Diagnostics()) != 1 || len(doc.reports) != 1 {
		t.Fatal("修改显示延迟后未更新诊断或未过滤被排除的服务器")
	}
	doc.Close()
	fixture.services.Wait()
	var pulls int

	for _, event := range fixture.log() {
		if event.Method == "textDocument/diagnostic" {
			pulls++
		}
	}

	if pulls != 2 {
		t.Fatalf("预期启用和编辑后各拉取一次，实际 %d 次", pulls)
	}
}

func TestDiagnosticRetry(t *testing.T) {
	cancelled := jsonrpc2.NewError(-32802, "ServerCancelled")

	if !retryDiagnostics(cancelled) || retryDiagnostics(jsonrpc2.ErrInvalidParams) {
		t.Fatal("只在服务器取消诊断时默认重试")
	}
	cancelled.Data = []byte(`{"retriggerRequest":false}`)

	if retryDiagnostics(cancelled) {
		t.Fatal("服务器明确要求停止重试")
	}
}
