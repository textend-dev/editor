package language

import (
	"iter"
	"math"
	"path"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/editor"
)

// Mode 保存一个扩展注册的文件语言模式。ID 在扩展内唯一，显示名取自 Language.Name。
type Mode struct {
	ID       string
	Files    []string
	Language *editor.Language
}

// Match 按文件名选择语言。规则优先级相同时，按显示名、扩展 ID 依次比较，避免加载顺序影响结果。
func Match(filename string, modes iter.Seq2[string, Mode]) *editor.Language {
	var best *editor.Language
	var owner string
	var priority int

	for extensionID, mode := range modes {
		score := mode.priority(filename)

		if score == 0 || score < priority {
			continue
		}
		if score == priority && (mode.Language.Name > best.Name ||
			mode.Language.Name == best.Name && extensionID >= owner) {
			continue
		}
		best, owner, priority = mode.Language, extensionID, score
	}
	return best
}

// priority 精确文件名优先。多个通配规则同时命中时，取最长规则的字符数。
func (mode Mode) priority(filename string) int {
	longest := 0

	for _, pattern := range mode.Files {
		if filename == pattern {
			return math.MaxInt
		}
		if matched, _ := path.Match(pattern, filename); matched {
			longest = max(longest, utf8.RuneCountInString(pattern))
		}
	}
	return longest
}
