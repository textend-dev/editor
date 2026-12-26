package theme

import (
	"os"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// themeRoot 提供与扩展加载时相同的包内文件访问范围。
func themeRoot(t *testing.T) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(t.TempDir())

	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

// TestLoadPalette 验证界面、编辑器和语法样式逐层继承，显式覆盖与 JSON 字段顺序无关。
func TestLoadPalette(t *testing.T) {
	root := themeRoot(t)
	definition := Definition{ID: "night", Name: "Night", Appearance: "dark", Path: "night.json"}
	const palette = `{
		"syntax": {
			"heading": {"bold": false, "underline": true},
			"strong": {"color": "#abc"},
			"comment": {"italic": true, "strikethrough": true}
		},
		"editor": {"text": "#fee", "brackets": ["#123", "#456", "#789", "#abc"]},
		"ui": {"accentHover": "#eff", "background": "#111", "border": "#333", "accent": "#fedcba"}
	}`

	if err := root.WriteFile(definition.Path, []byte(palette), 0600); err != nil {
		t.Fatal(err)
	}
	variant, err := definition.Load(root)

	if err != nil {
		t.Fatal(err)
	}
	if variant.ID != definition.ID || variant.Name != definition.Name || variant.Appearance != mygo.ThemeDark || !variant.UI.Dark {
		t.Fatalf("unexpected variant: %+v", variant)
	}
	base := ui.DarkTheme().WithAccent(style.Hex("#fedcba"))
	colors := variant.Editor

	if variant.UI.AccentHover != style.Hex("#eff") || variant.UI.Focus != base.Focus || colors.Cursor != base.Accent || colors.Selection != base.Selection {
		t.Fatal("explicit colors must override the accent's derived colors")
	}
	if colors.Background != style.Hex("#111") || colors.GutterBorder != style.Hex("#333") || colors.Text != style.Hex("#fee") || variant.UI.Text != base.Text {
		t.Fatal("editor defaults must inherit the UI without changing it")
	}
	if colors.Brackets != [4]style.Color{style.Hex("#123"), style.Hex("#456"), style.Hex("#789"), style.Hex("#abc")} {
		t.Errorf("unexpected brackets: %v", colors.Brackets)
	}
	heading := colors.Tokens[editor.TokenHeading]
	strong := colors.Tokens[editor.TokenStrong]
	comment := colors.Tokens[editor.TokenComment]

	if heading.Bold || !heading.Underline || heading.Color != editor.DefaultTheme(base).Tokens[editor.TokenHeading].Color ||
		!strong.Bold || strong.Color != style.Hex("#abc") || !comment.Italic || !comment.Strikethrough {
		t.Fatalf("unexpected token styles: %+v, %+v, %+v", heading, strong, comment)
	}
	if err := root.WriteFile(definition.Path, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	reloaded, err := definition.Load(root)

	if err != nil || *reloaded.Editor != *Builtins().ByID("dark").Editor || colors.Background != style.Hex("#111") {
		t.Fatalf("reloading must read the current palette independently: %+v, %v", reloaded, err)
	}
}

// TestInvalidPalette 验证无效字段会报告文件位置和具体出错项。
func TestInvalidPalette(t *testing.T) {
	root := themeRoot(t)
	definition := Definition{ID: "day", Name: "Day", Appearance: "light", Path: "day.json"}

	for _, test := range []struct{ data, field string }{
		{`null`, "object"},
		{`{"ui":{},}`, ""},
		{`{"ui":{},"ui":{}}`, "ui"},
		{`{"colors":{}}`, "colors"},
		{`{"appearance":"light"}`, "appearance"},
		{`{"ui":{"accent":"blue"}}`, "ui.accent"},
		{`{"ui":{"fontSize":12}}`, "ui.fontSize"},
		{`{"editor":null}`, "editor"},
		{`{"editor":{"brackets":["#fff"]}}`, "editor.brackets"},
		{`{"editor":{"text":false}}`, "editor.text"},
		{`{"syntax":{"Keyword":{}}}`, "Keyword"},
		{`{"syntax":{"keyword":"#abc"}}`, "syntax.keyword"},
		{`{"syntax":{"keyword":{"color":"#ggg"}}}`, "syntax.keyword.color"},
		{`{"syntax":{"keyword":{"bold":null}}}`, "syntax.keyword.bold"},
		{`{"syntax":{"keyword":{"italic":1}}}`, "syntax.keyword.italic"},
		{`{"syntax":{"keyword":{"font":"Mono"}}}`, "syntax.keyword.font"},
	} {
		if err := root.WriteFile(definition.Path, []byte(test.data), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := definition.Load(root)

		if err == nil || !strings.Contains(err.Error(), definition.Path) || !strings.Contains(err.Error(), test.field) {
			t.Errorf("%s: expected file and field %q, got %v", test.data, test.field, err)
		}
	}
}

// TestInvalidDefinition 验证注册参数和配色文件在恢复时也必须有效。
func TestInvalidDefinition(t *testing.T) {
	root := themeRoot(t)

	for _, test := range []struct{ id, name, appearance, field string }{
		{" ", "Day", "light", "id"},
		{"light", "Day", "light", "id"},
		{"dark", "Night", "dark", "id"},
		{"day", " ", "light", "name"},
		{"day", "Day", "auto", "appearance"},
		{"day", "Day", "light", "missing.json"},
	} {
		definition := Definition{ID: test.id, Name: test.name, Appearance: test.appearance, Path: "missing.json"}
		_, err := definition.Load(root)

		if err == nil || !strings.Contains(err.Error(), test.field) {
			t.Errorf("%+v: expected %q, got %v", definition, test.field, err)
		}
	}
}
