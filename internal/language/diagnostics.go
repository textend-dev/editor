package language

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo/ui/editor"
	"github.com/go-json-experiment/json"
	"go.lsp.dev/jsonrpc2"
)

// diagnosticReport 同一连接可能同时推送和拉取诊断，空报告只替换对应来源。
type diagnosticReport struct {
	published, pulled []editor.Diagnostic
	resultID          string
	cancel            context.CancelFunc
	nextPull          time.Time
	isPending         bool
}

func (doc *Binding) report(connection *Connection) *diagnosticReport {
	report := doc.reports[connection]

	if report == nil {
		report = &diagnosticReport{}
		doc.reports[connection] = report
	}
	return report
}

func (doc *Binding) removeDiagnostics(connection *Connection) {
	if report := doc.reports[connection]; report != nil && report.cancel != nil {
		report.cancel()
	}
	delete(doc.reports, connection)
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
	doc.report(connection).published = diagnostics(snapshot, report.Items, connection.name)
	doc.showDiagnostics()
}

// 仅限制同一连接对其他可见文档的拉取频率。
const crossFileInterval = 100 * time.Millisecond

// refreshDiagnostics 传入发生变化的文档，nil 表示刷新整条连接。
func (connection *Connection) refreshDiagnostics(changed *Binding) {
	proc := connection.process

	if proc == nil || !proc.isReady || proc.caps.Diagnostic == nil || !connection.key.server.Supports("diagnostics") {
		return
	}
	if changed != nil {
		// 已关闭的文档只影响仍在使用它的其他文档。
		if connection.documents[changed.uri] == changed {
			changed.scheduleDiagnostics(connection, 0)
		}
		if !proc.caps.Diagnostic.InterFileDependencies {
			return
		}
	}

	for _, doc := range connection.documents {
		if changed == nil {
			doc.scheduleDiagnostics(connection, 0)
		} else if doc != changed {
			doc.scheduleCrossFileDiagnostics(connection)
		}
	}
}

// 计时期间的改动由到期时的最新快照吸收。在途请求先交付，再补拉一次。
func (doc *Binding) scheduleCrossFileDiagnostics(connection *Connection) {
	report := doc.report(connection)

	if report.cancel != nil {
		report.isPending = true
		return
	}
	doc.scheduleDiagnostics(connection, time.Until(report.nextPull))
}

func (doc *Binding) scheduleDiagnostics(connection *Connection, delay time.Duration) {
	report := doc.report(connection)

	if report.cancel != nil {
		report.cancel()
		report.cancel = nil
	}
	visible := doc.services.IsVisible
	report.isPending = !connection.diagnosticsEnabled() || visible != nil && !visible(doc.state)

	if report.isPending {
		return
	}
	ctx, cancel := context.WithCancel(connection.process.ctx)

	if delay > 0 {
		timer := time.AfterFunc(delay, func() {
			doc.services.Dispatch(func() {
				if ctx.Err() == nil {
					doc.scheduleDiagnostics(connection, 0)
				}
			})
		})
		report.cancel = func() {
			timer.Stop()
			cancel()
		}
		return
	}
	report.cancel = cancel
	report.nextPull = time.Now().Add(crossFileInterval)
	doc.pullDiagnostics(ctx, connection, report)
}

// ResumeDiagnostics 只补拉后台期间失效的报告。重挂未变的分屏不会重复查询。
func (doc *Binding) ResumeDiagnostics() {
	if doc == nil {
		return
	}

	for connection, report := range doc.reports {
		if report.isPending && report.cancel == nil {
			doc.scheduleDiagnostics(connection, 0)
		}
	}
}

func (connection *Connection) diagnosticsEnabled() bool {
	enabled := connection.config.Diagnostics.Enabled
	return enabled == nil || *enabled
}

type diagnosticParams struct {
	TextDocument     identifier `json:"textDocument"`
	Identifier       string     `json:"identifier,omitzero"`
	PreviousResultID string     `json:"previousResultId,omitzero"`
}

type diagnosticResult struct {
	Kind     string       `json:"kind"`
	ResultID string       `json:"resultId"`
	Items    []diagnostic `json:"items"`
}

func (doc *Binding) pullDiagnostics(ctx context.Context, connection *Connection, report *diagnosticReport) {
	proc := connection.process
	query := request{source: proc, sent: proc.sent, uri: doc.uri, snapshot: doc.buffer.Snapshot()}
	params := diagnosticParams{identifier{URI: doc.uri}, proc.caps.Diagnostic.Identifier, report.resultID}
	cancel := report.cancel

	go func() {
		var result diagnosticResult
		err := query.call(ctx, "textDocument/diagnostic", params, &result)

		if ctx.Err() != nil {
			return
		}
		doc.services.Dispatch(func() {
			defer cancel()

			if ctx.Err() != nil || doc.buffer != doc.state.Buffer || query.snapshot.Version() != doc.buffer.Version() {
				return
			}
			report.cancel = nil

			if err == nil {
				report.resultID = result.ResultID

				if result.Kind == "full" {
					report.pulled = diagnostics(query.snapshot, result.Items, connection.name)
					doc.showDiagnostics()
				}
			}

			if report.isPending {
				doc.scheduleCrossFileDiagnostics(connection)
			} else if err != nil && retryDiagnostics(err) {
				doc.scheduleDiagnostics(connection, 200*time.Millisecond)
			}
		})
	}()
}

// LSP ServerCancelled 默认请求客户端稍后重试。
func retryDiagnostics(err error) bool {
	rpc, ok := errors.AsType[*jsonrpc2.Error](err)

	if !ok || rpc.Code != -32802 {
		return false
	}
	data := struct {
		Retry bool `json:"retriggerRequest"`
	}{true}
	return len(rpc.Data) == 0 || json.Unmarshal(rpc.Data, &data) == nil && data.Retry
}

// showDiagnostics 显示延迟从最后一次编辑算起，只为最早到期的一批设置定时器。
func (doc *Binding) showDiagnostics() {
	if doc.showLater != nil {
		doc.showLater.Stop()
		doc.showLater = nil
	}
	var visible []editor.Diagnostic
	var next time.Time
	now := time.Now()

	for _, connection := range doc.connections {
		report := doc.reports[connection]

		if report == nil || !connection.diagnosticsEnabled() || len(report.published)+len(report.pulled) == 0 {
			continue
		}
		at := doc.edited.Add(time.Duration(connection.config.Diagnostics.Delay) * time.Millisecond)

		if at.After(now) {
			if next.IsZero() || at.Before(next) {
				next = at
			}
			continue
		}
		visible = append(visible, report.published...)
		visible = append(visible, report.pulled...)
	}
	doc.state.SetDiagnostics(doc.buffer.Version(), visible)

	if !next.IsZero() {
		doc.showLater = time.AfterFunc(time.Until(next), func() {
			doc.services.Dispatch(func() {
				if doc.off != nil {
					doc.showDiagnostics()
				}
			})
		})
	}
}
