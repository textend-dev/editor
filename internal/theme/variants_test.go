package theme

import (
	"reflect"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// TestVariantsAndFallback 验证内置变体采用 MyGo 配色，未注册的主题先显示 Light。
func TestVariantsAndFallback(t *testing.T) {
	variants := Builtins()

	if len(variants) != 2 || variants[0].ID != DefaultID || variants.ByID("unavailable") != variants[0] {
		t.Fatalf("unexpected built-ins or fallback: %+v", variants)
	}

	for index, expected := range []struct {
		id, name string
		source   mygo.ThemeSource
		colors   *ui.Theme
	}{
		{"light", "Light", mygo.ThemeLight, ui.LightTheme()},
		{"dark", "Dark", mygo.ThemeDark, ui.DarkTheme()},
	} {
		variant := variants.ByID(expected.id)

		if variant != variants[index] || variant.Name != expected.name || variant.Appearance != expected.source || !reflect.DeepEqual(variant.UI, expected.colors) {
			t.Fatalf("ByID(%q) = %+v", expected.id, variant)
		}
		if variant.Editor.GutterBorder != variant.UI.Border || variant.Editor.ActiveLineNumber == variant.Editor.LineNumber {
			t.Errorf("%s must show the gutter border and highlight the current line number", expected.id)
		}
	}
	custom := Variant{ID: "custom"}
	variants = append(variants, custom)

	if variants.ByID(custom.ID) != custom || Builtins().ByID(custom.ID) != variants[0] || List(nil).ByID("dark") != variants[0] {
		t.Fatal("theme lookup must only search the supplied list and otherwise return Light")
	}
}
