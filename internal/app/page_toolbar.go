package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const pageInset = 8

// pageTabs 设置和扩展页共用两项水平标签栏，右侧操作由各页面提供。
func pageTabs(first, second func() string, active *ui.Signal[bool], actions func()) {
	border := style.BorderColor(style.Palette.Border)
	ui.Row().Style(style.Height(controlHeight), style.Width(style.Fill), style.NoShrink(true), style.Background(style.Palette.Surface)).Children(func() {
		tab := func(label func() string, isSecond bool) {
			ui.Row().Label(label).OnClick(func() { active.Set(isSecond) }).Style(
				style.Height(style.Fill), style.PaddingX(pageInset), style.Align(style.Center), style.Cursor(style.CursorPointer), border,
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
func pageSearch(query *ui.Signal[string], label func() string, changed, actions func()) *ui.TextInputElement {
	var input *ui.TextInputElement
	ui.Row().Style(style.Height(controlHeight), style.NoShrink(true), style.Width(style.Fill),
		style.PaddingLeft(pageInset), style.Align(style.Center), style.Gap(6)).Children(func() {
		ui.Icon(iconSearch).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.TextMuted))
		input = ui.TextInputBase(query)
		input.Placeholder(label).Label(label).OnChange(changed).
			Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.FontSize(12), style.TextColor(style.Palette.Text))

		if actions != nil {
			actions()
		}
		searchDivider()
	})
	return input
}

// 底线叠在按钮上方，保留整行点击区域。
func searchDivider() ui.Element {
	return ui.Box().PassThrough(true).Style(style.Position(style.Absolute), style.Left(0), style.Right(0),
		style.Bottom(0), style.Height(1), style.Background(style.Palette.Border))
}
