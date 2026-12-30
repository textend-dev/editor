package language

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
	"github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	"go.lsp.dev/jsonrpc2"
)

type event struct {
	PID    int
	Method string
	Params jsontext.Value `json:",omitzero"`
}

// TestServerProcess 用测试程序自身模拟语言服务器，通过标准输入输出收发 LSP 消息。
func TestServerProcess(t *testing.T) {
	args := os.Args

	if len(args) < 5 || args[2] != "--" {
		return
	}
	log, err := os.OpenFile(args[3], os.O_APPEND|os.O_WRONLY, 0o600)

	if err != nil {
		t.Fatal(err)
	}
	mode := args[4]
	stream := jsonrpc2.NewStream(stdio{os.Stdin, os.Stdout})
	write := func(message jsonrpc2.Message) {
		if _, err := stream.Write(t.Context(), message); err != nil {
			t.Fatal(err)
		}
	}

	for {
		message, _, err := stream.Read(t.Context())

		if err != nil {
			t.Fatal(err)
		}
		if response, ok := message.(*jsonrpc2.Response); ok {
			if response.Err() != nil {
				t.Fatal(response.Err())
			}
			continue
		}
		request := message.(jsonrpc2.RequestMessage)
		data, err := json.Marshal(event{os.Getpid(), request.Method(), jsontext.Value(request.Params())})

		if err != nil {
			t.Fatal(err)
		}
		if _, err := log.Write(append(data, '\n')); err != nil {
			t.Fatal(err)
		}
		switch request.Method() {
		case "shutdown":
			if mode == "unresponsive" {
				time.Sleep(time.Minute)
			}
		case "exit":
			os.Exit(0)
		case "textDocument/didSave":
			if mode == "pull" {
				write(jsonrpc2.NewCall(jsonrpc2.NewNumberID(1), "workspace/diagnostic/refresh", nil))
			}
		case "textDocument/didOpen":
			switch mode {
			case "crash":
				os.Exit(1)
			case "first", "second":
				var params documentParams

				if err := json.Unmarshal(request.Params(), &params); err != nil {
					t.Fatal(err)
				}
				report := fmt.Sprintf(`{"uri":%q,"diagnostics":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"message":%q}]}`, params.TextDocument.URI, mode)
				write(jsonrpc2.NewNotification("textDocument/publishDiagnostics", []byte(report)))
			}
		}
		if call, ok := message.(*jsonrpc2.Call); ok {
			if request.Method() == "textDocument/diagnostic" {
				write(diagnosticResponse(t, call))
				continue
			}
			result, err := serverResponse(mode, request.Method())
			write(jsonrpc2.NewResponse(call.ID(), []byte(result), err))
		}
	}
}

// serverResponse 让两个服务器返回不同结果，以区分合并和按注册顺序选取。
func serverResponse(mode, method string) (string, error) {
	switch method {
	case "initialize":
		if mode == "pull" || mode == "lint" {
			return fmt.Sprintf(`{"capabilities":{"textDocumentSync":{"openClose":true,"change":1,"save":true},
				"diagnosticProvider":{"identifier":"test","interFileDependencies":%t,"workspaceDiagnostics":false}}}`, mode == "pull"), nil
		}
		if mode == "outline" {
			return `{"capabilities":{"textDocumentSync":{"openClose":true,"change":2,"save":{"includeText":true}},
				"documentFormattingProvider":true,
				"semanticTokensProvider":{"legend":{"tokenTypes":["function"]},"full":true},
				"foldingRangeProvider":true}}`, nil
		}
		if mode == "initErr" {
			return "", errors.New("initialization failed")
		}
		return fmt.Sprintf(`{"serverInfo":{"name":%q},"capabilities":{"textDocumentSync":{"openClose":true,"change":1,"save":true},"completionProvider":{},"hoverProvider":true,"definitionProvider":true,"documentFormattingProvider":true}}`, mode), nil
	case "textDocument/semanticTokens/full":
		return `{"data":[0,0,1,0,0]}`, nil
	case "textDocument/foldingRange":
		return `[{"startLine":0,"endLine":1}]`, nil
	case "textDocument/completion":
		switch mode {
		case "property":
			return `[{"label":"port","filterText":"\"port\"","insertTextFormat":2,"textEdit":{"newText":"\"port\": ${1:0}","range":{"start":{"line":1,"character":1},"end":{"line":1,"character":4}}}},{"label":"factor"}]`, nil
		case "insert":
			return `[{"label":"ort","textEdit":{"newText":"ort","range":{"start":{"line":1,"character":3},"end":{"line":1,"character":3}}}}]`, nil
		case "suffix":
			return `[{"label":"suffix","textEdit":{"newText":"uffix","range":{"start":{"line":0,"character":1},"end":{"line":0,"character":1}}}}]`, nil
		}
		return fmt.Sprintf(`[{"label":%q}]`, mode), nil
	case "textDocument/formatting":
		if mode == "unchanged" {
			return "[]", nil
		}
		return fmt.Sprintf(`[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":0}},"newText":%q}]`, mode), nil
	case "textDocument/hover":
		if mode == "second" {
			return `{"contents":"second"}`, nil
		}
	case "textDocument/definition":
		if mode == "second" {
			return `{"uri":"file:///second","range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}}}`, nil
		}
	}
	return "null", nil
}

