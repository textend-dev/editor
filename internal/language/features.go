package language

import (
	"cmp"

	"github.com/egoist/mygo/ui/editor"
)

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
