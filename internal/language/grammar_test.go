package language

import (
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/egoist/mygo/ui/editor"
)

// checkTokens 用实际分词结果检查规则，避免依赖 MyGo 的分词器实现。
func checkTokens(t *testing.T, mode *editor.Language, line string, want ...editor.TokenKind) {
	t.Helper()
	tokens, _ := mode.Tokenizer.Tokenize(line, 0, nil)
	kinds := make([]editor.TokenKind, len(tokens))

	for index, token := range tokens {
		kinds[index] = token.Kind
	}

	if !slices.Equal(kinds, want) {
		t.Errorf("%q: got token kinds %v, want %v", line, kinds, want)
	}
}

// TestLoadGrammar 验证同一份 JSON 同时提供分词规则和编辑规则。
func TestLoadGrammar(t *testing.T) {
	const source = `{
		"words": {"extends":"keyword", "MAX_SIZE":"constant"},
		"lineComments": ["//"],
		"blockComments": [["/*", "*/"]],
		"strings": [{"open": "'", "close": "'", "escape": "\\", "kind": "code"}],
		"decorator": "@",
		"brackets": [{"open": "{", "close": "}"}],
		"autoClose": [{"open": "'", "close": "'", "notIn": ["string", "comment"]}],
		"increaseIndent": "\\{\\s*$",
		"decreaseIndent": "^\\s*\\}",
		"imports": "^import ",
		"wordChars": "$",
		"indentScopes": true
	}`
	root := fstest.MapFS{"languages/sample.json": {Data: []byte(source)}}
	mode, err := Load(root, "languages/sample.json")

	if err != nil {
		t.Fatal(err)
	}
	checkTokens(t, mode, `'a\n'`, editor.TokenCode, editor.TokenEscape, editor.TokenCode)
	checkTokens(t, mode, "@example", editor.TokenMeta)
	checkTokens(t, mode, "extends", editor.TokenKeyword)
	checkTokens(t, mode, "MAX_SIZE", editor.TokenConstant)
	checkTokens(t, mode, "// note", editor.TokenComment)
	checkTokens(t, mode, "/* note */", editor.TokenComment)

	if mode.LineComment != "//" || mode.BlockComment != [2]string{"/*", "*/"} {
		t.Errorf("comment markers: %q, %q", mode.LineComment, mode.BlockComment)
	}
	if len(mode.Brackets) != 1 || mode.Brackets[0].Open != "{" || mode.Brackets[0].Close != "}" {
		t.Errorf("brackets: %+v", mode.Brackets)
	}
	if len(mode.AutoClose) != 1 || !slices.Equal(mode.AutoClose[0].NotIn, []editor.TokenKind{editor.TokenString, editor.TokenComment}) {
		t.Errorf("auto close: %+v", mode.AutoClose)
	}
	if mode.IncreaseIndent == nil || !mode.IncreaseIndent.MatchString("if (ok) {") ||
		mode.DecreaseIndent == nil || !mode.DecreaseIndent.MatchString("  }") {
		t.Errorf("indent rules: %v, %v", mode.IncreaseIndent, mode.DecreaseIndent)
	}
	if !mode.IndentScopes || mode.WordChars != "$" || mode.Imports == nil || !mode.Imports.MatchString("import example") {
		t.Errorf("editing rules: %+v", mode)
	}
}

// TestGrammarInheritance 验证词表逐词覆盖，普通字段整体替换，父文件仍可独立加载。
func TestGrammarInheritance(t *testing.T) {
	root := fstest.MapFS{
		"languages/javascript.json": {Data: []byte(`{
			"words": {"void": "keyword", "true": "constant"},
			"calls": true, "lineComments": ["//"]
		}`)},
		"languages/typescript.json": {Data: []byte(`{
			"words": {"void": "type", "interface": "keyword"},
			"extends": "./javascript.json"
		}`)},
		"languages/tsx.json": {Data: []byte(`{
			"extends": "./typescript.json", "words": {}, "calls": false, "lineComments": []
		}`)},
	}
	tsx, err := Load(root, "languages/tsx.json")

	if err != nil {
		t.Fatal(err)
	}
	checkTokens(t, tsx, "void", editor.TokenType)
	checkTokens(t, tsx, "true", editor.TokenConstant)
	checkTokens(t, tsx, "interface", editor.TokenKeyword)
	checkTokens(t, tsx, "render(", editor.TokenVariable, editor.TokenPunctuation)
	javascript, err := Load(root, "languages/javascript.json")

	if err != nil {
		t.Fatal(err)
	}
	checkTokens(t, javascript, "void", editor.TokenKeyword)
	checkTokens(t, javascript, "interface", editor.TokenVariable)
	checkTokens(t, javascript, "render(", editor.TokenFunction, editor.TokenPunctuation)

	if tsx.LineComment != "" || javascript.LineComment != "//" {
		t.Errorf("inherited line comments: TSX %q, JavaScript %q", tsx.LineComment, javascript.LineComment)
	}
}

