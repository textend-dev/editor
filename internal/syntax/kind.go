// Package syntax 定义语言规则和主题样式共用的语法类别名。
package syntax

import (
	"fmt"

	"github.com/egoist/mygo/ui/editor"
)

// ParseKind 将扩展使用的类别名转换为 MyGo 的标记类型。
func ParseKind(name string) (editor.TokenKind, error) {
	kind, ok := tokenKinds[name]

	if !ok {
		return 0, fmt.Errorf("unknown syntax kind %q", name)
	}
	return kind, nil
}

var tokenKinds = map[string]editor.TokenKind{
	"text": editor.TokenText, "keyword": editor.TokenKeyword, "type": editor.TokenType,
	"function": editor.TokenFunction, "variable": editor.TokenVariable, "property": editor.TokenProperty,
	"constant": editor.TokenConstant, "number": editor.TokenNumber, "string": editor.TokenString,
	"escape": editor.TokenEscape, "regexp": editor.TokenRegexp, "comment": editor.TokenComment,
	"operator": editor.TokenOperator, "punctuation": editor.TokenPunctuation, "tag": editor.TokenTag,
	"attribute": editor.TokenAttribute, "meta": editor.TokenMeta, "heading": editor.TokenHeading,
	"emphasis": editor.TokenEmphasis, "strong": editor.TokenStrong, "link": editor.TokenLink,
	"code": editor.TokenCode, "inserted": editor.TokenInserted, "deleted": editor.TokenDeleted,
	"invalid": editor.TokenInvalid,
}
