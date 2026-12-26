package language

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui/editor"
	"github.com/go-json-experiment/json"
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
