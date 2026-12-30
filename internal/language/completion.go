package language

import (
	"cmp"
	"context"
	"slices"
	"sort"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
)

type completionItem struct {
	Label               string     `json:"label"`
	Detail              string     `json:"detail"`
	Kind                int        `json:"kind"`
	FilterText          string     `json:"filterText"`
	Documentation       markup     `json:"documentation"`
	InsertText          string     `json:"insertText"`
	InsertTextFormat    int        `json:"insertTextFormat"`
	TextEdit            *textEdit  `json:"textEdit"`
	AdditionalTextEdits []textEdit `json:"additionalTextEdits"`
}

type completionBatch struct {
	source *process
	items  []editor.Completion
	ranges map[span]*editor.Range
}

// showCompletions 只在有多个来源时保留重建菜单所需的候选。
func (doc *Binding) showCompletions(batches []completionBatch) {
	var items []editor.Completion

	for index, batch := range batches {
		if index == 0 {
			// 首批可能留有被过滤候选的空位，避免追加后继续引用其他来源已撤回的候选。
			items = slices.Clip(batch.items)
		} else {
			items = append(items, batch.items...)
		}
	}
	doc.state.ShowCompletions(-1, items)
	doc.state.Refresh()

	// MyGo 会过滤掉不匹配当前前缀的候选，未显示的列表不能在断连时重新弹出。
	if doc.completionMenu != nil {
		if len(batches) == 1 {
			batches[0] = completionBatch{source: batches[0].source}
		}
		doc.completions = batches
	}
}

// MyGo 只更新菜单内部的范围副本。撤回某个来源时，其余批次必须使用编辑后的偏移。
func (doc *Binding) moveCompletions(changes []editor.Change) {
	if len(doc.completions) < 2 {
		return
	}
	move := func(offset int, right bool) int {
		i := sort.Search(len(changes), func(i int) bool {
			start := changes[i].OldStart
			return start > offset || !right && start == offset
		})

		if i == 0 {
			return offset
		}
		change := changes[i-1]

		if offset >= change.OldEnd {
			return offset + change.NewEnd - change.OldEnd
		}

		if right {
			return change.NewEnd
		}
		return change.NewStart
	}

	for _, batch := range doc.completions {
		for _, r := range batch.ranges {
			// 光标处的插入归入替换范围，光标后的右边界不吸收边界处的插入。
			r.Start = move(r.Start, false)
			r.End = max(r.Start, move(r.End, r.End <= doc.completionCaret))
		}
	}
	doc.completionCaret = move(doc.completionCaret, true)
}

// renderCompletions 继续输入时 MyGo 会重建候选列表，只有当前菜单关闭时才释放来源。
func (doc *Binding) renderCompletions(panel ui.Element, menu *editor.CompletionMenu) {
	doc.completionMenu = menu
	ui.OnCleanup(func() {
		if doc.completionMenu == menu {
			doc.completionMenu = nil
			doc.completions = nil
		}
	})
	editor.DefaultCompletions(panel, menu)
}

type completionList []completionItem

// UnmarshalJSONFrom 读取普通候选数组或 CompletionList 中的 items。
func (items *completionList) UnmarshalJSONFrom(decoder *jsontext.Decoder) error {
	if decoder.PeekKind() == '{' {
		var list struct {
			Items []completionItem `json:"items"`
		}
		err := json.UnmarshalDecode(decoder, &list)
		*items = list.Items
		return err
	}
	return json.UnmarshalDecode(decoder, (*[]completionItem)(items))
}

