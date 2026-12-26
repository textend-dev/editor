package language

import (
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/ui/editor"
	"github.com/go-json-experiment/json"
)

// Binding 随文档保留，控件卸载后仍同步后台标签的内容。
type Binding struct {
	services                *Services
	state                   *editor.State
	buffer                  *editor.Buffer
	uri                     string
	modeID                  string
	connections             []*Connection
	off                     func()
	pending                 map[string]context.CancelFunc
	completions             []completionBatch
	completionMenu          *editor.CompletionMenu
	reports                 map[*Connection][]editor.Diagnostic
	edited                  time.Time
	showLater               *time.Timer
	folding                 folding
	tokenSource, foldSource *process
}

// Bind 只关联当前模式的已配置服务器。路径或模式改变时，先找出可继续使用的进程再切换订阅。
func (services *Services) Bind(doc *Binding, state *editor.State, path, owner string, mode Mode, servers []*Server, config func(string) Config) *Binding {
	var connections []*Connection

	if path != "" {
		for _, server := range servers {
			if !slices.Contains(server.Languages, mode.ID) {
				continue
			}
			options := config(server.Section)

			if options.Command != "" {
				connections = append(connections, services.connection(server, owner, path, options))
			}
		}
	}

	if len(connections) == 0 {
		doc.Close()
		return nil
	}
	uri := fileURI(path)

	// 同一 ID 重载后规则实例会变，切换折叠来源则仍使用原注册实例。
	if doc != nil && doc.buffer == state.Buffer && doc.uri == uri && doc.modeID == mode.ID && doc.Language() == mode.Language {
		if !slices.Equal(doc.connections, connections) {
			for _, connection := range doc.connections {
				if !slices.Contains(connections, connection) {
					doc.leave(connection, false)
				}
			}
			doc.attach(connections)
			doc.showDiagnostics()
		}
		return doc
	}

	if doc != nil {
		doc.detach(connections)
	}
	doc = &Binding{
		services: services, state: state, buffer: state.Buffer, uri: uri, modeID: mode.ID,
		pending: make(map[string]context.CancelFunc), reports: make(map[*Connection][]editor.Diagnostic),
	}
	doc.off = state.Buffer.OnEdit(doc.changed)
	doc.attach(connections)
	return doc
}

// attach 保留仍在使用的连接和结果，只向新增的服务器发送打开通知。
func (doc *Binding) attach(connections []*Connection) {
	doc.connections = connections

	for _, connection := range connections {
		if connection.documents[doc.uri] != doc {
			connection.documents[doc.uri] = doc
			doc.open(connection)
		}
	}
	doc.refresh()
}

// Connections 保留注册顺序，包括正在启动和可手动重试的连接。
func (doc *Binding) Connections() []*Connection {
	if doc == nil {
		return nil
	}
	return doc.connections
}

// Language 返回原始模式，屏蔽折叠来源切换对语言选择菜单的影响。
func (doc *Binding) Language() *editor.Language { return doc.folding.language(doc.state) }

// Close 取消订阅。没有语言服务的文档不需要清理。
func (doc *Binding) Close() {
	if doc != nil && doc.off != nil {
		doc.detach(nil)
	}
}

// detach 只在最后一份文档离开时停止服务器。
func (doc *Binding) detach(keepAlive []*Connection) {
	doc.off()
	doc.off = nil
	doc.cancelQueries()

	for _, connection := range doc.connections {
		doc.leave(connection, slices.Contains(keepAlive, connection))
	}
	doc.connections = nil
	clear(doc.reports)
	doc.showDiagnostics()
	doc.refresh()
	doc.folding.close(doc.state)
}

// leave 切换路径或模式时，可以继续复用同一项目的连接。
func (doc *Binding) leave(connection *Connection, isRetained bool) {
	delete(connection.documents, doc.uri)
	delete(doc.reports, connection)
	proc := connection.process

	if proc != nil && proc.isReady && proc.sync.OpenClose {
		proc.send("textDocument/didClose", func() any { return documentParams{TextDocument: identifier{URI: doc.uri}} })
	}
	if len(connection.documents) == 0 && !isRetained {
		delete(doc.services.connections, connection.key)

		if proc != nil {
			connection.process = nil
			proc.cancel()
		}
	}
}

