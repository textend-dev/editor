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

// TestMultipleServers 用原生编辑器输入验证通知顺序和诊断合并。
func TestMultipleServers(t *testing.T) {
	fixture := newServerFixture(t)
	path := filepath.Join(t.TempDir(), "demo.txt")
	state := &editor.State{Buffer: editor.NewBuffer("x"), TabSize: 2}
	servers := []*Server{
		{Languages: []string{"demo"}, Section: "first"},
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

	if err := tester.Focus("Editor"); err != nil {
		t.Fatal(err)
	}
	state.Select(0, 1)
	tester.Type("s")
	state.Buffer.Set("new draft")
	second.publish(publication{URI: doc.uri, Version: new(uint64), Items: []diagnostic{{Message: "old"}}})

	if len(state.Diagnostics()) != 0 {
		t.Fatal("旧诊断覆盖了新内容")
	}
	second.publish(publication{URI: doc.uri, Items: []diagnostic{{Message: "current"}}})
	survivor := second.process
	fixture.services.Bind(doc, state, path, "test", Mode{ID: "demo"}, servers[1:], fixture.config)

	if second.process != survivor || state.Buffer.String() != "new draft" || len(state.Diagnostics()) != 1 {
		t.Fatal("移除第一台服务器后，其他进程、正文或诊断变化", state.Buffer.String())
	}
	doc.Close()
	fixture.services.Wait()
	methods := map[int][]string{}
	var opens int

	for _, entry := range fixture.log() {
		methods[entry.PID] = append(methods[entry.PID], entry.Method)

		switch entry.Method {
		case "textDocument/didOpen":
			opens++
		}
	}

	if len(methods) != 2 || opens != 2 {
		t.Fatal("重复打开", methods)
	}
	for _, events := range methods {
		edit := slices.Index(events, "textDocument/didChange")
		if edit < 0 {
			t.Fatal("未发送编辑通知", events)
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
	next := fixture.services.Bind(doc, state, filepath.Join(dir, "new.demo"), "test", Mode{ID: "other"}, servers, fixture.config)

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

// TestIncrementalSave 多处修改按旧位置倒序传送，保存时使用实际写回的正文。
func TestIncrementalSave(t *testing.T) {
	fixture := newServerFixture(t)
	state := &editor.State{Buffer: editor.NewBuffer("a🙂b\nbody\nend")}
	path := filepath.Join(t.TempDir(), "demo")
	servers := []*Server{{Section: "outline", Languages: []string{"demo"}}}
	doc := fixture.bind(path, state, servers, fixture.config)
	server := doc.connections[0]
	fixture.await(func() bool { return !server.Restarting() })
	state.Buffer.Edit(editor.Edit{Start: 0, End: 1, Text: "demo"}, editor.Edit{Start: 5, End: 6, Text: "test"})
	doc.Saved(state.Buffer.Snapshot())

	doc.Close()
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
