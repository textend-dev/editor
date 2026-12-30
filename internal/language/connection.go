package language

import (
	"context"
	"io"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

// Services 随编辑会话持有按需启动的连接。除进程和协议读写外，文档及连接状态都在主线程更新。
type Services struct {
	Dispatch    func(func())
	Changed     func()
	Definition  func(Location)
	IsVisible   func(*editor.State) bool
	connections map[connectionKey]*Connection
	workers     sync.WaitGroup
}

type connectionKey struct {
	server       *Server
	directory    string
	isSingleFile bool
}

// Connection 的作用域由注册实例和项目决定。重启只替换进程，关联的文档保持不变。
type Connection struct {
	services  *Services
	key       connectionKey
	owner     string
	config    Config
	documents map[string]*Binding
	process   *process
	name      string
	failure   error
	crashes   []time.Time
}

// Name 启动前使用命令名，初始化后优先使用服务器报告的名称。
func (connection *Connection) Name() string { return connection.name }

// ExtensionID 定位注册该连接的扩展设置。
func (connection *Connection) ExtensionID() string { return connection.owner }

// Failure 返回应在状态栏显示的错误，重试成功前保留原错误。
func (connection *Connection) Failure() error { return connection.failure }

// Crashed 区分连续崩溃和启动失败。
func (connection *Connection) Crashed() bool { return len(connection.crashes) >= 5 }

// Restarting 表示服务器正在启动，首次启动和重启期间均返回 true。
func (connection *Connection) Restarting() bool {
	return connection.process != nil && !connection.process.isReady
}

// Restart 只重启当前项目的这一条连接。已脱离文档的菜单项不能重新启动进程。
func (connection *Connection) Restart() {
	if len(connection.documents) == 0 || connection.Restarting() {
		return
	}
	connection.start()
}

// start 按当前配置启动，旧进程退出后才执行新的命令。
func (connection *Connection) start() {
	previous := connection.process
	ctx, cancel := context.WithCancel(context.Background())
	proc := &process{ctx: ctx, cancel: cancel, done: make(chan struct{})}
	connection.process = proc
	config := connection.config
	effective := connection.effectiveConfig()
	proc.settings.Store(&effective)

	if previous != nil {
		previous.cancel()
		connection.withdraw()
	}
	services := connection.services
	services.workers.Go(func() {
		defer close(proc.done)

		if previous != nil {
			<-previous.done
		}

		if ctx.Err() != nil {
			return
		}
		isInitialized, err := connection.run(proc, config)

		if ctx.Err() == nil {
			services.Dispatch(func() {
				if connection.process == proc {
					connection.disconnected(isInitialized, err)
				}
			})
		}
	})
	services.Changed()
}

// connected 就绪后先同步启动期间变化的配置，再打开文档的最新正文。
func (connection *Connection) connected(name string, caps capabilities, initialTrace string) {
	proc := connection.process
	proc.isReady = true
	proc.caps = caps

	if name != "" {
		connection.name = name
	}

	if connection.failure != nil {
		connection.failure = nil
		connection.crashes = nil
	}
	connection.syncTrace(initialTrace)

	if settings := proc.settings.Load().Settings; settings != nil {
		connection.configure(settings)
	}
	for _, doc := range connection.documents {
		doc.open(connection)
		doc.refresh()
	}
	// 恢复会话时，跨文件诊断必须看到所有文档的未保存内容。
	connection.refreshDiagnostics(nil)
	connection.services.Changed()
}

// disconnected 只统计最近三分钟内初始化成功后的意外退出。
func (connection *Connection) disconnected(isInitialized bool, err error) {
	connection.process.cancel()
	connection.process = nil

	if isInitialized {
		connection.withdraw()
		now := time.Now()
		connection.crashes = slices.DeleteFunc(connection.crashes, func(crash time.Time) bool {
			return now.Sub(crash) >= 3*time.Minute
		})
		connection.crashes = append(connection.crashes, now)

		if !connection.Crashed() {
			connection.start()
			return
		}
	}

	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	connection.failure = err
	connection.services.Changed()
}

// withdraw 移除失效进程的结果，其他连接仍可提供服务。
func (connection *Connection) withdraw() {
	for _, doc := range connection.documents {
		doc.removeDiagnostics(connection)
		doc.showDiagnostics()
		doc.refresh()
	}
}

// syncTrace 比较发给服务器的值和当前值，启动期间的多次修改只发送最终结果。
func (connection *Connection) syncTrace(previous string) {
	trace := connection.config.Trace

	if trace != previous {
		connection.process.send("$/setTrace", func() any { return map[string]string{"value": trace} })
	}
}

// SetConfig 在主线程更新这次注册的所有连接。nil 撤销覆盖，空对象仍为有效配置。
func (services *Services) SetConfig(server *Server, settings map[string]any) {
	server.override = settings

	for key, connection := range services.connections {
		if key.server == server {
			connection.update(connection.config)
		}
	}
}

// 连接保留用户最新的配置，只有交给进程的副本使用扩展覆盖值。
func (connection *Connection) effectiveConfig() Config {
	config := connection.config

	if override := connection.key.server.override; override != nil {
		config.Settings = override
	}
	return config
}

func (connection *Connection) configure(settings map[string]any) {
	connection.process.send("workspace/didChangeConfiguration", func() any {
		return map[string]any{"settings": settings}
	})
}

// update 命令、参数和初始化选项只在启动时生效。
func (connection *Connection) update(config Config) {
	old := connection.config
	connection.config = config

	if old.Command != config.Command || !slices.Equal(old.Arguments, config.Arguments) ||
		!reflect.DeepEqual(old.InitializationOptions, config.InitializationOptions) {
		connection.name = filepath.Base(config.Command)
		connection.crashes = nil
		connection.start()
		return
	}
	proc := connection.process

	if proc == nil {
		return
	}
	effective := connection.effectiveConfig()
	previous := proc.settings.Swap(&effective)

	if !proc.isReady {
		return
	}
	connection.syncTrace(old.Trace)

	if !reflect.DeepEqual(effective.Settings, previous.Settings) {
		connection.configure(effective.Settings)
		connection.refreshDiagnostics(nil)

		for _, doc := range connection.documents {
			if doc.tokenSource == proc {
				doc.ranges("semanticTokens", proc)
			}
			if doc.foldSource == proc {
				doc.ranges("foldingRange", proc)
			}
		}
	}
	if config.DiagnosticDelay != old.DiagnosticDelay {
		for _, doc := range connection.documents {
			doc.showDiagnostics()
		}
	}
}

// connection 共享待启动、运行中或等待用户重试的连接，不因打开第二个标签重复启动。
func (services *Services) connection(server *Server, owner, path string, config Config) *Connection {
	root := server.Root(path)
	key := connectionKey{server: server, directory: root, isSingleFile: root == ""}

	if key.isSingleFile {
		key.directory = filepath.Dir(path)
	}
	if existing := services.connections[key]; existing != nil {
		existing.update(config)
		return existing
	}
	if services.connections == nil {
		services.connections = make(map[connectionKey]*Connection)
	}
	connection := &Connection{
		services: services, key: key, owner: owner,
		name: filepath.Base(config.Command), config: config,
		documents: make(map[string]*Binding),
	}
	services.connections[key] = connection
	connection.start()
	return connection
}

// Wait 在退出应用时等待已经停止的进程释放管道和系统资源。
func (services *Services) Wait() { services.workers.Wait() }
