// Package language 管理扩展注册的文档语言模式、语法规则与语言服务连接。
package language

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"reflect"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/syntax"
)

// grammar 只接收规则。名称和文件匹配由扩展入口注册，配色由主题提供。
type grammar struct {
	editor.LexerRules
	Extends        string
	Brackets       []editor.BracketPair
	AutoClose      []editor.BracketPair
	IncreaseIndent *regexp.Regexp
	DecreaseIndent *regexp.Regexp
	Imports        *regexp.Regexp
	IndentScopes   bool
	WordChars      string
}

// Load 从扩展根目录读取指定的语言规则。每次加载独立解析整条继承链。
func Load(root fs.FS, filename string) (*editor.Language, error) {
	if !fs.ValidPath(filename) || path.Ext(filename) != ".json" || strings.ContainsAny(filename, "\\:") {
		return nil, fmt.Errorf("%q: expected a JSON file inside the extension", filename)
	}
	var rules grammar
	tokenizer, err := rules.load(root, filename, make(map[string]bool))

	if err != nil {
		return nil, err
	}
	mode := &editor.Language{
		Tokenizer:      tokenizer,
		Brackets:       rules.Brackets,
		AutoClose:      rules.AutoClose,
		IncreaseIndent: rules.IncreaseIndent,
		DecreaseIndent: rules.DecreaseIndent,
		Imports:        rules.Imports,
		IndentScopes:   rules.IndentScopes,
		WordChars:      rules.WordChars,
	}

	if len(rules.LineComments) > 0 {
		mode.LineComment = rules.LineComments[0]
	}
	if len(rules.BlockComments) > 0 {
		mode.BlockComment = rules.BlockComments[0]
	}
	if mode.AutoClose == nil {
		mode.AutoClose = mode.Brackets
	}
	return mode, nil
}

// load 按父到子的顺序解码。json/v2 合并词表中的键，替换显式声明的数组和标量。
func (rules *grammar) load(root fs.FS, filename string, seen map[string]bool) (editor.Tokenizer, error) {
	if seen[filename] {
		return nil, fmt.Errorf("%s: cyclic extends", filename)
	}
	seen[filename] = true
	data, err := fs.ReadFile(root, filename)

	if err != nil {
		return nil, err
	}
	parent, err := parentFile(data)

	if err != nil {
		return nil, fmt.Errorf("%s: %w", filename, err)
	}
	if parent != "" {
		if _, err := rules.load(root, path.Join(path.Dir(filename), parent), seen); err != nil {
			return nil, fmt.Errorf("%s: extends: %w", filename, err)
		}
	}
	tokenizer, err := rules.apply(data)

	if err != nil {
		return nil, fmt.Errorf("%s: %w", filename, err)
	}
	return tokenizer, nil
}

// apply 每层都通过 MyGo 校验，避免子文件掩盖父文件中的无效规则。
func (rules *grammar) apply(data []byte) (editor.Tokenizer, error) {
	if err := json.Unmarshal(data, rules, grammarOptions); err != nil {
		return nil, err
	}
	if err := checkPairs(rules.Brackets); err != nil {
		return nil, fmt.Errorf("brackets: %w", err)
	}
	if err := checkPairs(rules.AutoClose); err != nil {
		return nil, fmt.Errorf("autoClose: %w", err)
	}
	return editor.NewLexer(rules.LexerRules)
}

// json/v2 的宽松匹配也接受下划线和任意大小写。由原生字段生成 lowerCamelCase 拼写，避免维护第二份字段表。
var fieldNames = func() map[string]bool {
	names := make(map[string]bool)

	for _, shape := range []reflect.Type{reflect.TypeFor[grammar](), reflect.TypeFor[editor.StringRule](), reflect.TypeFor[editor.BracketPair]()} {
		for _, field := range reflect.VisibleFields(shape) {
			if field.IsExported() && !field.Anonymous {
				names[strings.ToLower(field.Name[:1])+field.Name[1:]] = true
			}
		}
	}
	return names
}()

// parentFile 在合并前检查字段名并找出顶层 extends，避免字段顺序影响继承。
func parentFile(data []byte) (string, error) {
	decoder := jsontext.NewDecoder(bytes.NewReader(data))

	if decoder.PeekKind() != '{' {
		return "", errors.New("expected a grammar object")
	}
	var parent string

	for {
		token, err := decoder.ReadToken()

		if err != nil {
			return "", err
		}
		if token.Kind() == 'n' {
			return "", fmt.Errorf("%s cannot be null", decoder.StackPointer())
		}
		depth := decoder.StackDepth()

		if depth == 0 {
			return parent, nil
		}
		// 第二层的对象只有 words，键是语言中的单词，可保留任意拼写。
		if token.Kind() != '"' || depth == 2 {
			continue
		}
		container, count := decoder.StackIndex(depth)

		if container != '{' || count%2 == 0 {
			continue
		}
		key := token.String()

		if !fieldNames[key] {
			return "", fmt.Errorf("unknown grammar field %q", key)
		}
		if depth != 1 || key != "extends" {
			continue
		}
		if err := json.UnmarshalDecode(decoder, &parent); err != nil {
			return "", err
		}
		name, isRelative := strings.CutPrefix(parent, "./")

		if !isRelative || strings.ContainsAny(name, "/\\:") || path.Ext(name) != ".json" {
			return "", fmt.Errorf("extends %q must reference a JSON file in the same directory", parent)
		}
	}
}

// checkPairs 检查由编辑器使用、未经过 NewLexer 的括号规则。
func checkPairs(pairs []editor.BracketPair) error {
	for index, pair := range pairs {
		if pair.Open == "" || pair.Close == "" {
			return fmt.Errorf("pair %d requires open and close", index)
		}
	}
	return nil
}

var grammarOptions = json.JoinOptions(
	json.MatchCaseInsensitiveNames(true),
	json.RejectUnknownMembers(true),
	json.WithUnmarshalers(json.JoinUnmarshalers(
		json.UnmarshalFunc(decodeKind),
		json.UnmarshalFunc(decodeCharacter),
	)),
)

// decodeKind 将词表、字符串和自动闭合规则中的类别名转换成 MyGo 标记。
func decodeKind(data []byte, kind *editor.TokenKind) error {
	var name string

	if err := json.Unmarshal(data, &name); err != nil {
		return err
	}
	value, err := syntax.ParseKind(name)

	if err != nil {
		return err
	}
	*kind = value
	return nil
}

// decodeCharacter 让 escape 和 decorator 直接使用单个 ASCII 字符。
func decodeCharacter(data []byte, character *byte) error {
	var value string

	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if len(value) != 1 || value[0] >= utf8.RuneSelf {
		return errors.New("expected a single ASCII character")
	}
	*character = value[0]
	return nil
}