// TestPairOverrides 区分未指定、显式替换与清空，防止继承数组时残留上一级的属性。
func TestPairOverrides(t *testing.T) {
	root := fstest.MapFS{
		"languages/base.json": {Data: []byte(`{
			"brackets": [{"open":"(", "close":")"}],
			"strings": [{"open":"'", "close":"'", "kind":"code"}]
		}`)},
		"languages/child.json": {Data: []byte(`{
			"extends":"./base.json", "autoClose":[],
			"strings": [{"open":"'", "close":"'"}]
		}`)},
	}
	base, err := Load(root, "languages/base.json")

	if err != nil {
		t.Fatal(err)
	}
	child, err := Load(root, "languages/child.json")

	if err != nil {
		t.Fatal(err)
	}
	if len(base.AutoClose) != 1 || len(child.AutoClose) != 0 || len(child.Brackets) != 1 {
		t.Fatalf("auto close: base %v, child %v, brackets %v", base.AutoClose, child.AutoClose, child.Brackets)
	}
	checkTokens(t, base, "'hello'", editor.TokenCode)
	checkTokens(t, child, "'hello'", editor.TokenString)
}

// TestInvalidGrammar 检查原生规则和编辑字段的报错都能定位到对应文件。
func TestInvalidGrammar(t *testing.T) {
	const filename = "languages/invalid.json"

	for _, test := range []struct{ source, reason string }{
		{`null`, "object"},
		{`[]`, "object"},
		{`{"calls":true,}`, "invalid"},
		{`{/*comment*/}`, "invalid"},
		{`{"calls":true,"calls":false}`, "duplicate"},
		{`{"name":"TypeScript"}`, "name"},
		{`{"keywords":["return"]}`, "keywords"},
		{`{"Extends":"./base.json"}`, "Extends"},
		{`{"line_comments":["--"]}`, "line_comments"},
		{`{"linecomments":["--"]}`, "linecomments"},
		{`{"brackets":[{"Open":"(", "close":")"}]}`, "Open"},
		{`{"strings":[{"open":"'", "notIn":[]}]}`, "notIn"},
		{`{"words":{"if":"Keyword"}}`, "Keyword"},
		{`{"words":{"if":1}}`, "if"},
		{`{"words":null}`, "words"},
		{`{"strings":[{"open":"'", "close":"'", "escape":92}]}`, "escape"},
		{`{"strings":[{"open":"'", "escape":"xx"}]}`, "ASCII"},
		{`{"strings":[{"open":"'", "multiline":true}]}`, "Close"},
		{`{"strings":[{"open":"'", "interpolationOpen":"{"}]}`, "InterpolationClose"},
		{`{"blockComments":[["/*"]]}`, "blockComments"},
		{`{"decorator":"＠"}`, "ASCII"},
		{`{"brackets":[{"open":"("}]}`, "brackets"},
		{`{"autoClose":[{"close":")"}]}`, "autoClose"},
		{`{"autoClose":[{"open":"(", "close":")", "notIn":["missing"]}]}`, "missing"},
		{`{"increaseIndent":"["}`, "increaseIndent"},
		{`{"extends":""}`, "extends"},
		{`{"extends":42}`, "extends"},
		{`{"extends":null}`, "extends"},
		{`{"extends":"../other.json"}`, "extends"},
		{`{"extends":"./other/file.json"}`, "extends"},
		{`{"extends":"./..\\other.json"}`, "extends"},
		{`{"extends":"./base.jsonc"}`, "extends"},
		{`{"extends":"./missing.json"}`, "languages/missing.json"},
		{`{"extends":"./invalid.json"}`, "cyclic"},
	} {
		root := fstest.MapFS{filename: {Data: []byte(test.source)}}
		mode, err := Load(root, filename)

		if mode != nil || err == nil || !strings.Contains(err.Error(), filename) || !strings.Contains(err.Error(), test.reason) {
			t.Errorf("%s: expected file and %q, got %v", test.source, test.reason, err)
		}
	}
}

// TestGrammarPath 按注册路径读取包内 JSON，不限制目录名称或层级。
func TestGrammarPath(t *testing.T) {
	for _, filename := range []string{"rules.json", "src/languages/example.json", "assets/syntax/example.json"} {
		root := fstest.MapFS{filename: {Data: []byte(`{}`)}}

		if _, err := Load(root, filename); err != nil {
			t.Errorf("loading %q: %v", filename, err)
		}
	}

	for _, filename := range []string{"/rules.json", "languages/../rules.json", "languages/base.jsonc", "languages/..\\base.json", "C:/rules.json"} {
		root := fstest.MapFS{filename: {Data: []byte(`{}`)}}

		if _, err := Load(root, filename); err == nil {
			t.Errorf("accepted grammar path %q", filename)
		}
	}
}

// TestInvalidParent 即使子文件替换了错误字段，仍须指出无效的父文件。
func TestInvalidParent(t *testing.T) {
	const base = "languages/base.json"
	const child = "languages/child.json"
	root := fstest.MapFS{child: {Data: []byte(`{"extends":"./base.json","lineComments":["//"]}`)}}

	for _, test := range []struct{ source, reason string }{
		{`{"lineComments":[""]}`, "empty line comment"},
		{`{"extends":"./child.json"}`, "cyclic"},
	} {
		root[base] = &fstest.MapFile{Data: []byte(test.source)}
		_, err := Load(root, child)

		if err == nil || !strings.Contains(err.Error(), base) || !strings.Contains(err.Error(), test.reason) {
			t.Errorf("expected parent and %q, got %v", test.reason, err)
		}
	}
}
