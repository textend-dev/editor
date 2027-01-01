package language

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui/editor"
)

func (connection *Connection) supports(feature string) bool {
	proc := connection.process
	return proc != nil && proc.isReady && proc.caps.supports(feature)
}

// providers 按注册顺序筛选已就绪且声明了该能力的服务器。
func (doc *Binding) providers(feature string) []*process {
	var result []*process

	for _, connection := range doc.connections {
		if connection.supports(feature) {
			result = append(result, connection.process)
		}
	}
	return result
}

func (doc *Binding) first(feature string) *process {
	for _, connection := range doc.connections {
		if connection.supports(feature) {
			return connection.process
		}
	}
	return nil
}

// uses 在主线程交付时核对来源。重启会替换进程，移出文档的进程也可能仍在服务其他文档。
func (doc *Binding) uses(source *process) bool {
	for _, connection := range doc.connections {
		if connection.process == source {
			return true
		}
	}
	return false
}

// query 在主线程固定每个请求的来源和文档版本，后台执行后回到主线程应用。
func (doc *Binding) query(feature string, providers []*process, execute func(context.Context, []request) func()) {
	doc.cancelQuery(feature)
	ctx, cancel := context.WithCancel(context.Background())
	doc.pending[feature] = cancel
	snapshot := doc.buffer.Snapshot()
	queries := make([]request, len(providers))

	for index, proc := range providers {
		queries[index] = request{source: proc, sent: proc.sent, uri: doc.uri, snapshot: snapshot}
	}
	go func() {
		apply := execute(ctx, queries)

		if ctx.Err() != nil {
			return
		}

		doc.services.Dispatch(func() {
			if ctx.Err() != nil {
				return
			}
			delete(doc.pending, feature)
			cancel()

			if apply != nil && doc.buffer == doc.state.Buffer && snapshot.Version() == doc.buffer.Version() {
				apply()
			}
		})
	}()
}

// refresh 更新可用能力，保留其他进程尚未交付的结果。
func (doc *Binding) refresh() {
	state := doc.state
	state.OnCompletion, state.OnHover, state.OnDefinition = nil, nil, nil
	state.RenderCompletions = nil

	if doc.first("completion") != nil {
		state.RenderCompletions = doc.renderCompletions

		// MyGo 先请求自动补全，再通知 OnEdit。等本次输入结束，确保 didChange 排在查询之前。
		state.OnCompletion = func(input editor.CompletionRequest) {
			generation := doc.completionGeneration
			doc.services.Dispatch(func() {
				if generation == doc.completionGeneration && doc.off != nil && state.OnCompletion != nil && state.Focused() {
					doc.complete(input)
				}
			})
		}
	}
	if doc.first("hover") != nil {
		state.OnHover = doc.hover
	}
	if doc.first("definition") != nil {
		state.OnDefinition = doc.definition
	}

	doc.refreshRanges(false)
	remaining := slices.DeleteFunc(doc.completions, func(batch completionBatch) bool { return !doc.uses(batch.source) })

	if len(remaining) != len(doc.completions) {
		doc.showCompletions(remaining)
	} else {
		state.Refresh()
	}
}

func (doc *Binding) cancelQuery(feature string) {
	if cancel := doc.pending[feature]; cancel != nil {
		cancel()
		delete(doc.pending, feature)
	}
}

// cancelQueries 编辑或解绑后，基于旧文档快照的请求全部失效。
func (doc *Binding) cancelQueries() {
	for _, cancel := range doc.pending {
		cancel()
	}
	clear(doc.pending)
}

// refreshRanges 编辑后马上回到基础样式，其他服务器的上线和退出只更新发生变化的来源。
func (doc *Binding) refreshRanges(hasEdits bool) {
	if provider := doc.first("semanticTokens"); provider != doc.tokenSource || hasEdits && provider != nil {
		doc.tokenSource = provider

		if doc.state.SemanticTokens != nil {
			doc.state.SemanticTokens = nil
			doc.state.Refresh()
		}
		doc.ranges("semanticTokens", provider)
	}

	if provider := doc.first("foldingRange"); provider != doc.foldSource || hasEdits && provider != nil {
		doc.foldSource = provider
		doc.folding.set(doc.state, nil)
		doc.ranges("foldingRange", provider)
	}
}

