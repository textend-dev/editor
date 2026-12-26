// Package theme 为原生窗口和编辑器提供固定外观的主题变体。
package theme

import (
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// DefaultID 是首次启动和所选变体不可用时使用的主题 ID。
const DefaultID = "light"

// Variant 的 ID 用于设置持久化，Name 用于菜单和命令面板。
type Variant struct {
	ID         string
	Name       string
	Appearance mygo.ThemeSource
	UI         *ui.Theme
	Editor     *editor.Theme
}

// List 按菜单顺序保存当前进程可用的变体，内置主题排在最前。
type List []Variant

var builtins = List{
	newVariant(DefaultID, "Light", mygo.ThemeLight, ui.LightTheme()),
	newVariant("dark", "Dark", mygo.ThemeDark, ui.DarkTheme()),
}

// newVariant 根据界面配色生成编辑器默认色，并在行号栏内侧保留分隔线。
func newVariant(id, name string, appearance mygo.ThemeSource, base *ui.Theme) Variant {
	colors := editor.DefaultTheme(base)
	colors.GutterBorder = base.Border
	return Variant{ID: id, Name: name, Appearance: appearance, UI: base, Editor: colors}
}

// Builtins 返回内置变体，调用方可在末尾追加已注册的主题。
func Builtins() List {
	return slices.Clone(builtins)
}

// ByID 查找当前可用的变体，找不到时返回内置 Light。
func (list List) ByID(id string) Variant {
	for _, variant := range list {
		if variant.ID == id {
			return variant
		}
	}
	return builtins[0]
}
