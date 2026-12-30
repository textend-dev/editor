package language

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/go-json-experiment/json"
	"go.lsp.dev/jsonrpc2"
)

// TestPosition 验证多字节字符、代理对、换行和文末的位置换算。
func TestPosition(t *testing.T) {
	snapshot := editor.NewBuffer("中🙂a\né\n").Snapshot()

	for offset, point := range map[int]position{
		0: {0, 0}, 3: {0, 1}, 7: {0, 3}, 8: {0, 4}, 9: {1, 0}, 11: {1, 1}, 12: {2, 0},
	} {
		if positionAt(snapshot, offset) != point || offsetAt(snapshot, point) != offset {
			t.Errorf("offset %d: got position %+v, want %+v, round trip %d", offset, positionAt(snapshot, offset), point, offsetAt(snapshot, point))
		}
	}
	if offsetAt(snapshot, position{0, 2}) != 3 || offsetAt(snapshot, position{0, 90}) != 8 || offsetAt(snapshot, position{3, 0}) != snapshot.Len() {
		t.Error("position was not clamped at the surrogate, line or document boundary")
	}
}

// TestBatchPositions 逐点核对批量换算，包含重复端点、逆序编辑、代理对和越界列。
func TestBatchPositions(t *testing.T) {
	snapshot := editor.NewBuffer("中🙂a\né\n").Snapshot()
	offset := editOffsets(snapshot)

	for _, point := range []position{
		{0, 1}, {0, 2}, {0, 3}, {0, 3}, {0, 90}, {0, 1}, {1, 1}, {0, 4}, {2, 0}, {3, 0},
	} {
		if got, want := offset(point), offsetAt(snapshot, point); got != want {
			t.Fatalf("offset at %v = %d, want %d", point, got, want)
		}
	}
	point := changePositions(snapshot)

	for _, end := range []int{0, 3, 7, 7, 8, 9, 11, 12} {
		if got, want := point(end), positionAt(snapshot, end); got != want {
			t.Fatalf("position at %d = %v, want %v", end, got, want)
		}
	}
}

const (
	documentJSON = `{"textDocument":{"uri":"file:///src"}}`
	cursorJSON   = `{"textDocument":{"uri":"file:///src"},"position":{"line":1,"character":5}}`
)

// featureRequest 用实际 JSON-RPC 编解码检查请求参数和服务器回复的各种结构。
func featureRequest(t *testing.T, method, params, result string) request {
	t.Helper()
	left, right := jsonrpc2.NewChannelStreamPair(1)
	client, server := jsonrpc2.NewConn(left), jsonrpc2.NewConn(right)
	client.Go(t.Context(), nil)
	server.Go(t.Context(), func(_ context.Context, input *jsonrpc2.Request) (any, error) {
		if input.Method() != "textDocument/"+method || string(input.Params()) != params {
			t.Errorf("unexpected request %s %s", input.Method(), input.Params())
		}
		return jsonrpc2.RawMessage(result), nil
	})
	t.Cleanup(func() {
		client.Close()
		server.Close()
	})
	return request{
		source: &process{ctx: t.Context(), conn: client},
		uri:    "file:///src", snapshot: editor.NewBuffer("a\n中🙂re\nb\nc").Snapshot(),
	}
}

// TestQueryCancellation 取消单个请求要通知仍在运行的服务器，停止进程时只结束本地等待。
func TestQueryCancellation(t *testing.T) {
	left, right := jsonrpc2.NewChannelStreamPair(2)
	client := jsonrpc2.NewConn(left)
	client.Go(t.Context(), nil)
	defer client.Close()
	defer right.Close()
	server, stop := context.WithCancel(t.Context())
	defer stop()
	query := request{source: &process{ctx: server, conn: client}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	read := func() jsonrpc2.RequestMessage {
		t.Helper()
		msg, _, err := right.Read(ctx)

		if err != nil {
			t.Fatal(err)
		}
		return msg.(jsonrpc2.RequestMessage)
	}
	cancelInFlight := func(requestCtx context.Context, cancel context.CancelFunc) int64 {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- query.call(requestCtx, "textDocument/hover", nil, nil) }()
		id, _ := read().(*jsonrpc2.Call).ID().Number()
		cancel()

		if err := <-done; !errors.Is(err, context.Canceled) || ctx.Err() != nil {
			t.Fatalf("请求返回 %v，文档请求状态 %v", err, ctx.Err())
		}
		return id
	}
	hover, dismiss := context.WithCancel(ctx)
	id := cancelInFlight(hover, dismiss)

	if msg := read(); msg.Method() != "$/cancelRequest" || string(msg.Params()) != fmt.Sprintf(`{"id":%d}`, id) {
		t.Fatalf("悬浮提示取消通知错误：%s %s", msg.Method(), msg.Params())
	}
	cancelInFlight(ctx, stop)

	if err := client.Notify(ctx, "exit", nil); err != nil {
		t.Fatal(err)
	}
	if method := read().Method(); method != "exit" {
		t.Fatalf("进程停止时仍发送了 %s", method)
	}
}

