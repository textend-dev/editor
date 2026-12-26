package language

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// position 的行和列均从零开始。LSP 默认按 UTF-16 码元计列，MyGo 按 UTF-8 字节定位。
type position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type span struct {
	Start position `json:"start"`
	End   position `json:"end"`
}

// positionAt 只计算行首到光标之间的 UTF-16 长度。
func positionAt(snapshot editor.Snapshot, offset int) position {
	line := snapshot.LineOf(offset)
	return position{Line: line, Character: ui.UTF16Len(snapshot.Slice(snapshot.LineStart(line), offset))}
}

// offsetAt 将越界列收至行末，越过最后一行的位置收至文末。
func offsetAt(snapshot editor.Snapshot, point position) int {
	if point.Line >= snapshot.LineCount() {
		return snapshot.Len()
	}
	return snapshot.LineStart(point.Line) + ui.UTF16ByteOffset(snapshot.Line(point.Line), point.Character)
}

// Location 在目标文档打开后才能换算成字节偏移。
type Location struct {
	URI             string
	Line, Character int
}

// Offset 根据目标文档的当前正文定位定义。
func (location Location) Offset(snapshot editor.Snapshot) int {
	return offsetAt(snapshot, position{Line: location.Line, Character: location.Character})
}
