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

// editOffsets 在一批格式化结果中复用当前行。服务器可以按任意顺序返回编辑。
func editOffsets(snapshot editor.Snapshot) func(position) int {
	line := -1
	var text string
	var start, offset, column int

	return func(point position) int {
		if point.Line >= snapshot.LineCount() {
			return snapshot.Len()
		}
		if point.Line != line {
			line = point.Line
			start, text = snapshot.LineStart(line), snapshot.Line(line)
			offset, column = 0, 0
		} else if point.Character < column {
			offset, column = 0, 0
		}
		next := offset + ui.UTF16ByteOffset(text[offset:], point.Character-column)
		// 列号落在代理对中间或超出行末时，按实际跨过的文本推进。
		column += ui.UTF16Len(text[offset:next])
		offset = next
		return start + offset
	}
}

// changePositions 按 MyGo 给出的旧正文偏移顺序前进，只计算相邻端点之间的 UTF-16 长度。
func changePositions(snapshot editor.Snapshot) func(int) position {
	var point position
	var offset int

	return func(end int) position {
		if line := snapshot.LineOf(end); line != point.Line {
			point = position{Line: line}
			offset = snapshot.LineStart(line)
		}
		snapshot.Chunks(offset, end, func(text string) bool {
			point.Character += ui.UTF16Len(text)
			return true
		})
		offset = end
		return point
	}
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
