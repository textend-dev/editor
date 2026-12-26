package settings

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"strings"
)

// schema 只读取设置控件支持的声明，翻译和用户值不参与解析。
type schema struct {
	Type        Kind           `json:"type"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Default     jsontext.Value `json:"default"`
	Minimum     *int           `json:"minimum"`
	Prefix      string         `json:"x-prefix"`
	Suffix      string         `json:"x-suffix"`
	Properties  properties     `json:"properties"`
	Items       *schema        `json:"items"`
	OneOf       []struct {
		Const *string `json:"const"`
		Title string  `json:"title"`
	} `json:"oneOf"`
}

type properties []Field

// ReadSchema 从扩展入口所在目录读取可选的设置声明。
func ReadSchema(dir fs.FS) ([]Field, error) {
	data, err := fs.ReadFile(dir, "schema.json")

	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var declaration schema

	if err := json.Unmarshal(data, &declaration); err != nil {
		return nil, fmt.Errorf("schema.json: %w", err)
	}
	if declaration.Type != Object {
		return nil, errors.New("schema.json: expected an object schema")
	}
	return declaration.Properties, nil
}

// UnmarshalJSONFrom 逐项读取属性名，设置行和表格列都沿用文件中的声明顺序。
func (fields *properties) UnmarshalJSONFrom(decoder *jsontext.Decoder) error {
	if decoder.PeekKind() != '{' {
		return errors.New("properties must be an object")
	}
	if _, err := decoder.ReadToken(); err != nil {
		return err
	}

	for decoder.PeekKind() != '}' {
		token, err := decoder.ReadToken()

		if err != nil {
			return err
		}
		key := token.String()
		var declaration schema

		if err := json.UnmarshalDecode(decoder, &declaration); err != nil {
			return err
		}
		if declaration.Type != Object && (strings.TrimSpace(declaration.Title) == "" || declaration.Default == nil) {
			return fmt.Errorf("property %q needs a title and a default", key)
		}
		field, err := declaration.field()

		if err != nil {
			return fmt.Errorf("property %q: %w", key, err)
		}
		field.Key = key
		*fields = append(*fields, field)
	}
	_, err := decoder.ReadToken()
	return err
}

// field 将声明转成与应用设置共用的字段。数组元素没有独立的键和恢复操作。
func (declaration schema) field() (Field, error) {
	field := Field{
		Type: declaration.Type, Title: declaration.Title, Description: declaration.Description,
		Minimum: declaration.Minimum, Prefix: declaration.Prefix, Suffix: declaration.Suffix,
	}

	if declaration.OneOf != nil {
		if field.Type != String || len(declaration.OneOf) == 0 {
			return Field{}, errors.New("oneOf requires string choices")
		}

		for _, option := range declaration.OneOf {
			if option.Const == nil || strings.TrimSpace(option.Title) == "" {
				return Field{}, errors.New("each choice needs a string const and a title")
			}
			field.Choices = append(field.Choices, Choice{Value: *option.Const, Title: option.Title})
		}
	}

	switch field.Type {
	case Object:
		field.Properties = declaration.Properties
		return field, nil
	case Array:
		if declaration.Items == nil || declaration.Items.Type == Array {
			return Field{}, errors.New("array items must describe a scalar or an object")
		}
		item, err := declaration.Items.field()

		if err != nil {
			return Field{}, err
		}
		if item.Type == Object && len(item.Properties) == 0 {
			return Field{}, errors.New("object items need properties")
		}

		for _, column := range item.Properties {
			if column.Type == Object || column.Type == Array && column.Items.Type == Object {
				return Field{}, fmt.Errorf("unsupported object column %q", column.Key)
			}
		}
		field.Items = &item
	case String, Boolean, Integer, Number:
	default:
		return Field{}, fmt.Errorf("unsupported setting type %q", field.Type)
	}

	if declaration.Default == nil {
		return field, nil
	}
	var value any

	if err := decodeValue(declaration.Default, &value); err != nil {
		return Field{}, fmt.Errorf("default: %w", err)
	}
	initial, _, isValid := field.normalize(value)

	if !isValid {
		return Field{}, fmt.Errorf("invalid %s default", field.Type)
	}
	field.Default = initial
	return field, nil
}