type serverFixture struct {
	t        *testing.T
	services *Services
	dispatch chan func()
	logPath  string
}

// newServerFixture 让测试线程按宿主的顺序执行回调，子进程单独记录收到的消息。
func newServerFixture(t *testing.T) *serverFixture {
	t.Helper()
	dispatch := make(chan func(), 64)
	fixture := &serverFixture{
		t: t, dispatch: dispatch, logPath: filepath.Join(t.TempDir(), "requests.jsonl"),
		services: &Services{Dispatch: func(run func()) { dispatch <- run }, Changed: func() {}},
	}

	if err := os.WriteFile(fixture.logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fixture.services.Wait)
	return fixture
}

func (fixture *serverFixture) provider(mode string) Provider {
	fixture.t.Helper()
	path, err := os.Executable()

	if err != nil {
		fixture.t.Fatal(err)
	}
	options := Config{Enabled: true, Command: path, Arguments: []string{"-test.run=^TestServerProcess$", "--", fixture.logPath, mode}}
	return Provider{
		ExtensionID: mode,
		Server:      &Server{Languages: []string{"demo"}},
		Config:      func() Config { return options },
	}
}

func (fixture *serverFixture) bind(path string, state *editor.State, providers ...Provider) *Binding {
	doc := fixture.services.Bind(nil, state, path, Mode{ID: "demo", Language: state.Buffer.Language()}, providers...)
	fixture.t.Cleanup(doc.Close)
	return doc
}

// await 执行主线程回调，直到条件满足或超时。
func (fixture *serverFixture) await(done func() bool) {
	fixture.t.Helper()
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()

	for !done() {
		select {
		case run := <-fixture.dispatch:
			run()
		case <-timeout.C:
			fixture.t.Fatalf("等待语言服务器超时，已收到 %v", fixture.log())
		}
	}
}

// log 按接收顺序读取子进程记录的协议消息。
func (fixture *serverFixture) log() []event {
	fixture.t.Helper()
	data, err := os.ReadFile(fixture.logPath)

	if err != nil {
		fixture.t.Fatal(err)
	}
	var events []event

	for line := range bytes.Lines(data) {
		var entry event

		if err := json.Unmarshal(line, &entry); err != nil {
			fixture.t.Fatal(err)
		}
		events = append(events, entry)
	}
	return events
}