// completion 只提交 MyGo 能完整应用的候选。多处编辑不能只执行其中一部分。
func (query request) completion(ctx context.Context, input editor.CompletionRequest, modeID string) (completionBatch, error) {
	batch := completionBatch{source: query.source}
	params := query.at(input.Offset)
	var items completionList

	if err := query.call(ctx, "textDocument/completion", params, &items); err != nil {
		return batch, err
	}
	caret := params.Position
	word := input.Offset - len(input.Prefix)
	offset := editOffsets(query.snapshot)
	batch.items = make([]editor.Completion, 0, len(items))
	batch.ranges = make(map[span]*editor.Range)
	isJSON := modeID == "json" || modeID == "jsonc"
	var quoted *editor.Range
	rangeFor := func(r span) *editor.Range {
		if cached := batch.ranges[r]; cached != nil {
			return cached
		}
		target := &editor.Range{Start: offset(r.Start), End: offset(r.End)}
		batch.ranges[r] = target

		// 输入中的转义可能尚未写完，只校验候选的 JSON 语法。
		if isJSON && target.Start < input.Offset && input.Offset < target.End &&
			hasDoubleQuotes(query.snapshot.Slice(target.Start, target.End)) {
			quoted = target
		}
		return target
	}

	for _, item := range items {
		if item.Label == "" || len(item.AdditionalTextEdits) != 0 {
			continue
		}
		result := editor.Completion{
			Label:         item.Label,
			Kind:          completionKind(item.Kind),
			Detail:        item.Detail,
			FilterText:    item.FilterText,
			Documentation: string(item.Documentation),
		}

		if edit := item.TextEdit; edit != nil {
			r := edit.Range

			if edit.NewText == "" || r.Start.Line != caret.Line || r.End.Line != caret.Line ||
				r.Start.Character > caret.Character || r.End.Character < caret.Character {
				continue
			}
			result.Insert = edit.NewText
			result.Range = rangeFor(r)

			// MyGo 用整个词筛选，补齐该候选保留的词首，不改变实际插入内容。
			if start := result.Range.Start; start > word {
				result.FilterText = input.Prefix[:start-word] + cmp.Or(item.FilterText, item.Label)
			}
		} else {
			result.Insert = cmp.Or(item.InsertText, item.Label)
		}

		if item.InsertTextFormat == 2 {
			snippet, err := editor.ParseSnippet(result.Insert)

			if err != nil {
				continue
			}
			result.Snippet = snippet
		}

		// 同一范围也可能用于插入整个属性。只补全字符串时保留引号，让 MyGo 停在闭引号前。
		if quoted != nil && result.Range == quoted {
			if text, ok := stringContent(result); ok {
				r := item.TextEdit.Range
				r.Start.Character++
				r.End.Character--
				result.Range = rangeFor(r)
				result.Insert, result.Snippet = text, nil

				// 空 Insert 会使用 Label，清空内容需提交空片段。
				if text == "" {
					result.Snippet = &editor.Snippet{}
				}
			}
		}
		batch.items = append(batch.items, result)
	}
	return batch, nil
}

func hasDoubleQuotes(text string) bool {
	return len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"'
}

// 片段里的转义由 MyGo 解析，保留服务器指定的停靠点。
func stringContent(item editor.Completion) (string, bool) {
	text := item.Insert

	if item.Snippet != nil {
		for i := 0; i < len(text); i++ {
			switch text[i] {
			case '$':
				return "", false
			case '\\':
				i++
			}
		}
		text = item.Snippet.Text()
	}

	if !hasDoubleQuotes(text) || !jsontext.Value(text).IsValid() {
		return "", false
	}
	return text[1 : len(text)-1], true
}

// completionKind 将 LSP 的 CompletionItemKind 归入 MyGo 支持的候选类型。
func completionKind(kind int) editor.CompletionKind {
	switch kind {
	case 2:
		return editor.CompletionMethod
	case 3, 4:
		return editor.CompletionFunction
	case 5, 10, 23:
		return editor.CompletionField
	case 6:
		return editor.CompletionVariable
	case 7, 8, 13, 22, 25:
		return editor.CompletionType
	case 9:
		return editor.CompletionModule
	case 12, 20, 21:
		return editor.CompletionConstant
	case 14:
		return editor.CompletionKeyword
	case 15:
		return editor.CompletionSnippet
	default:
		return editor.CompletionText
	}
}