// TestCompletion 同时覆盖 clangd 返回的列表格式、片段和 MyGo 无法完整应用的编辑。
func TestCompletion(t *testing.T) {
	input := editor.CompletionRequest{Offset: len("a\n中🙂re"), Prefix: "re"}
	query := featureRequest(t, "completion", cursorJSON, `{"isIncomplete":false,"items":[
		{"label":" return","kind":14,"insertText":"bad","filterText":"return",
		 "textEdit":{"newText":"return","range":{"start":{"line":1,"character":3},"end":{"line":1,"character":5}}}},
		{"label":"read","kind":3,"insertText":"read($1)","insertTextFormat":2,"documentation":{"kind":"plaintext","value":"read file"}},
		{"label":"requires import","additionalTextEdits":[{"newText":"import x"}]},
		{"label":"different start","textEdit":{"newText":"x","range":{"start":{"line":1,"character":1},"end":{"line":1,"character":5}}}},
		{"label":"different end","textEdit":{"newText":"x","range":{"start":{"line":1,"character":3},"end":{"line":1,"character":6}}}},
		{"label":"partial","filterText":"ead","textEdit":{"newText":"ead","range":{"start":{"line":1,"character":4},"end":{"line":1,"character":5}}}},
		{"label":"ad","textEdit":{"newText":"ad","range":{"start":{"line":1,"character":5},"end":{"line":1,"character":5}}}},
		{"label":"before","textEdit":{"newText":"x","range":{"start":{"line":1,"character":3},"end":{"line":1,"character":4}}}},
		{"label":"after","textEdit":{"newText":"x","range":{"start":{"line":1,"character":6},"end":{"line":1,"character":6}}}},
		{"label":"multiple lines","textEdit":{"newText":"x","range":{"start":{"line":1,"character":3},"end":{"line":2,"character":0}}}}
	]}`)
	query.snapshot = editor.NewBuffer("a\n中🙂re!\nb").Snapshot()
	batch, err := query.completion(t.Context(), input, "cpp")
	items := batch.items

	if err != nil || len(items) != 6 {
		t.Fatalf("items %+v, error %v", items, err)
	}

	if items[0].Kind != editor.CompletionKeyword || items[0].FilterText != "return" || items[0].Insert != "return" ||
		items[1].Kind != editor.CompletionFunction || items[1].Documentation != "read file" || items[1].Snippet == nil || items[1].Snippet.Text() != "read()" ||
		items[1].Range != nil || items[4].FilterText != "read" || items[5].FilterText != "read" || items[5].Insert != "ad" {
		t.Errorf("unexpected completions %+v", items)
	}
	caret := input.Offset

	for i, want := range map[int]editor.Range{
		0: {Start: caret - 2, End: caret}, 2: {Start: len("a\n中"), End: caret},
		3: {Start: caret - 2, End: caret + 1}, 4: {Start: caret - 1, End: caret}, 5: {Start: caret, End: caret},
	} {
		if got := items[i].Range; got == nil || *got != want {
			t.Errorf("%s range = %v, want %v", items[i].Label, got, want)
		}
	}
	query = featureRequest(t, "completion", cursorJSON, `[{"label":"read","documentation":"file"}]`)
	batch, err = query.completion(t.Context(), input, "cpp")
	items = batch.items

	if err != nil || len(items) != 1 || items[0].Insert != "read" || items[0].Documentation != "file" || items[0].Range != nil {
		t.Errorf("array response: items %+v, error %v", items, err)
	}
}

