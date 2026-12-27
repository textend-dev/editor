package settings

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"
)

// testSchema 从模拟的扩展根目录读取设置声明。
func testSchema(t *testing.T, source string) []Field {
	t.Helper()
	fields, err := ReadSchema(fstest.MapFS{"schema.json": {Data: []byte(source)}})

	if err != nil {
		t.Fatal(err)
	}
	return fields
}

// TestReadSchema 校验声明顺序、显示文案和配置值彼此独立。
func TestReadSchema(t *testing.T) {
	fields := testSchema(t, `{
		"type": "object", "properties": {
			"width": {"type":"integer","title":"t:width","description":"t:help","x-suffix":"px","minimum":1,"default":80},
			"position": {"type":"string","title":"Position","oneOf":[
				{"const":"right","title":"t:right"},{"const":"left","title":"Left"}
			],"default":"left"},
			"color": {"type":"string","title":"Color","x-prefix":"#","default":"t:literal"}
		}
	}`)

	if len(fields) != 3 {
		t.Fatalf("设置项数量错误：%+v", fields)
	}
	width, position, color := fields[0], fields[1], fields[2]

	if width.Key != "width" || width.Type != Integer || !width.IsDefault(80) || width.Minimum == nil || *width.Minimum != 1 ||
		width.Suffix != "px" || width.Title != "t:width" || width.Description != "t:help" {
		t.Fatalf("宽度声明错误：%+v", width)
	}
	if position.Key != "position" || !position.IsDefault("left") || !reflect.DeepEqual(position.Choices,
		[]Choice{{Value: "right", Title: "t:right"}, {Value: "left", Title: "Left"}}) {
		t.Fatalf("位置选项错误：%+v", position)
	}
	if color.Prefix != "#" || !color.IsDefault("t:literal") {
		t.Fatalf("前缀或默认值错误：%+v", color)
	}
}

// TestOptionalSchema 无设置的扩展无需声明，损坏的声明需要报告错误。
func TestOptionalSchema(t *testing.T) {
	dir := fstest.MapFS{}

	if fields, err := ReadSchema(dir); err != nil || len(fields) != 0 {
		t.Fatalf("缺少可选声明时返回 %+v，%v", fields, err)
	}

	for _, field := range []string{
		`{"type":"string","title":"Mode","default":"x","oneOf":[{"const":"y","title":"Y"}]}`,
		`{"type":"integer","title":"Delay","minimum":1,"default":0}`,
		`{"type":"boolean","title":"Enabled","default":"false"}`,
		`{"type":"array","title":"Args","items":{"type":"string"},"default":[1]}`,
		`{"type":"array","title":"Rows","default":[],"items":{"type":"object","properties":{"deep":{"type":"object"}}}}`,
		`{"type":"string","title":"Missing Default"}`,
	} {
		source := `{"type":"object","properties":{"field":` + field + `}}`
		dir["schema.json"] = &fstest.MapFile{Data: []byte(source)}

		if _, err := ReadSchema(dir); err == nil {
			t.Fatalf("接受了无效声明 %s", source)
		}
	}
}

