package language

import (
	"cmp"
	"context"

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
	start  int
	items  []editor.Completion
}

// showCompletions 只保留本次合入菜单的批次。最后一个来源退出时由 MyGo 收起菜单。
func (doc *Binding) showCompletions(batches []completionBatch) {
	var start int
	var items []editor.Completion

	for index, batch := range batches {
		if index == 0 {
			start, items = batch.start, batch.items
		} else {
			items = append(items, batch.items...)
		}
	}
	doc.state.ShowCompletions(start, items)
	doc.state.Refresh()

	// MyGo 会过滤掉不匹配当前前缀的候选，未显示的列表不能在断连时重新弹出。
	if doc.completionMenu != nil {
		doc.completions = batches
	}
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

// completion 只向 MyGo 提交能用同一段光标前文本替换的候选。需要同时编辑其他位置的候选不能只执行一部分。
func (query request) completion(ctx context.Context, input editor.CompletionRequest) (int, []editor.Completion, error) {
	params := query.at(input.Offset)
	var items completionList

	if err := query.call(ctx, "textDocument/completion", params, &items); err != nil {
		return 0, nil, err
	}
	prefix := params.Position
	prefix.Character -= ui.UTF16Len(input.Prefix)
	start := prefix
	results := make([]editor.Completion, 0, len(items))

	for _, item := range items {
		if item.Label == "" || len(item.AdditionalTextEdits) != 0 {
			continue
		}
		from := prefix
		insert := cmp.Or(item.InsertText, item.Label)

		if edit := item.TextEdit; edit != nil {
			from = edit.Range.Start

			if edit.Range.End != params.Position || edit.NewText == "" ||
				from.Line != params.Position.Line || from.Character > params.Position.Character {
				continue
			}
			insert = edit.NewText
		}
		if len(results) > 0 && from != start {
			continue
		}
		result := editor.Completion{
			Label:         item.Label,
			Kind:          completionKind(item.Kind),
			Detail:        item.Detail,
			FilterText:    item.FilterText,
			Documentation: string(item.Documentation),
			Insert:        insert,
		}

		if item.InsertTextFormat == 2 {
			snippet, err := editor.ParseSnippet(insert)

			if err != nil {
				continue
			}
			result.Snippet = snippet
		}
		start = from
		results = append(results, result)
	}
	if start == prefix {
		return input.Offset - len(input.Prefix), results, nil
	}
	return offsetAt(query.snapshot, start), results, nil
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