// TestJSONCompletionCaret 同一范围可以同时收到普通字符串和指定停靠点的片段。
func TestJSONCompletionCaret(t *testing.T) {
	const response = `[
		{"label":"port","insertTextFormat":2,"textEdit":{"newText":"\"port\"","range":{"start":{"line":1,"character":2},"end":{"line":1,"character":8}}}},
		{"label":"point","insertTextFormat":2,"textEdit":{"newText":"\"po$0int\"","range":{"start":{"line":1,"character":2},"end":{"line":1,"character":8}}}},
		{"label":"policy","textEdit":{"newText":"\"policy\"","range":{"start":{"line":1,"character":2},"end":{"line":1,"character":8}}}},
		{"label":"position","insertTextFormat":2,"textEdit":{"newText":"\"position\": \"$1\"","range":{"start":{"line":1,"character":2},"end":{"line":1,"character":8}}}},
		{"label":"empty","filterText":"po","textEdit":{"newText":"\"\"","range":{"start":{"line":1,"character":2},"end":{"line":1,"character":8}}}}
	]`

	for _, test := range []struct {
		mode, before, want string
		item               int
	}{
		{"json", "{\n  \"post\": 2\n}", `"port|"`, 0},
		{"json", "{\n  \"post\": 2\n}", `"po|int"`, 1},
		{"jsonc", "[\n  \"post\"\n]", `"policy|"`, 2},
		{"jsonc", "{\n  \"post\"\n}", `"position": "|"`, 3},
		{"json", "[\n  \"post\"\n]", `"|"`, 4},
		{"typescript", "[\n  \"post\"\n]", `"port"|`, 0},
	} {
		t.Run(test.mode+"/"+test.want, func(t *testing.T) {
			state := &editor.State{Buffer: editor.NewBuffer(test.before)}
			tester := focusedEditor(t, state)
			caret := strings.Index(test.before, "st")
			query := featureRequest(t, "completion", cursorJSON, response)
			query.snapshot = state.Buffer.Snapshot()
			batch, err := query.completion(t.Context(), editor.CompletionRequest{Offset: caret, Prefix: "po"}, test.mode)

			if err != nil || len(batch.items) != 5 {
				t.Fatalf("候选 %v，错误 %v", batch.items, err)
			}
			state.Select(caret, caret)
			state.ShowCompletions(-1, batch.items[test.item:test.item+1])
			tester.Frame()
			tester.Key(0, ui.KeyTab)
			want := strings.Replace(test.before, `"post"`, test.want, 1)
			pos := strings.IndexByte(want, '|')

			if state.Buffer.String() != strings.Replace(want, "|", "", 1) || state.Selection() != (editor.Selection{Anchor: pos, Head: pos}) {
				t.Fatalf("期望 %s，得到 %q，选区 %v", want, state.Buffer.String(), state.Selection())
			}
			state.Run(editor.Undo)

			if state.Buffer.String() != test.before || state.Selection().Head != caret {
				t.Fatal("撤销没有恢复正文和光标")
			}
		})
	}
}

// TestJSONCompletionPartialEscape 输入中的转义尚未写完时，补全仍应保留两侧引号。
func TestJSONCompletionPartialEscape(t *testing.T) {
	const before = "[\n\"C:\\u\"\n]"
	input := editor.CompletionRequest{Offset: strings.IndexByte(before, 'u') + 1, Prefix: "u"}

	for _, mode := range []string{"json", "jsonc"} {
		query := featureRequest(t, "completion", cursorJSON, `[{
			"label":"\"C:\\\\Users\"","insertTextFormat":2,
			"textEdit":{"newText":"\"C:\\\\\\\\Users\"","range":{"start":{"line":1,"character":0},"end":{"line":1,"character":6}}}
		}]`)
		query.snapshot = editor.NewBuffer(before).Snapshot()
		batch, err := query.completion(t.Context(), input, mode)

		if err != nil || len(batch.items) != 1 {
			t.Fatalf("%s 候选 %v，错误 %v", mode, batch.items, err)
		}
		item := batch.items[0]
		want := editor.Range{Start: len("[\n\""), End: input.Offset}

		if item.Range == nil || *item.Range != want || item.Insert != `C:\\Users` {
			t.Errorf("%s 替换范围 %v，内容 %q", mode, item.Range, item.Insert)
		}
	}
}