// TestReadValues 首次从声明取值，更新时仅补齐缺项，版本切换读取本身不写盘。
func TestReadValues(t *testing.T) {
	fields := testSchema(t, `{"type":"object","properties":{
		"languageServer":{"type":"object","properties":{
			"arguments":{"type":"array","title":"Arguments","items":{"type":"string"},"default":["--stdio"]},
			"diagnostics":{"type":"object","title":"Diagnostics","properties":{
				"enabled":{"type":"boolean","title":"Enabled","default":true},
				"delay":{"type":"integer","title":"Delay","default":500,"minimum":0}
			}}
		}},
		"scales":{"type":"array","title":"Scales","items":{"type":"number"},"default":[1.5,2]}
	}}`)
	path := filepath.Join(t.TempDir(), "extensions", "typescript.json")
	initial, changes, err := ReadValues(path, fields)

	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 4 || !reflect.DeepEqual(initial["scales"], []any{1.5, 2.0}) {
		t.Fatalf("初次读取设置错误：%v，%v", initial, changes)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("读取设置创建了文件")
	}
	if err := Write(path, changes); err != nil {
		t.Fatal(err)
	}
	if current, missing, err := ReadValues(path, fields); err != nil || len(missing) != 0 || !reflect.DeepEqual(initial, current) {
		t.Fatalf("初次写入后值或类型发生变化：%v，%v，%v", current, missing, err)
	}

	const source = `{"hidden":"keep","languageServer":{"arguments":[],"diagnostics":{"enabled":false,"future":true}},"scales":[1,1,0.25]}`

	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	values, changes, err := ReadValues(path, fields)

	if err != nil {
		t.Fatal(err)
	}
	want := []Change{{Path: []string{"languageServer", "diagnostics", "delay"}, Value: 500}}

	if !reflect.DeepEqual(changes, want) {
		t.Fatalf("更新补齐的键错误：%v", changes)
	}
	server := values["languageServer"].(map[string]any)
	diagnostics := server["diagnostics"].(map[string]any)

	if values["hidden"] != "keep" || diagnostics["future"] != true || diagnostics["enabled"] != false ||
		!reflect.DeepEqual(server["arguments"], []any{}) || !reflect.DeepEqual(values["scales"], []any{1.0, 1.0, 0.25}) {
		t.Fatalf("读取时改变了已保存的值：%v", values)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != source {
		t.Fatalf("只读取设置时改写了文件：%s，%v", data, err)
	}
}

// TestObjectArrayValues 验证已有行补列时保留隐藏属性、行顺序和基础类型数组。
func TestObjectArrayValues(t *testing.T) {
	fields := testSchema(t, `{"type":"object","properties":{
		"tools":{"type":"array","title":"Tools","items":{"type":"object","properties":{
			"name":{"type":"string","title":"Name","default":""},
			"arguments":{"type":"array","title":"Arguments","items":{"type":"string"},"default":[]},
			"timeout":{"type":"integer","title":"Timeout","default":30}
		}},"default":[{"name":"Format"}]}
	}}`)
	tools := fields[0]

	if tools.Items.Properties[0].Key != "name" || !tools.IsDefault([]any{map[string]any{"name": "Format", "arguments": []any{}, "timeout": 30}}) {
		t.Fatalf("对象数组列顺序或默认值错误：%+v", tools)
	}
	path := filepath.Join(t.TempDir(), "tools.json")
	const source = `{"tools":[{"name":"Format","arguments":["a,b","x","x"],"other":true},{"name":"Test","timeout":12}]}`

	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	values, changes, err := ReadValues(path, fields)

	if err != nil {
		t.Fatal(err)
	}
	want := []any{
		map[string]any{"name": "Format", "arguments": []any{"a,b", "x", "x"}, "timeout": 30, "other": true},
		map[string]any{"name": "Test", "arguments": []any{}, "timeout": 12},
	}

	if !reflect.DeepEqual(values["tools"], want) || !reflect.DeepEqual(changes, []Change{{Path: []string{"tools"}, Value: want}}) {
		t.Fatalf("补齐列时改变了已有行：%v，%v", values, changes)
	}
	if err := Write(path, changes); err != nil {
		t.Fatal(err)
	}
	if current, missing, err := ReadValues(path, fields); err != nil || len(missing) != 0 || !reflect.DeepEqual(values, current) {
		t.Fatalf("补齐列后重复改写设置：%v，%v，%v", current, missing, err)
	}
}

// TestInvalidValues 错误配置仍可展示全部设置，既不沿用半截内容，也不补写原文件。
func TestInvalidValues(t *testing.T) {
	fields := testSchema(t, `{"type":"object","properties":{
		"mode":{"type":"string","title":"Mode","default":"auto"},
		"server":{"type":"object","properties":{
			"enabled":{"type":"boolean","title":"Enabled","default":true}
		}}
	}}`)
	want := map[string]any{"mode": "auto", "server": map[string]any{"enabled": true}}
	path := filepath.Join(t.TempDir(), "broken.json")

	for _, source := range []string{`{"mode":"off",`, `{"mode":"off"} trailing`, `null`, `[]`, ""} {
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		values, missing, err := ReadValues(path, fields)

		if err == nil || missing != nil || !reflect.DeepEqual(values, want) {
			t.Fatalf("损坏的配置 %q 返回了 %v，补项 %v，错误 %v", source, values, missing, err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != source {
			t.Fatalf("损坏的文件被改写：%q，%v", data, err)
		}
	}
}
