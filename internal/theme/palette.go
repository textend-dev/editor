package theme

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/textend-dev/editor/internal/syntax"
)

// Definition 记录注册时声明的主题变体。Path 相对扩展根目录，配色只保存在资源文件中。
type Definition struct {
	ID         string
	Name       string
	Appearance string
	Path       string
}

// Load 在注册和首屏恢复时从同一个包内路径读取配色。
func (definition Definition) Load(root *os.Root) (Variant, error) {
	if strings.TrimSpace(definition.ID) == "" || definition.ID == DefaultID || definition.ID == "dark" {
		return Variant{}, fmt.Errorf("invalid or reserved theme id %q", definition.ID)
	}
	if strings.TrimSpace(definition.Name) == "" {
		return Variant{}, fmt.Errorf("theme %q requires a name", definition.ID)
	}
	appearance := mygo.ThemeSource(definition.Appearance)
	var base *ui.Theme

	switch appearance {
	case mygo.ThemeLight:
		base = ui.LightTheme()
	case mygo.ThemeDark:
		base = ui.DarkTheme()
	default:
		return Variant{}, fmt.Errorf("theme %q has invalid appearance %q", definition.ID, definition.Appearance)
	}
	data, err := root.ReadFile(definition.Path)

	if err != nil {
		return Variant{}, err
	}
	variant, err := definition.parse(data, appearance, base)

	if err != nil {
		return Variant{}, fmt.Errorf("%s: %w", definition.Path, err)
	}
	return variant, nil
}

// parse 按依赖顺序应用强调色、界面色、编辑器色和语法样式，不依赖 JSON 字段顺序。
func (definition Definition) parse(data []byte, appearance mygo.ThemeSource, base *ui.Theme) (Variant, error) {
	var groups map[string]map[string]jsontext.Value

	if err := json.Unmarshal(data, &groups); err != nil {
		return Variant{}, err
	}
	if groups == nil {
		return Variant{}, errors.New("expected a palette object")
	}

	for key, fields := range groups {
		if key != "ui" && key != "editor" && key != "syntax" {
			return Variant{}, fmt.Errorf("unknown palette section %q", key)
		}
		if fields == nil {
			return Variant{}, fmt.Errorf("%s: expected an object", key)
		}
	}
	controls := groups["ui"]

	if value, ok := controls["accent"]; ok {
		var accent style.Color

		if err := decodeColor(value, &accent); err != nil {
			return Variant{}, fmt.Errorf("ui.accent: %w", err)
		}
		base = base.WithAccent(accent)
		delete(controls, "accent")
	}
	if err := apply("ui", controls, map[string]any{
		"background": &base.Background, "surface": &base.Surface,
		"surfaceHover": &base.SurfaceHover, "surfacePressed": &base.SurfacePressed,
		"border": &base.Border, "borderStrong": &base.BorderStrong,
		"text": &base.Text, "textMuted": &base.TextMuted,
		"accentHover": &base.AccentHover, "accentPressed": &base.AccentPressed,
		"accentText": &base.AccentText, "inactiveAccent": &base.InactiveAccent,
		"danger": &base.Danger, "warning": &base.Warning, "success": &base.Success,
		"selection": &base.Selection, "focus": &base.Focus, "scrollbar": &base.Scrollbar,
		"inverse": &base.Inverse, "inverseText": &base.InverseText,
	}); err != nil {
		return Variant{}, err
	}
	variant := newVariant(definition.ID, definition.Name, appearance, base)
	colors := variant.Editor

	if err := apply("editor", groups["editor"], map[string]any{
		"background": &colors.Background, "text": &colors.Text,
		"lineNumber": &colors.LineNumber, "activeLineNumber": &colors.ActiveLineNumber,
		"activeLine": &colors.ActiveLine, "activeLineGutter": &colors.ActiveLineGutter,
		"gutterBorder": &colors.GutterBorder, "stickyBorder": &colors.StickyBorder,
		"selection": &colors.Selection, "inactiveSelection": &colors.InactiveSelection,
		"cursor": &colors.Cursor, "matchingBracket": &colors.MatchingBracket, "brackets": &colors.Brackets,
		"match": &colors.Match, "currentMatch": &colors.CurrentMatch, "occurrence": &colors.Occurrence,
		"indentGuide": &colors.IndentGuide, "activeIndentGuide": &colors.ActiveIndentGuide,
		"wrapGuide": &colors.WrapGuide, "whitespace": &colors.Whitespace,
		"error": &colors.Error, "warning": &colors.Warning, "info": &colors.Info, "hint": &colors.Hint,
		"added": &colors.Added, "deleted": &colors.Deleted, "modified": &colors.Modified,
	}); err != nil {
		return Variant{}, err
	}

	for name, value := range groups["syntax"] {
		kind, err := syntax.ParseKind(name)

		if err != nil {
			return Variant{}, err
		}
		var fields map[string]jsontext.Value

		if err := json.Unmarshal(value, &fields); err != nil || fields == nil {
			return Variant{}, fmt.Errorf("syntax.%s: expected a style object", name)
		}
		token := &colors.Tokens[kind]

		if err := apply("syntax."+name, fields, map[string]any{
			"color": &token.Color, "bold": &token.Bold, "italic": &token.Italic,
			"underline": &token.Underline, "strikethrough": &token.Strikethrough,
		}); err != nil {
			return Variant{}, err
		}
	}
	return variant, nil
}

var colorDecoder = json.WithUnmarshalers(json.UnmarshalFunc(decodeColor))

// decodeColor 复用 MyGo 支持的十六进制格式，括号色数组中的每一项也按此解析。
func decodeColor(data []byte, color *style.Color) error {
	var value string

	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	parsed, err := style.ParseHex(value)

	if err != nil {
		return err
	}
	*color = parsed
	return nil
}

// apply 只写入主题允许修改且在文件中出现的字段，显式 false 可以取消默认字形。
func apply(section string, fields map[string]jsontext.Value, targets map[string]any) error {
	for name, value := range fields {
		target, ok := targets[name]

		if !ok {
			return fmt.Errorf("unknown field %s.%s", section, name)
		}
		if value.Kind() == 'n' {
			return fmt.Errorf("%s.%s cannot be null", section, name)
		}
		if err := json.Unmarshal(value, target, colorDecoder); err != nil {
			return fmt.Errorf("%s.%s: %w", section, name, err)
		}
	}
	return nil
}
