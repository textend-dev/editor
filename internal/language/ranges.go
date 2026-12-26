package language

import (
	"context"
	"maps"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

type documentParams struct {
	TextDocument identifier `json:"textDocument"`
}

// 只声明能映射到主题现有样式的类型。返回数据中的序号由各服务器的图例决定。
var semanticKinds = map[string]editor.TokenKind{
	"namespace":     editor.TokenType,
	"type":          editor.TokenType,
	"class":         editor.TokenType,
	"enum":          editor.TokenType,
	"interface":     editor.TokenType,
	"struct":        editor.TokenType,
	"typeParameter": editor.TokenType,
	"parameter":     editor.TokenVariable,
	"variable":      editor.TokenVariable,
	"property":      editor.TokenProperty,
	"enumMember":    editor.TokenConstant,
	"event":         editor.TokenProperty,
	"function":      editor.TokenFunction,
	"method":        editor.TokenFunction,
	"macro":         editor.TokenMeta,
	"keyword":       editor.TokenKeyword,
	"modifier":      editor.TokenKeyword,
	"comment":       editor.TokenComment,
	"string":        editor.TokenString,
	"number":        editor.TokenNumber,
	"regexp":        editor.TokenRegexp,
	"operator":      editor.TokenOperator,
	"decorator":     editor.TokenAttribute,
}

var tokenTypes = slices.Sorted(maps.Keys(semanticKinds))

// tokens 按相邻标记的起点增量前进，同一行不重复从行首换算。未知类型也要参与后一个位置的计算。
func (query request) tokens(ctx context.Context, legend []string) ([]editor.SemanticToken, error) {
	params := documentParams{TextDocument: identifier{URI: query.uri}}
	var result struct {
		Data []uint32 `json:"data"`
	}

	if err := query.call(ctx, "textDocument/semanticTokens/full", params, &result); err != nil {
		return nil, err
	}
	tokens := make([]editor.SemanticToken, 0, len(result.Data)/5)
	var line, start int
	var remaining string

	for index := 0; index+5 <= len(result.Data); index += 5 {
		data := result.Data[index : index+5]

		if index == 0 || data[0] != 0 {
			line += int(data[0])

			if line >= query.snapshot.LineCount() {
				break
			}
			start = query.snapshot.LineStart(line)
			remaining = query.snapshot.Line(line)
		}
		advance := ui.UTF16ByteOffset(remaining, int(data[1]))
		start += advance
		remaining = remaining[advance:]

		if int(data[3]) >= len(legend) {
			continue
		}
		kind, ok := semanticKinds[legend[data[3]]]

		if ok {
			end := start + ui.UTF16ByteOffset(remaining, int(data[2]))

			if end > start {
				tokens = append(tokens, editor.SemanticToken{Start: start, End: end, Kind: kind})
			}
		}
	}
	return tokens, nil
}

// folds 与 MyGo 一样使用包含末行的范围。同一行只能显示一个折叠箭头，保留最外层。
func (query request) folds(ctx context.Context) (map[int]int, error) {
	params := documentParams{TextDocument: identifier{URI: query.uri}}
	var ranges []struct {
		Start int `json:"startLine"`
		End   int `json:"endLine"`
	}

	if err := query.call(ctx, "textDocument/foldingRange", params, &ranges); err != nil {
		return nil, err
	}
	folds := make(map[int]int, len(ranges))

	for _, fold := range ranges {
		if fold.Start >= 0 && fold.End > fold.Start && fold.End < query.snapshot.LineCount() {
			folds[fold.Start] = max(folds[fold.Start], fold.End)
		}
	}
	return folds, nil
}
