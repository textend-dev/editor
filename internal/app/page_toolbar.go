package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// pageTabs 设置和扩展页共用两项水平标签栏，右侧操作由各页面提供。
func pageTabs(first, second func() string, active *ui.Signal[bool], inset float32, actions func()) {
	border := style.BorderColor(style.Palette.Border)
	ui.Row().Style(style.Height(tabRowHeight), style.Width(style.Fill), style.NoShrink(true), style.Background(style.Palette.Surface)).Children(func() {
		tab := func(label func() string, isSecond bool) {
			ui.Row().Label(label).OnClick(func() { active.Set(isSecond) }).Style(
				style.Height(style.Fill), style.PaddingX(inset), style.Align(style.Center), style.Cursor(style.CursorPointer), border,
				style.Dynamic(func() style.Attr {
					if isSecond == active.Get() {
						return style.Of(style.Background(style.Palette.Background), style.BorderWidth(0, 1, 0, 0))
					}
					return style.Of(style.TextColor(style.Palette.TextMuted), style.BorderWidth(0, 1, 1, 0), style.Hover(style.TextColor(style.Palette.Text)))
				}),
			).Children(func() { ui.Text(label) })
		}
		tab(first, false)
		tab(second, true)
		ui.Box().Style(style.Grow(1), style.Height(style.Fill), style.BorderWidth(0, 0, 1, 0), border)

		if actions != nil {
			actions()
		}
	})
}

// pageSearch 让搜索图标与当前页面的分组标题对齐。
func pageSearch(query *ui.Signal[string], label func() string, inset float32, changed, actions func()) *ui.TextInputElement {
	var input *ui.TextInputElement
	ui.Row().Style(style.Height(tabRowHeight), style.NoShrink(true), style.Width(style.Fill), style.PaddingLeft(inset), style.Align(style.Center), style.Gap(6),
		style.BorderWidth(0, 0, 1, 0), style.BorderColor(style.Palette.Border)).Children(func() {
		ui.Icon(iconSearch).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.TextMuted))
		input = ui.TextInputBase(query)
		input.Placeholder(label).Label(label).OnChange(changed).
			Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.TextColor(style.Palette.Text))

		if actions != nil {
			actions()
		}
	})
	return input
}
