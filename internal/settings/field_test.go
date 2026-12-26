package settings

import "testing"

// TestFieldIsDefault 验证基本类型、数组顺序和对象数组中的单元格都参与比较。
func TestFieldIsDefault(t *testing.T) {
	width := Field{Type: Integer, Default: 160}

	if !width.IsDefault(160) || width.IsDefault("160") || width.IsDefault(160.0) {
		t.Fatal("默认宽度必须是相同的整数")
	}
	arguments := Field{Type: Array, Items: &Field{Type: String}, Default: []string{"a", "b", "a"}}

	if !arguments.IsDefault([]string{"a", "b", "a"}) ||
		arguments.IsDefault([]string{"a", "a", "b"}) || arguments.IsDefault([]string{"a", "b"}) {
		t.Fatal("数组顺序或重复项比较错误")
	}
	tools := Field{Type: Array, Items: &Field{Type: Object}, Default: []map[string]any{
		{"command": "go", "arguments": []string{"test"}},
	}}
	current := []map[string]any{{"arguments": []string{"test"}, "command": "go"}}

	if !tools.IsDefault(current) {
		t.Fatal("对象属性顺序不应影响比较")
	}
	current[0]["arguments"] = []string{"build"}

	if tools.IsDefault(current) {
		t.Fatal("未识别单元格内的数组变化")
	}
}