// TestServerLifecycle 读取实际协议消息，验证动态配置、启动参数和最后一个文档关闭的处理。
func TestServerLifecycle(t *testing.T) {
	fixture := newServerFixture(t)
	state := &editor.State{Buffer: editor.NewBuffer("original")}
	path := filepath.Join(t.TempDir(), "draft #一.txt")
	provider := fixture.provider("ready")
	options := provider.Config()
	options.Trace = "off"
	provider.Config = func() Config { return options }
	doc := fixture.bind(path, state, provider)
	server := doc.Connections()[0]
	mode := Mode{ID: "demo"}
	setTrace := func(trace string) {
		options.Trace = trace
		fixture.services.Bind(doc, state, path, mode, provider)
	}

	// 就绪前改回初始值，无需再通知服务器。
	setTrace("messages")
	setTrace("off")
	fixture.await(func() bool { return !server.Restarting() })

	if server.Failure() != nil || server.Name() != "ready" {
		t.Fatalf("首次启动失败：%v", server.Failure())
	}
	process := server.process
	state.Buffer.Set("saved")
	doc.Saved(state.Buffer.Snapshot())
	options.Settings = map[string]any{"lint": true}
	options.Trace = "verbose"

	for range 2 {
		if fixture.services.Bind(doc, state, path, mode, provider) != doc || server.process != process {
			t.Fatal("非启动项变化或重复写入相同配置不应替换进程或文档")
		}
	}
	options.Arguments = append(options.Arguments, "--updated")
	fixture.services.Bind(doc, state, path, mode, provider)

	if server.process == process || !server.Restarting() {
		t.Fatal("修改启动参数没有更换进程")
	}
	state.Buffer.Set("updated while restarting")
	setTrace("off")
	setTrace("messages")
	fixture.await(func() bool { return !server.Restarting() })
	options.Command = ""

	if fixture.services.Bind(doc, state, path, mode, provider) != nil {
		t.Fatal("清空命令后仍有连接")
	}
	fixture.services.Wait()
	var methods []string

	for _, entry := range fixture.log() {
		if entry.Method == "$/setTrace" {
			methods = append(methods, entry.Method+" "+string(entry.Params))
			continue
		}
		methods = append(methods, entry.Method)

		if entry.Method == "textDocument/didOpen" {
			want := state.Buffer.String()

			if len(methods) == 3 {
				want = "original"
			}
			if !bytes.Contains(entry.Params, []byte(want)) || !bytes.Contains(entry.Params, []byte(fileURI(path))) {
				t.Fatalf("服务器收到了错误的正文或路径：%s", entry.Params)
			}
		}
	}
	want := []string{
		"initialize", "initialized", "textDocument/didOpen", "textDocument/didChange", "textDocument/didSave",
		`$/setTrace {"value":"verbose"}`, "workspace/didChangeConfiguration", "shutdown", "exit",
		"initialize", "initialized", `$/setTrace {"value":"messages"}`, "workspace/didChangeConfiguration", "textDocument/didOpen",
		"textDocument/didClose", "shutdown", "exit",
	}

	if !slices.Equal(methods, want) {
		t.Fatalf("协议顺序错误：%v", methods)
	}
}

// TestServerConfig 区分空对象与撤销覆盖，核对配置查询和实际通知使用相同的值。
func TestServerConfig(t *testing.T) {
	fixture := newServerFixture(t)
	provider := fixture.provider("ready")
	config := provider.Config()
	config.Settings = map[string]any{"mode": "original"}
	provider.Config = func() Config { return config }
	fixture.services.SetConfig(provider.Server, map[string]any{"mode": "temporary"})
	state := &editor.State{Buffer: editor.NewBuffer("")}
	path := filepath.Join(t.TempDir(), "draft")
	doc := fixture.bind(path, state, provider)
	connection := doc.Connections()[0]
	proc := connection.process
	fixture.await(func() bool { return !connection.Restarting() })
	check := func(want any) {
		t.Helper()
		items, err := configuration([]byte(`{"items":[{"section":"mode"}]}`), proc.settings.Load().Settings)

		if err != nil || !reflect.DeepEqual(items, []any{want}) || connection.process != proc {
			t.Fatalf("配置查询结果 %v，期望 %v，错误 %v，进程已更换 %v", items, want, err, connection.process != proc)
		}
	}
	config.Settings = map[string]any{"mode": "saved"}
	fixture.services.Bind(doc, state, path, Mode{ID: "demo"}, provider)
	fixture.services.SetConfig(&Server{}, map[string]any{"mode": "unrelated"})
	check("temporary")
	fixture.services.SetConfig(provider.Server, map[string]any{})
	check(nil)
	fixture.services.SetConfig(provider.Server, nil)
	check("saved")
	doc.Close()
	fixture.services.Wait()
	var notifications []string

	for _, entry := range fixture.log() {
		if entry.Method == "workspace/didChangeConfiguration" {
			notifications = append(notifications, string(entry.Params))
		}
	}
	want := []string{`{"settings":{"mode":"temporary"}}`, `{"settings":{}}`, `{"settings":{"mode":"saved"}}`}

	if !slices.Equal(notifications, want) {
		t.Fatalf("配置通知 %v，期望 %v", notifications, want)
	}
}