// TestHoverAndDefinition 验证提示范围和跨文档跳转使用各自的正文。
func TestHoverAndDefinition(t *testing.T) {
	offset := len("a\n中🙂re")
	query := featureRequest(t, "hover", cursorJSON, `{"contents":[{"language":"go","value":"func read()"},"help"],
		"range":{"start":{"line":1,"character":3},"end":{"line":1,"character":5}}}`)
	start, end, text, err := query.hover(t.Context(), offset)

	if err != nil || start != offset-2 || end != offset || text != "func read()\n\nhelp" {
		t.Errorf("hover [%d,%d) %q: %v", start, end, text, err)
	}

	for _, result := range []string{
		`{"uri":"file:///def","range":{"start":{"line":0,"character":2}}}`,
		`[{"uri":"file:///def","range":{"start":{"line":0,"character":2}}},{"uri":"file:///other"}]`,
		`[{"targetUri":"file:///def","targetRange":{"start":{"line":0,"character":0}},"targetSelectionRange":{"start":{"line":0,"character":2}}}]`,
	} {
		query = featureRequest(t, "definition", cursorJSON, result)
		target, err := query.definition(t.Context(), offset)

		if err != nil || target.URI != "file:///def" || target.Offset(editor.NewBuffer("🙂read").Snapshot()) != 4 {
			t.Errorf("definition %+v: %v", target, err)
		}
	}
}

// TestFormat 服务器可以逆序返回编辑，同一位置的插入保持原顺序，整批修改一次撤销。
func TestFormat(t *testing.T) {
	query := featureRequest(t, "formatting", `{"textDocument":{"uri":"file:///src"},"options":{"tabSize":4,"insertSpaces":false}}`, `[
		{"range":{"start":{"line":1,"character":3},"end":{"line":1,"character":5}},"newText":"read"},
		{"range":{"start":{"line":1,"character":1},"end":{"line":1,"character":1}},"newText":"a"},
		{"range":{"start":{"line":1,"character":1},"end":{"line":1,"character":1}},"newText":"b"},
		{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}},"newText":"first"}
	]`)
	edits, err := query.format(t.Context(), 4, false)

	if err != nil {
		t.Fatal(err)
	}
	buffer := editor.NewBuffer(query.snapshot.String())
	buffer.Edit(edits...)

	if buffer.String() != "first\n中ab🙂read\nb\nc" || !buffer.Undo() || buffer.String() != query.snapshot.String() {
		t.Fatalf("invalid formatting or undo: %+v", edits)
	}
}

// TestTokenAndFoldRanges 验证未知标记仍参与位置累加，折叠只保留文档内有效的多行范围。
func TestTokenAndFoldRanges(t *testing.T) {
	query := featureRequest(t, "semanticTokens/full", documentJSON, `{"data":[
		0,0,1,0,0, 1,1,2,1,0, 0,2,2,2,0, 1,0,1,99,0, 1,0,1,0,0
	]}`)
	tokens, err := query.tokens(t.Context(), []string{"type", "unknown", "method"})
	want := []editor.SemanticToken{
		{Start: 0, End: 1, Kind: editor.TokenType},
		{Start: 9, End: 11, Kind: editor.TokenFunction},
		{Start: 14, End: 15, Kind: editor.TokenType},
	}

	if err != nil || !slices.Equal(tokens, want) {
		t.Errorf("tokens %+v, want %+v: %v", tokens, want, err)
	}
	query = featureRequest(t, "foldingRange", documentJSON, `[
		{"startLine":0,"endLine":3},{"startLine":0,"endLine":1},{"startLine":1,"endLine":2},
		{"startLine":2,"endLine":2},{"startLine":3,"endLine":4}
	]`)
	ranges, err := query.folds(t.Context())

	if err != nil || !maps.Equal(ranges, map[int]int{0: 3, 1: 2}) {
		t.Errorf("folds %v: %v", ranges, err)
	}
}

// TestDiagnosticRanges 验证诊断级别和来源，缺省来源由连接名称补上。
func TestDiagnosticRanges(t *testing.T) {
	var items []diagnostic
	err := json.Unmarshal([]byte(`[
		{"range":{"start":{"line":0,"character":1},"end":{"line":0,"character":3}},"message":"check","severity":2,"source":"lint"},
		{"message":"problem"}
	]`), &items)

	if err != nil {
		t.Fatal(err)
	}
	got := diagnostics(editor.NewBuffer("中🙂").Snapshot(), items, "server")
	want := []editor.Diagnostic{
		{Start: 3, End: 7, Severity: editor.SeverityWarning, Source: "lint", Message: "check"},
		{Severity: editor.SeverityError, Source: "server", Message: "problem"},
	}

	if !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
