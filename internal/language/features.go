package language

import (
	"cmp"
	"context"
	"strings"

	"github.com/egoist/mygo/ui/editor"
	"github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
)

// request 绑定已同步给这条连接的文档快照。响应中的位置只能用该快照换算。
type request struct {
	source   *process
	sent     <-chan struct{}
	uri      string
	snapshot editor.Snapshot
}

type positionParams struct {
	TextDocument identifier `json:"textDocument"`
	Position     position   `json:"position"`
}

// at 生成补全、悬停和定义跳转共用的位置参数。
func (query request) at(offset int) positionParams {
	return positionParams{TextDocument: identifier{URI: query.uri}, Position: positionAt(query.snapshot, offset)}
}

type markup string

// UnmarshalJSONFrom 将文档字符串、标记对象和悬停段落转成 MyGo 可直接显示的文本。
func (text *markup) UnmarshalJSONFrom(decoder *jsontext.Decoder) error {
	switch decoder.PeekKind() {
	case '{':
		var content struct {
			Value string `json:"value"`
		}
		err := json.UnmarshalDecode(decoder, &content)
		*text = markup(content.Value)
		return err
	case '[':
		var blocks []markup

		if err := json.UnmarshalDecode(decoder, &blocks); err != nil {
			return err
		}
		lines := make([]string, 0, len(blocks))

		for _, block := range blocks {
			if block != "" {
				lines = append(lines, string(block))
			}
		}
		*text = markup(strings.Join(lines, "\n\n"))
		return nil
	default:
		return json.UnmarshalDecode(decoder, (*string)(text))
	}
}

// hover 没有返回范围时，将提示锚定在请求位置。
func (query request) hover(ctx context.Context, offset int) (start, end int, text string, err error) {
	var result struct {
		Contents markup `json:"contents"`
		Range    *span  `json:"range"`
	}
	err = query.call(ctx, "textDocument/hover", query.at(offset), &result)

	if err != nil || result.Range == nil {
		return offset, offset, string(result.Contents), err
	}
	return offsetAt(query.snapshot, result.Range.Start), offsetAt(query.snapshot, result.Range.End), string(result.Contents), nil
}

type definitionTarget struct {
	URI                  string `json:"uri"`
	Range                span   `json:"range"`
	TargetURI            string `json:"targetUri"`
	TargetSelectionRange span   `json:"targetSelectionRange"`
}

type definitions []definitionTarget

// UnmarshalJSONFrom 读取协议允许的单个位置、位置数组和定义链接数组。
func (targets *definitions) UnmarshalJSONFrom(decoder *jsontext.Decoder) error {
	if decoder.PeekKind() == '{' {
		var target definitionTarget
		err := json.UnmarshalDecode(decoder, &target)
		*targets = []definitionTarget{target}
		return err
	}
	return json.UnmarshalDecode(decoder, (*[]definitionTarget)(targets))
}

// definition 取第一个目标。链接使用标识符的选区起点，避免跳到整个声明的开头。
func (query request) definition(ctx context.Context, offset int) (Location, error) {
	var targets definitions

	if err := query.call(ctx, "textDocument/definition", query.at(offset), &targets); err != nil {
		return Location{}, err
	}

	for _, target := range targets {
		uri, point := target.URI, target.Range.Start

		if target.TargetURI != "" {
			uri, point = target.TargetURI, target.TargetSelectionRange.Start
		}
		if uri != "" {
			return Location{URI: uri, Line: point.Line, Character: point.Character}, nil
		}
	}
	return Location{}, nil
}

type textEdit struct {
	Range   span   `json:"range"`
	NewText string `json:"newText"`
}

// format 让全部修改引用同一份原文，由编辑器一次应用并记为一次撤销。
func (query request) format(ctx context.Context, tabSize int, insertSpaces bool) ([]editor.Edit, error) {
	var params struct {
		TextDocument identifier `json:"textDocument"`
		Options      struct {
			TabSize      int  `json:"tabSize"`
			InsertSpaces bool `json:"insertSpaces"`
		} `json:"options"`
	}
	params.TextDocument.URI = query.uri
	params.Options.TabSize = tabSize
	params.Options.InsertSpaces = insertSpaces
	var changes []textEdit

	if err := query.call(ctx, "textDocument/formatting", params, &changes); err != nil {
		return nil, err
	}
	offset := editOffsets(query.snapshot)
	edits := make([]editor.Edit, len(changes))

	for index, change := range changes {
		edits[index] = editor.Edit{
			Start: offset(change.Range.Start),
			End:   offset(change.Range.End),
			Text:  change.NewText,
		}
	}
	return edits, nil
}

type diagnostic struct {
	Range    span   `json:"range"`
	Severity int    `json:"severity"`
	Message  string `json:"message"`
	Source   string `json:"source"`
}

// diagnostics 保留服务器给出的诊断来源，未提供时使用连接的名称。
func diagnostics(snapshot editor.Snapshot, items []diagnostic, source string) []editor.Diagnostic {
	problems := make([]editor.Diagnostic, len(items))

	for index, item := range items {
		severity := editor.SeverityError

		if item.Severity >= 1 && item.Severity <= 4 {
			severity = editor.Severity(item.Severity - 1)
		}
		problems[index] = editor.Diagnostic{
			Start:    offsetAt(snapshot, item.Range.Start),
			End:      offsetAt(snapshot, item.Range.End),
			Message:  item.Message,
			Source:   cmp.Or(item.Source, source),
			Severity: severity,
		}
	}
	return problems
}