// ranges 当前版本尚无结果时，编辑器照常使用基础分词和原生折叠。
func (doc *Binding) ranges(feature string, proc *process) {
	if proc == nil {
		doc.cancelQuery(feature)
		return
	}
	doc.query(feature, []*process{proc}, func(ctx context.Context, queries []request) func() {
		if feature == "semanticTokens" {
			tokens, err := queries[0].tokens(ctx, proc.caps.Semantic.Legend.Types)

			if err != nil {
				return nil
			}
			return func() {
				doc.state.SemanticTokens = tokens
				doc.state.Refresh()
			}
		}
		ranges, err := queries[0].folds(ctx)

		if err != nil {
			return nil
		}
		return func() { doc.folding.set(doc.state, ranges) }
	})
}

// CancelCompletion 在正文失焦时取消排队和在途的补全请求，已显示的菜单由 MyGo 处理。
func (doc *Binding) CancelCompletion() {
	if doc != nil {
		doc.completionGeneration++
		doc.cancelQuery("completion")
	}
}

// complete 并发请求，按注册顺序合并仍在服务当前文档的候选。
func (doc *Binding) complete(input editor.CompletionRequest) {
	if input.Version != doc.buffer.Version() {
		return
	}
	modeID := doc.modeID
	doc.query("completion", doc.providers("completion"), func(ctx context.Context, queries []request) func() {
		results := make([]completionBatch, len(queries))
		var group sync.WaitGroup

		for index, query := range queries {
			group.Go(func() {
				results[index], _ = query.completion(ctx, input, modeID)
			})
		}
		group.Wait()
		return func() {
			if selection := doc.state.Selection(); selection.Head != input.Offset || selection.Anchor != input.Offset {
				return
			}
			var hasSource bool
			batches := slices.DeleteFunc(results, func(batch completionBatch) bool {
				if !doc.uses(batch.source) {
					return true
				}
				hasSource = true
				return len(batch.items) == 0
			})

			if hasSource {
				doc.completionCaret = input.Offset
				doc.showCompletions(batches)
			}
		}
	})
}

// hover 按注册顺序查找第一个有内容的提示。
func (doc *Binding) hover(input editor.HoverRequest) {
	if input.Version != doc.buffer.Version() {
		return
	}
	doc.query("hover", doc.providers("hover"), func(ctx context.Context, queries []request) func() {
		for _, query := range queries {
			start, end, text, err := query.hover(ctx, input.Offset)

			if err == nil && text != "" {
				return func() {
					if doc.uses(query.source) {
						doc.state.ShowHover(start, end, text, nil)
					}
				}
			}
		}
		return nil
	})
}

// definition 只导航至本地文件，交给宿主复用普通打开流程。
func (doc *Binding) definition(offset int) {
	doc.query("definition", doc.providers("definition"), func(ctx context.Context, queries []request) func() {
		for _, query := range queries {
			location, err := query.definition(ctx, offset)

			if err == nil && strings.HasPrefix(location.URI, "file://") {
				return func() {
					if doc.uses(query.source) {
						doc.services.Definition(location)
					}
				}
			}
		}
		return nil
	})
}

// Formatters 返回当前可为整份文档执行格式化的连接。
func (doc *Binding) Formatters() []*Connection {
	if doc == nil || doc.state.ReadOnly {
		return nil
	}
	var servers []*Connection

	for _, connection := range doc.connections {
		if connection.supports("formatting") {
			servers = append(servers, connection)
		}
	}
	return servers
}

// Format 只请求选中的服务器，将全部修改作为一次可撤销的编辑应用。
func (doc *Binding) Format(server *Connection) {
	if !slices.Contains(doc.Formatters(), server) {
		return
	}
	size, insertSpaces := doc.state.TabSize, doc.state.Indent != editor.IndentTabs
	doc.query("formatting", []*process{server.process}, func(ctx context.Context, queries []request) func() {
		edits, err := queries[0].format(ctx, size, insertSpaces)

		if err != nil || len(edits) == 0 {
			return nil
		}
		return func() {
			if !doc.state.ReadOnly && doc.uses(queries[0].source) {
				doc.buffer.Edit(edits...)
				doc.state.Refresh()
			}
		}
	})
}
