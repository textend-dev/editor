package language

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// TestFolding 切换折叠来源时不改变其他文档、已有折叠、选择和滚动位置。
func TestFolding(t *testing.T) {
	tokenizer, err := editor.NewLexer(editor.LexerRules{Words: map[string]editor.TokenKind{"if": editor.TokenKeyword}})

	if err != nil {
		t.Fatal(err)
	}
	mode := &editor.Language{Name: "sample", Tokenizer: tokenizer}
	state := &editor.State{Buffer: editor.NewBuffer("if\n  a\nb\nc\nd\ne\nf\n  g\n" + strings.Repeat("line\n", 100))}
	state.Buffer.SetLanguage(mode)
	state.Select(0, 2)
	state.Fold(0)
	state.SetScrollY(12)
	selection, scroll := state.Selection(), state.ScrollY()
	var fold folding
	fold.set(state, map[int]int{2: 3})
	wrapped := state.Buffer.Language()

	if wrapped == mode || fold.language(state) != mode || wrapped.Name != mode.Name || mode.Tokenizer != tokenizer {
		t.Fatal("the registered language changed")
	}
	highlighter := wrapped.Tokenizer.(editor.HighlighterFunc)(state.Buffer.Snapshot(), nil)
	tokens, _ := highlighter.Tokens(0, "if", nil)

	if len(tokens) != 1 || tokens[0].Kind != editor.TokenKeyword {
		t.Fatalf("base highlighting lost: %+v", tokens)
	}
	state.Fold(2)
	state.Fold(6)

	if !slices.Equal(state.Folded(), []int{0, 2}) {
		t.Fatalf("server folds %v", state.Folded())
	}
	fold.set(state, map[int]int{4: 5})
	state.Fold(4)

	if state.Buffer.Language() != wrapped || !slices.Equal(state.Folded(), []int{0, 2, 4}) {
		t.Fatalf("updated server folds %v", state.Folded())
	}
	fold.set(state, nil)

	if fold.language(state) != mode || state.Selection() != selection || state.ScrollY() != scroll {
		t.Errorf("language %p, selection %+v, scroll %v", state.Buffer.Language(), state.Selection(), state.ScrollY())
	}
	state.Fold(6)

	if !slices.Equal(state.Folded(), []int{0, 2, 4, 6}) {
		t.Errorf("restored native folds %v", state.Folded())
	}
	fold.close(state)

	if state.Buffer.Language() != mode {
		t.Error("registered language not restored on close")
	}
}

// TestFoldingBlockComment 使用服务器折叠时，块注释内的 URL 不应触发行注释续写。
func TestFoldingBlockComment(t *testing.T) {
	tokenizer, err := editor.NewLexer(editor.LexerRules{LineComments: []string{"//"}, BlockComments: [][2]string{{"/*", "*/"}}})

	if err != nil {
		t.Fatal(err)
	}
	const before = "/* http://call"
	state := &editor.State{Buffer: editor.NewBuffer(before + ") */\nbody")}
	state.Buffer.SetLanguage(&editor.Language{Tokenizer: tokenizer, LineComment: "//", BlockComment: [2]string{"/*", "*/"}})
	var fold folding
	fold.set(state, map[int]int{0: 1})
	tester := ui.NewTester(func() { editor.View(state).Label("Editor") }, 640, 480)
	defer tester.Close()

	if err := tester.Focus("Editor"); err != nil {
		t.Fatal(err)
	}
	state.Select(len(before), len(before))
	tester.Key(0, ui.KeyEnter)

	if got := state.Buffer.String(); got != before+"\n) */\nbody" {
		t.Fatalf("块注释换行结果错误：%q", got)
	}
}

// TestFoldingKeepsLexerState 在文末编辑并切换两次折叠来源，检查跨行词法状态和重新扫描的行数。
func TestFoldingKeepsLexerState(t *testing.T) {
	calls := 0
	tokenizer := editor.TokenizerFunc(func(line string, state uint64, tokens []editor.Token) ([]editor.Token, uint64) {
		calls++

		if state != 0 {
			tokens = append(tokens, editor.Token{End: len(line), Kind: editor.TokenComment})
		}
		if line == "/*" {
			state = 1
		}
		return tokens, state
	})
	buffer := editor.NewBuffer(strings.Repeat("code\n", 4096) + "last")
	buffer.SetLanguage(&editor.Language{Tokenizer: tokenizer})
	state := &editor.State{Buffer: buffer}
	var fold folding
	t.Cleanup(buffer.OnEdit(fold.edit))
	highlight := func() editor.Highlighter {
		snapshot := buffer.Snapshot()
		highlighter := buffer.Language().Tokenizer.(editor.HighlighterFunc)(snapshot, nil)

		if !highlighter.Highlight(snapshot.LineCount()-1, time.Second) {
			t.Fatal("incomplete highlighting")
		}
		return highlighter
	}
	fold.set(state, map[int]int{0: 1})
	highlight()
	calls = 0
	buffer.Edit(editor.Edit{Start: buffer.Len() - 4, End: buffer.Len() - 4, Text: "/*\n"})
	fold.set(state, nil)
	highlight()
	fold.set(state, map[int]int{0: 2})
	tokens, final := highlight().Tokens(buffer.LineCount()-1, "last", nil)

	if !final || len(tokens) != 1 || tokens[0].Kind != editor.TokenComment || calls > 3 {
		t.Errorf("tokens %+v, final %v, tokenized %d lines", tokens, final, calls)
	}
}
