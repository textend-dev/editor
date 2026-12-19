package app

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/text"
)

// statusBarHeight 与原型图的状态栏高度一致。
const statusBarHeight = 30

var iconChevronDown = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" d="m6 9 6 6 6-6"/></svg>`))

// statusBar 绘制 30px 的核心状态区。
func (app *App) statusBar() {
	ui.Row().KeepFocus().Style(
		style.Height(statusBarHeight), style.Width(style.Fill), style.Padding(0, 8), style.Gap(4), style.Align(style.Center),
		style.Background(style.Palette.Surface), style.BorderWidth(1, 0, 0, 0), style.BorderColor(style.Palette.Border),
	).Children(func() {
		ui.Box().Style(style.Grow(1))
		ui.Show(func() bool {
			app.window.revision.Get()
			return app.session.activeDoc() != nil
		}, app.statusItems)
	})
}

// statusItems 绑定当前标签的编辑状态，并保留编码和行尾弹窗的锚点。
func (app *App) statusItems() {
	statusStaticItem(func() string {
		app.window.revision.Get()
		doc := app.session.activeDoc()
		if doc == nil {
			return ""
		}
		cursor := doc.Editor.CursorPos()
		return fmt.Sprintf("Ln %d, Col %d", cursor.Line+1, cursor.Col+1)
	})
	encoding := func() string {
		app.window.revision.Get()
		return text.EncodingLabel(app.session.activeDoc())
	}
	eol := ui.NewMemo(func() string {
		app.window.revision.Get()
		doc := app.session.activeDoc()
		if doc == nil {
			return ""
		}
		doc.Editor.Version()
		return text.LineEndingLabel(doc.Editor.Buffer)
	})
	encodingAnchor := statusActionItem(encoding, func() bool { return false },
		func() bool { return app.window.overlay.Get() == overlayEncoding },
		func() { app.toggleStatusPicker(overlayEncoding) })
	eolAnchor := statusActionItem(eol.Get, func() bool { return eol.Get() == "Mixed" },
		func() bool { return app.window.overlay.Get() == overlayEOL },
		func() { app.toggleStatusPicker(overlayEOL) })

	ui.Show(func() bool { return app.window.overlay.Get() == overlayEOL }, func() { app.renderEOLPicker(eolAnchor) })
	ui.Show(func() bool { return app.window.overlay.Get() == overlayEncoding }, func() { app.renderEncodingPicker(encodingAnchor) })

	statusStaticItem(fmt.Sprintf("Spaces: %d", defaultTabSize))
	statusStaticItem("Plain Text")
}

// statusStaticItem 绘制静态不可点击的状态栏项。
func statusStaticItem[V ui.StringValue](label V) {
	ui.Row().Style(style.Height(style.Fill), style.Padding(0, 8), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.FontSize(11), style.TextColor(style.Palette.TextMuted))
	})
}

// statusActionItem 绘制带下拉箭头的状态栏项，主题配色与标签栏统一。
func statusActionItem(label func() string, hasAccent, isSelected func() bool, onClick func()) ui.Element {
	return ui.Row().Label(label).OnClick(onClick).Style(
		style.Height(style.Fill), style.Align(style.Center), style.Gap(3), style.Padding(0, 8), style.Cursor(style.CursorPointer),
		style.Dynamic(func() style.Attr {
			foreground, hover := style.Palette.TextMuted, style.Palette.Text
			background, hoverBackground := style.Transparent, style.Palette.SurfaceHover
			if isSelected() {
				foreground = style.Palette.Text
				background, hoverBackground = style.Palette.Background, style.Palette.Background
			}
			if hasAccent() {
				foreground, hover = style.Palette.Accent, style.Palette.Accent
			}
			return style.Of(style.TextColor(foreground), style.Background(background),
				style.Hover(style.Background(hoverBackground), style.TextColor(hover)))
		}),
	).Children(func() {
		ui.Text(label).Style(style.FontSize(11))
		ui.Icon(iconChevronDown).Style(style.Width(10), style.Height(10))
	})
}
