package settings

import "reflect"

// Kind 表示设置值的 JSON 类型。数组元素的类型由 Items 声明。
type Kind string

const (
	String  Kind = "string"
	Integer Kind = "integer"
	Number  Kind = "number"
	Boolean Kind = "boolean"
	Object  Kind = "object"
	Array   Kind = "array"
)

// Choice 将保存的选项值与用户看到的名称分开。
type Choice struct {
	Value string
	Title string
}

// Field 描述一个设置项。Key 只含当前层的键，Properties 保留声明顺序。
// Default 与当前值使用相同的 Go 类型，编辑数组时须保留原默认值。
type Field struct {
	Key         string
	Type        Kind
	Title       string
	Description string
	Default     any

	Choices []Choice
	Minimum *int
	Prefix  string
	Suffix  string

	Properties []Field
	Items      *Field
}

// IsDefault 按内容比较已解析的值，数组的顺序和重复项都参与比较。
func (field Field) IsDefault(value any) bool {
	return reflect.DeepEqual(value, field.Default)
}