// open 只向已初始化且要求接收正文的服务器发送当前快照。
func (doc *Binding) open(connection *Connection) {
	proc := connection.process

	if proc == nil || !proc.isReady || !proc.sync.OpenClose {
		return
	}
	snapshot := doc.buffer.Snapshot()
	proc.send("textDocument/didOpen", func() any {
		return map[string]any{"textDocument": map[string]any{"uri": doc.uri, "languageId": doc.modeID,
			"version": snapshot.Version(), "text": snapshot.String()}}
	})
}

// changed 同一批编辑按旧文档的偏移倒序发送，避免前一次替换改变后续位置。
func (doc *Binding) changed(old, current editor.Snapshot, changes []editor.Change) {
	doc.folding.edit(old, current, changes)
	doc.edited = time.Now()

	for _, connection := range doc.connections {
		proc := connection.process

		if proc == nil || !proc.isReady || proc.sync.Change == 0 {
			continue
		}
		proc.send("textDocument/didChange", func() any {
			var edits []map[string]any

			if proc.sync.Change == 2 {
				for _, change := range slices.Backward(changes) {
					edits = append(edits, map[string]any{
						"range": span{Start: positionAt(old, change.OldStart), End: positionAt(old, change.OldEnd)},
						"text":  current.Slice(change.NewStart, change.NewEnd),
					})
				}
			} else {
				edits = []map[string]any{{"text": current.String()}}
			}
			return map[string]any{"textDocument": map[string]any{"uri": doc.uri, "version": current.Version()}, "contentChanges": edits}
		})
	}
	if len(doc.reports) > 0 {
		clear(doc.reports)
		doc.showDiagnostics()
	}
	doc.cancelQueries()
	doc.refreshRanges(true)
}

// Saved 使用实际写入磁盘的快照，保存期间继续输入的内容仍由 didChange 同步。
func (doc *Binding) Saved(snapshot editor.Snapshot) {
	for _, connection := range doc.Connections() {
		proc := connection.process

		if proc == nil || !proc.isReady || !offered(proc.sync.Save) {
			continue
		}
		proc.send("textDocument/didSave", func() any {
			params := map[string]any{"textDocument": identifier{URI: doc.uri}}
			var options struct {
				IncludeText bool `json:"includeText"`
			}

			if proc.sync.Save.Kind() == '{' && json.Unmarshal(proc.sync.Save, &options) == nil && options.IncludeText {
				params["text"] = snapshot.String()
			}
			return params
		})
	}
}

type publication struct {
	URI     string       `json:"uri"`
	Version *uint64      `json:"version"`
	Items   []diagnostic `json:"diagnostics"`
}

// publish 空报告只清空发送者的诊断。旧版本报告直接丢弃。
func (connection *Connection) publish(report publication) {
	doc := connection.documents[report.URI]

	if doc == nil || !connection.key.server.Supports("diagnostics") {
		return
	}
	snapshot := doc.buffer.Snapshot()

	if report.Version != nil && *report.Version != snapshot.Version() {
		return
	}
	doc.reports[connection] = diagnostics(snapshot, report.Items, connection.name)
	doc.showDiagnostics()
}

// clearDiagnostics 断连时保留其他服务器的结果。
func (doc *Binding) clearDiagnostics(connection *Connection) {
	delete(doc.reports, connection)
	doc.showDiagnostics()
}

// showDiagnostics 按各服务器的延迟显示诊断，只为最早到期的一批设置定时器。
func (doc *Binding) showDiagnostics() {
	if doc.showLater != nil {
		doc.showLater.Stop()
		doc.showLater = nil
	}
	var visible []editor.Diagnostic
	var next time.Duration

	for _, connection := range doc.connections {
		options := connection.config.Diagnostics
		items := doc.reports[connection]

		if len(items) == 0 || options.Enabled != nil && !*options.Enabled {
			continue
		}
		remaining := time.Duration(options.Delay)*time.Millisecond - time.Since(doc.edited)

		if remaining > 0 {
			if next == 0 || remaining < next {
				next = remaining
			}
			continue
		}
		visible = append(visible, items...)
	}
	doc.state.SetDiagnostics(doc.buffer.Version(), visible)

	if next > 0 {
		doc.showLater = time.AfterFunc(next, func() {
			doc.services.Dispatch(func() {
				if doc.off != nil {
					doc.showDiagnostics()
				}
			})
		})
	}
}
