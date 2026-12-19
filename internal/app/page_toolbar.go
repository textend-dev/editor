package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// pageTabs 扩展页的标签栏右侧显示安装入口。
func pageTabs(first func() string, inset float32, actions func()) {
	border := style.BorderColor(style.Palette.Border)
	ui.Row().Style(style.Height(tabRowHeight), style.Width(style.Fill), style.NoShrink(true), style.Background(style.Palette.Surface)).Children(func() {
		ui.Row().Label(first).Style(style.Height(style.Fill), style.PaddingX(inset), style.Align(style.Center), border, style.Background(style.Palette.Background), style.BorderWidth(0, 1, 0, 0)).Children(func() { ui.Text(first) })
		ui.Box().Style(style.Grow(1), style.Height(style.Fill), style.BorderWidth(0, 0, 1, 0), border)

		if actions != nil {
			actions()
		}
	})
}

// pageSearch 让搜索图标与当前页面的分组标题对齐。
func pageSearch(query *ui.Signal[string], label func() string, inset float32, changed, actions func()) {
	ui.Row().Style(style.Height(tabRowHeight), style.NoShrink(true), style.Width(style.Fill), style.PaddingLeft(inset), style.Align(style.Center), style.Gap(6),
		style.BorderWidth(0, 0, 1, 0), style.BorderColor(style.Palette.Border)).Children(func() {
		ui.Icon(iconSearch).Style(style.Width(14), style.Height(14), style.TextColor(style.Palette.TextMuted))
		ui.TextInputBase(query).Placeholder(label).Label(label).OnChange(changed).
			Style(style.Grow(1), style.MinWidth(0), style.FontSize(12), style.TextColor(style.Palette.Text))

		if actions != nil {
			actions()
		}
	})
}