// TestInitializationOptions 只在握手时发送初始化参数，内容改变后重新握手。
func TestInitializationOptions(t *testing.T) {
	fixture := newServerFixture(t)
	doc := fixture.bind(filepath.Join(t.TempDir(), "file"), &editor.State{Buffer: editor.NewBuffer("")}, fixture.provider("ready"))
	server := doc.Connections()[0]
	fixture.await(func() bool { return !server.Restarting() })
	initial := server.process
	options := server.config
	options.InitializationOptions = map[string]any{"provideFormatter": true}
	server.update(options)
	fixture.await(func() bool { return !server.Restarting() })
	restarted := server.process
	options.InitializationOptions = map[string]any{"provideFormatter": true}
	server.update(options)

	if initial == restarted || server.process != restarted {
		t.Fatal("只有初始化参数发生变化时才应重启服务器")
	}
	doc.Close()
	fixture.services.Wait()
	var handshakes []string

	for _, entry := range fixture.log() {
		if entry.Method == "initialize" {
			var params struct {
				Options jsontext.Value `json:"initializationOptions"`
			}

			if err := json.Unmarshal(entry.Params, &params); err != nil {
				t.Fatal(err)
			}
			handshakes = append(handshakes, string(params.Options))
		} else if bytes.Contains(entry.Params, []byte("provideFormatter")) {
			t.Fatalf("初始化选项被重复发送到 %s", entry.Method)
		}
	}
	if !slices.Equal(handshakes, []string{"", `{"provideFormatter":true}`}) {
		t.Fatalf("初始化请求中的参数错误：%v", handshakes)
	}
}

// TestServerCrashLimit 只有完成初始化的断线才会自动重启，重启时使用最新的未保存正文。
func TestServerCrashLimit(t *testing.T) {
	fixture := newServerFixture(t)
	state := &editor.State{Buffer: editor.NewBuffer("original")}
	doc := fixture.bind(filepath.Join(t.TempDir(), "draft"), state, fixture.provider("crash"))
	server := doc.Connections()[0]
	fixture.await(func() bool { return len(server.crashes) == 1 || server.Failure() != nil })
	state.Buffer.Set("unsaved")
	fixture.await(func() bool { return server.Failure() != nil })

	if !server.Crashed() || server.process != nil {
		t.Fatalf("连续异常退出后没有停止重启：%v", server.Failure())
	}
	var opened int

	for _, entry := range fixture.log() {
		if entry.Method == "textDocument/didOpen" {
			opened++

			if opened > 1 && !bytes.Contains(entry.Params, []byte("unsaved")) {
				t.Fatalf("恢复时丢失未保存内容：%s", entry.Params)
			}
		}
	}
	if opened != 5 {
		t.Fatalf("连续崩溃期间共打开 %d 次文档", opened)
	}
	server.Restart()
	retry := server.process
	server.Restart()

	if !server.Restarting() || server.process != retry || server.Failure() == nil {
		t.Fatal("手动重启期间未保留提示或重复创建了进程")
	}
	fixture.await(func() bool { return !server.Restarting() })

	if server.Failure() != nil || len(server.crashes) != 0 {
		t.Fatal("手动重启成功后未清除错误")
	}
}

// TestServerInitializeError 初始化报错后等待用户重试，退出时不再尝试启动。
func TestServerInitializeError(t *testing.T) {
	fixture := newServerFixture(t)
	state := &editor.State{Buffer: editor.NewBuffer("")}
	doc := fixture.bind(filepath.Join(t.TempDir(), "test"), state, fixture.provider("initErr"))
	server := doc.Connections()[0]
	fixture.await(func() bool { return server.Failure() != nil })
	doc.Close()
	server.Restart()
	fixture.services.Wait()

	if log := fixture.log(); len(log) != 1 || log[0].Method != "initialize" || server.Crashed() {
		t.Fatalf("初始化失败时收到了错误的消息：%v", log)
	}
}

func TestWorkspaceConfiguration(t *testing.T) {
	settings := map[string]any{"gopls": map[string]any{"semanticTokens": true}}
	query := []byte(`{"items":[{"section":"gopls.semanticTokens"},{"section":"unknown"},{}]}`)
	items, err := configuration(query, settings)

	if err != nil || !reflect.DeepEqual(items, []any{true, nil, settings}) {
		t.Fatalf("workspace/configuration 返回 %v，错误 %v", items, err)
	}
}

