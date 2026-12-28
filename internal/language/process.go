package language

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-json-experiment/json"
	"go.lsp.dev/jsonrpc2"
)

// stdio 让 JSON-RPC 连接独占进程的标准输入和输出。
type stdio struct {
	io.ReadCloser
	io.WriteCloser
}

// Close 关闭两端，唤醒正在等待输入或输出的任务。
func (pipes stdio) Close() error {
	return errors.Join(pipes.WriteCloser.Close(), pipes.ReadCloser.Close())
}

// process 对应一次启动。工作线程只持有本次实例，旧进程的事件不能越过重启边界。
type process struct {
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	conn     jsonrpc2.Conn
	settings atomic.Pointer[Config]
	caps     capabilities
	sync     syncOptions
	isReady  bool
	sent     chan struct{}
}

// run 启动独立进程，初始化完成后才由主线程同步此时仍打开的文档。
func (connection *Connection) run(proc *process, config Config) (bool, error) {
	command := exec.Command(config.Command, config.Arguments...)
	command.Dir = connection.key.directory
	input, err := command.StdinPipe()

	if err != nil {
		return false, err
	}
	output, err := command.StdoutPipe()

	if err != nil {
		input.Close()
		return false, err
	}
	pipes := stdio{output, input}

	if err = command.Start(); err != nil {
		pipes.Close()
		return false, err
	}
	conn := jsonrpc2.NewConn(jsonrpc2.NewStream(pipes))
	proc.conn = conn
	name, caps, err := connection.initialize(proc, config.Trace)

	if err == nil {
		proc.sync, err = caps.documentSync()
	}

	if err != nil {
		pipes.Close()
		command.Process.Kill()
		command.Wait()
		conn.Close()
		return false, err
	}
	connection.services.Dispatch(func() {
		if connection.process == proc {
			connection.connected(name, caps, config.Trace)
		}
	})

	select {
	case <-proc.ctx.Done():
		// MyGo 的退出宽限期为 3 秒，留出 1 秒给宿主清理窗口和其他资源。
		deadline := time.AfterFunc(2*time.Second, func() {
			pipes.Close()
			command.Process.Kill()
		})
		defer deadline.Stop()

		if proc.sent != nil {
			<-proc.sent
		}
		if _, err := conn.Call(context.Background(), "shutdown", nil, nil); err == nil {
			_ = conn.Notify(context.Background(), "exit", nil)
		}
		input.Close()
		<-conn.Done()
	case <-conn.Done():
		command.Process.Kill()
	}
	err = command.Wait()
	conn.Close()
	return true, errors.Join(conn.Err(), err)
}

// initialize 在握手前接收服务器请求。每个进程只使用本次启动时的工作区。
func (connection *Connection) initialize(proc *process, trace string) (string, capabilities, error) {
	params := connection.key.initializeParams(trace)
	folders := params["workspaceFolders"]
	proc.conn.Go(context.Background(), func(_ context.Context, message *jsonrpc2.Request) (any, error) {
		switch message.Method() {
		case "workspace/workspaceFolders":
			return folders, nil
		case "workspace/configuration":
			return configuration(message.Params(), proc.settings.Load().Settings)
		case "workspace/diagnostic/refresh":
			connection.services.Dispatch(func() {
				if connection.process == proc {
					connection.refreshDiagnostics(nil)
				}
			})
		case "textDocument/publishDiagnostics":
			var report publication

			if err := json.Unmarshal(message.Params(), &report); err != nil {
				return nil, err
			}
			connection.services.Dispatch(func() {
				if connection.process == proc {
					connection.publish(report)
				}
			})
		default:
			if message.IsCall() {
				return nil, jsonrpc2.ErrMethodNotFound
			}
		}
		return nil, nil
	})
	var response struct {
		Capabilities capabilities `json:"capabilities"`
		Info         struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}

	if _, err := proc.conn.Call(proc.ctx, "initialize", params, &response); err != nil {
		return "", capabilities{}, err
	}
	return response.Info.Name, response.Capabilities, proc.conn.Notify(proc.ctx, "initialized", struct{}{})
}

// send 让同一进程按编辑顺序写通知。依赖该版本的查询只等待此前的通知，不互相等待。
func (proc *process) send(method string, params func() any) {
	previous := proc.sent
	sent := make(chan struct{})
	proc.sent = sent
	go func() {
		defer close(sent)

		if previous != nil {
			<-previous
		}
		_ = proc.conn.Notify(context.Background(), method, params())
	}()
}

// configuration 严格按服务器请求的顺序返回配置项，空节名取得全部设置。
func configuration(data []byte, settings map[string]any) ([]any, error) {
	var query struct {
		Items []struct {
			Section string `json:"section"`
		} `json:"items"`
	}

	if err := json.Unmarshal(data, &query); err != nil {
		return nil, err
	}
	result := make([]any, len(query.Items))

	for index, item := range query.Items {
		var value any = settings

		if item.Section != "" {
			for key := range strings.SplitSeq(item.Section, ".") {
				object, _ := value.(map[string]any)
				value = object[key]
			}
		}
		result[index] = value
	}
	return result, nil
}
