package settings

import (
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"strings"
)

const jsonUTF8BOM = "\ufeff"

// TextEdit 替换原始 JSON 中的字节范围 [Start, End)。
type TextEdit struct {
	Start, End int
	Text       string
}

func (edit TextEdit) apply(text string) string {
	return text[:edit.Start] + edit.Text + text[edit.End:]
}

// Changes 比较替换范围的原始字节与新文本。
func (edit TextEdit) Changes(text string) bool {
	return text[edit.Start:edit.End] != edit.Text
}

// Change 按原始 JSON 键逐层定位一个设置项，键名中的点不切分路径。
type Change struct {
	Path  []string
	Value any
}

// Edit 将多项扩展设置合并为一次修改。空文件按传入的配置项初始化。
func Edit(source string, changes []Change) (TextEdit, error) {
	return editDraft(source, changes, nil)
}

// editDraft 将一次操作合并为一段可撤销的修改。已打开的应用设置即使没写完也要整份保存。
func editDraft(source string, changes []Change, current *Config) (TextEdit, error) {
	if len(changes) == 0 {
		return TextEdit{}, nil
	}
	body := strings.TrimPrefix(source, jsonUTF8BOM)

	if strings.TrimSpace(body) == "" {
		values, err := changedConfig(current, changes)

		if err != nil {
			return TextEdit{}, err
		}
		data, err := canonical(values)
		return TextEdit{Start: len(source) - len(body), End: len(source), Text: string(data)}, err
	}
	if current == nil && !jsontext.Value(body).IsValid(jsontext.AllowDuplicateNames(true)) {
		return TextEdit{}, errors.New("settings: invalid JSON")
	}
	text := body
	first, tail := len(body), len(body)

	for _, change := range changes {
		replacement, err := editMember(text, change.Path, change.Value)

		if err != nil {
			return TextEdit{}, err
		}
		if !replacement.Changes(text) {
			continue
		}
		first = min(first, replacement.Start)
		tail = min(tail, len(text)-replacement.End)
		text = replacement.apply(text)
	}

	if first == len(body) {
		return TextEdit{}, nil
	}
	return TextEdit{
		Start: len(source) - len(body) + first,
		End:   len(source) - tail,
		Text:  text[first : len(text)-tail],
	}, nil
}

// changedConfig 只在空文件中组装初始内容。应用设置保留当前值，扩展设置只写本次修改。
func changedConfig(current *Config, changes []Change) (any, error) {
	root := make(map[string]any)

	for _, change := range changes {
		if len(change.Path) == 0 {
			return nil, errors.New("settings: missing JSON path")
		}
		parent := root

		for _, key := range change.Path[:len(change.Path)-1] {
			child, ok := parent[key].(map[string]any)

			if !ok {
				child = make(map[string]any)
				parent[key] = child
			}
			parent = child
		}
		parent[change.Path[len(change.Path)-1]] = change.Value
	}
	if current == nil {
		return root, nil
	}
	data, err := json.Marshal(root)

	if err != nil {
		return nil, err
	}
	next := *current

	if err := json.Unmarshal(data, &next); err != nil {
		return nil, err
	}
	if strings.TrimSpace(next.Theme) == "" {
		return nil, errors.New("settings: empty theme ID")
	}
	return next, nil
}

// editMember 重复键以最后一个为准。草稿中遇到语法错误时，只替换此前已读完的值。
func editMember(text string, path []string, value any) (TextEdit, error) {
	if len(path) == 0 {
		return TextEdit{}, errors.New("settings: missing JSON path")
	}
	decoder := jsontext.NewDecoder(strings.NewReader(text), jsontext.AllowDuplicateNames(true))
	opening, _ := decoder.ReadToken()

	if opening.Kind() != '{' {
		return TextEdit{}, errNotObject
	}
	first := int(decoder.InputOffset())
	last := first
	var target TextEdit

	for decoder.PeekKind() != '}' {
		key, err := decoder.ReadToken()

		if err != nil {
			break
		}
		isTarget := key.String() == path[0]
		raw, err := decoder.ReadValue()

		if err != nil {
			break
		}
		last = int(decoder.InputOffset())

		if isTarget {
			target = TextEdit{Start: last - len(raw), End: last}
		}
	}
	if target.End == 0 && decoder.PeekKind() != '}' {
		return TextEdit{}, nil
	}
	if target.End != 0 && len(path) > 1 {
		nested, err := editMember(text[target.Start:target.End], path[1:], value)
		nested.Start += target.Start
		nested.End += target.Start
		return nested, err
	}
	for index := len(path) - 1; index > 0; index-- {
		value = map[string]any{path[index]: value}
	}
	encoded, err := json.Marshal(value)

	if err != nil {
		return TextEdit{}, err
	}
	if target.End != 0 {
		target.Text = string(encoded)
		return target, nil
	}
	key, _ := json.Marshal(path[0])
	return insertMember(text, first, last, string(key), string(encoded)), nil
}

// insertMember 只为新增的成员补充分隔符、缩进与行尾，沿用原对象的紧凑或多行排版。
func insertMember(text string, first, last int, key, encoded string) TextEdit {
	afterOpening := text[first:]
	space := afterOpening[:len(afterOpening)-len(strings.TrimLeft(afterOpening, " \t\r\n"))]
	ending, indent := lineStyle(space)
	member := key + ":" + encoded

	if last == first && ending != "" {
		position := first + len(space) - len(indent)
		member = indent + "  " + key + ": " + encoded + insertionLineEnding(text, position)
		return TextEdit{Start: position, End: position, Text: member}
	}
	if last != first {
		if ending != "" {
			member = insertionLineEnding(text, last) + indent + key + ": " + encoded
		}
		member = "," + member
	}
	return TextEdit{Start: last, End: last, Text: member}
}

// insertionLineEnding 让新成员沿用插入处所在行的行尾，末行沿用上一行。
func insertionLineEnding(text string, offset int) string {
	if index := strings.IndexAny(text[offset:], "\r\n"); index >= 0 {
		start := offset + index

		if strings.HasPrefix(text[start:], "\r\n") {
			return "\r\n"
		}
		return text[start : start+1]
	}
	ending, _ := lineStyle(text[:offset])
	return ending
}

// lineStyle 返回首个成员或空对象右括号前的最后一个行尾与缩进。
func lineStyle(space string) (ending, indent string) {
	index := strings.LastIndexAny(space, "\r\n")

	if index < 0 {
		return "", ""
	}
	start := index

	if space[index] == '\n' && index > 0 && space[index-1] == '\r' {
		start--
	}
	return space[start : index+1], space[index+1:]
}