// TestWorkspaceFolders 用同一目录分别启动项目和单文件连接，核对握手声明与服务器主动查询的结果。
func TestWorkspaceFolders(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "项目 #1")

	for _, mode := range []string{"project", "single"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			left, right := jsonrpc2.NewChannelStreamPair(1)
			client, server := jsonrpc2.NewConn(left), jsonrpc2.NewConn(right)
			defer client.Close()
			defer server.Close()
			conn := Connection{key: connectionKey{directory: dir, isSingleFile: mode == "single"}}
			var want []map[string]string

			if !conn.key.isSingleFile {
				want = []map[string]string{{"uri": fileURI(dir), "name": filepath.Base(dir)}}
			}
			server.Go(ctx, func(_ context.Context, request *jsonrpc2.Request) (any, error) {
				if request.Method() != "initialize" {
					return nil, nil
				}
				var params struct {
					Capabilities struct {
						Workspace struct {
							Folders     bool `json:"workspaceFolders"`
							Diagnostics struct {
								Refresh bool `json:"refreshSupport"`
							} `json:"diagnostics"`
						} `json:"workspace"`
						TextDocument struct {
							Diagnostic *struct{} `json:"diagnostic"`
							Publish    struct {
								Version bool `json:"versionSupport"`
							} `json:"publishDiagnostics"`
						} `json:"textDocument"`
					} `json:"capabilities"`
					Folders []map[string]string `json:"workspaceFolders"`
				}

				if err := json.Unmarshal(request.Params(), &params); err != nil {
					return nil, err
				}
				caps := params.Capabilities

				if !caps.Workspace.Diagnostics.Refresh || caps.TextDocument.Diagnostic == nil || !caps.TextDocument.Publish.Version {
					return nil, fmt.Errorf("诊断能力声明错误：%s", request.Params())
				}
				if !caps.Workspace.Folders || !reflect.DeepEqual(params.Folders, want) {
					return nil, fmt.Errorf("工作区初始化参数错误：%s", request.Params())
				}
				return struct{}{}, nil
			})

			if _, _, err := conn.initialize(&process{ctx: ctx, conn: client}, Config{}); err != nil {
				t.Fatal(err)
			}
			var result []map[string]string

			if _, err := server.Call(ctx, "workspace/workspaceFolders", nil, &result); err != nil {
				t.Fatal(err)
			}
			// 单文件响应必须是 null，空数组表示已打开工作区但没有配置任何目录。
			if !reflect.DeepEqual(result, want) {
				t.Fatalf("工作区查询得到 %#v，期望 %#v", result, want)
			}
		})
	}
}

// TestServerScope 同一项目的文档共用启动中的连接，不同项目和单文件模式相互独立。
func TestServerScope(t *testing.T) {
	fixture := newServerFixture(t)
	const marker = ".test-workspace"
	provider := fixture.provider("ready")
	provider.Server.RootMarkers = [][]string{{marker}}
	bind := func(path string) *Binding {
		return fixture.bind(path, &editor.State{Buffer: editor.NewBuffer(path)}, provider)
	}
	project := func() string {
		t.Helper()
		root := t.TempDir()

		if err := os.Mkdir(filepath.Join(root, marker), 0o700); err != nil {
			t.Fatal(err)
		}
		return root
	}
	first, second, single := project(), project(), t.TempDir()
	main := bind(filepath.Join(first, "file"))
	sibling := bind(filepath.Join(first, marker, "sibling"))
	other := bind(filepath.Join(second, "file"))
	loose := bind(filepath.Join(single, "file"))
	neighbor := bind(filepath.Join(single, "neighbor"))
	shared := main.Connections()[0]

	if len(fixture.services.connections) != 3 || shared != sibling.Connections()[0] || loose.Connections()[0] != neighbor.Connections()[0] {
		t.Fatal("项目或单文件模式的连接没有按目录复用")
	}
	fixture.await(func() bool {
		for _, server := range fixture.services.connections {
			if server.Restarting() {
				return false
			}
		}
		return true
	})
	main.Close()

	if shared.process == nil || len(shared.documents) != 1 {
		t.Fatal("关闭同项目的一个文档时提前停止了连接")
	}
	sibling.Close()
	other.Close()
	loose.Close()
	neighbor.Close()
	fixture.services.Wait()
	var roots []string

	for _, entry := range fixture.log() {
		if entry.Method == "initialize" {
			var init struct {
				Root string `json:"rootUri"`
			}

			if err := json.Unmarshal(entry.Params, &init); err != nil {
				t.Fatal(err)
			}
			roots = append(roots, init.Root)
		}
	}
	want := []string{"", fileURI(first), fileURI(second)}
	slices.Sort(roots)
	slices.Sort(want)

	if !slices.Equal(roots, want) || len(fixture.services.connections) != 0 {
		t.Fatalf("工作区或关闭后的连接数错误：%v，剩余连接 %d", roots, len(fixture.services.connections))
	}
}
