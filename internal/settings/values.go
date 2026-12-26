package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"

	"github.com/textend-dev/editor/internal/fileio"
)

// ReadValues 读取扩展配置并列出缺项。读取失败时仍能展示默认值，不返回可写入的补项。
func ReadValues(path string, fields []Field) (map[string]any, []Change, error) {
	var values map[string]any
	data, _, err := fileio.ReadRegular(path)

	if err == nil {
		values, err = decodeValues(data)
	}

	if values == nil {
		values = make(map[string]any)
	}
	missing := fillValues(fields, values, nil, false)

	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return values, nil, fmt.Errorf("read %q: %w", path, err)
	}
	return values, missing, nil
}

// DraftValues 解析未保存的扩展设置。无效的正文或字段返回 nil，不能用默认值覆盖用户输入。
func DraftValues(data []byte, fields []Field) map[string]any {
	values, err := decodeValues(data)

	if err != nil {
		return nil
	}
	fillValues(fields, values, nil, true)
	return values
}

// decodeValues 让磁盘文件和编辑器正文共用相同的 JSON 解析规则。
func decodeValues(data []byte) (map[string]any, error) {
	var values map[string]any

	if err := decodeValue(bytes.TrimPrefix(data, []byte(jsonUTF8BOM)), &values); err != nil {
		return nil, err
	}
	if values == nil {
		return nil, errors.New("expected an object")
	}
	return values, nil
}

// decodeValue 在已知字段类型后才转换数字，避免整数先经过浮点数丢失精度。
func decodeValue(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()

	if err := decoder.Decode(target); err != nil {
		return err
	}
	if len(bytes.Trim(data[decoder.InputOffset():], " \t\r\n")) != 0 {
		return errors.New("unexpected text after JSON value")
	}
	return nil
}

// fillValues 补齐声明的缺项。只有读盘时才生成补写清单并为无效值提供显示用的默认值。
func fillValues(fields []Field, values map[string]any, parent []string, isDraft bool) []Change {
	var missing []Change

	for _, field := range fields {
		raw, exists := values[field.Key]
		var path []string

		if !isDraft {
			path = append(slices.Clip(parent), field.Key)
		}

		if field.Type == Object {
			child, ok := raw.(map[string]any)

			if !ok {
				if isDraft && exists {
					values[field.Key] = nil
					continue
				}
				child = make(map[string]any)
				values[field.Key] = child
			}
			changes := fillValues(field.Properties, child, path, isDraft)

			if !exists || ok {
				missing = append(missing, changes...)
			}
			continue
		}
		value, hasMissingColumns, isValid := field.normalize(raw)

		if !isValid {
			value = field.Default

			if isDraft && exists {
				value = nil
			}
		}
		values[field.Key] = value

		if !isDraft && (!exists || hasMissingColumns) {
			missing = append(missing, Change{Path: path, Value: value})
		}
	}
	return missing
}

// ParseNumber 将设置文件和输入框中的数字转为对应的 Go 类型，拒绝低于下限或不能写入 JSON 的值。
func (field Field) ParseNumber(text string) (any, bool) {
	switch field.Type {
	case Integer:
		integer, err := strconv.Atoi(text)
		return integer, err == nil && (field.Minimum == nil || integer >= *field.Minimum)
	case Number:
		number, err := strconv.ParseFloat(text, 64)
		return number, err == nil && !math.IsNaN(number) && !math.IsInf(number, 0) &&
			(field.Minimum == nil || number >= float64(*field.Minimum))
	}
	return nil, false
}

// normalize 统一默认值和用户值的 Go 类型。数组按整体写入，第二个返回值表示行内有列需要补齐。
func (field Field) normalize(raw any) (value any, hasMissingColumns, isValid bool) {
	switch field.Type {
	case String:
		text, ok := raw.(string)
		return text, false, ok && (len(field.Choices) == 0 || slices.ContainsFunc(field.Choices, func(choice Choice) bool {
			return choice.Value == text
		}))
	case Boolean:
		checked, ok := raw.(bool)
		return checked, false, ok
	case Integer, Number:
		number, _ := raw.(json.Number)
		next, ok := field.ParseNumber(string(number))
		return next, false, ok
	case Array:
		items, ok := raw.([]any)

		if !ok {
			return nil, false, false
		}

		for index, item := range items {
			next, isIncomplete, ok := field.Items.normalize(item)

			if !ok {
				return nil, false, false
			}
			items[index] = next
			hasMissingColumns = hasMissingColumns || isIncomplete
		}
		return items, hasMissingColumns, true
	case Object:
		row, ok := raw.(map[string]any)

		if !ok {
			return nil, false, false
		}

		for _, column := range field.Properties {
			cell, exists := row[column.Key]

			if !exists {
				row[column.Key] = column.Default
				hasMissingColumns = true
				continue
			}
			next, _, ok := column.normalize(cell)

			if !ok {
				return nil, false, false
			}
			row[column.Key] = next
		}
		return row, hasMissingColumns, true
	}
	return nil, false, false
}
