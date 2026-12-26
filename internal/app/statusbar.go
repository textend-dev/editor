package app

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/text"
	"github.com/textend-dev/editor/locales"
)

const statusBarHeight = 30

func (app *App) statusBar() {
	// 切到界面页时文档状态项会先卸载，选择器可能收不到失焦通知。
	ui.Watch(func() *editor.Buffer {
		app.window.revision.Get()
		return app.pickerBuffer(app.window.overlay.Get())
	}, func(_, previous *editor.Buffer) {
		if previous != nil && app.window.overlay.Peek() != overlayNone {
			app.closeOverlay()
		}
	})
	ui.Row().KeepFocus().Style(
		style.Height(statusBarHeight), style.Width(style.Fill), style.Gap(4), style.Align(style.Center),
		style.Background(style.Palette.Surface), style.BorderWidth(1, 0, 0, 0), style.BorderColor(style.Palette.Border),
	).Children(func() {
		ui.Box().Style(style.Grow(1))
		ui.Show(func() bool {
			app.window.revision.Get()
			return app.session.activeDoc() != nil
		}, app.statusItems, func() {
			ui.DynamicOn(func() *extensionsPage {
				app.window.revision.Get()
				item := app.session.layout.current()

				if item == nil {
					return nil
				}
				page, _ := item.content.(*extensionsPage)
				return page
			}, func(page *extensionsPage) {
				if page != nil {
					statusStaticItem(page.counts)
				}
			})
		})
	})
}

// statusItems 绑定当前标签的编辑状态，并保留各选择器的锚点。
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
	eolAnchor := statusActionItem(eol.Get, func() bool { return eol.Get() == text.MixedLineEnding },
		func() bool { return app.window.overlay.Get() == overlayEOL },
		func() { app.toggleStatusPicker(overlayEOL) })

	ui.Show(func() bool { return app.window.overlay.Get() == overlayEOL }, func() {
		app.renderChoicePicker(eolAnchor, locales.PickerLineEndings, app.eolArgs(eol.Peek()))
	})
	ui.Show(func() bool { return app.window.overlay.Get() == overlayEncoding }, func() { app.renderEncodingPicker(encodingAnchor) })

	statusStaticItem(fmt.Sprintf("Spaces: %d", defaultTabSize))
	label := func() string {
		app.window.revision.Get()

		if doc := app.session.activeDoc(); doc != nil {
			return languageName(doc.Editor.Buffer.Language())
		}
		return ""
	}
	languageAnchor := statusActionItem(label, func() bool { return false },
		func() bool { return app.window.overlay.Get() == overlayLanguage },
		func() { app.toggleStatusPicker(overlayLanguage) }).
		Style(style.MinWidth(app.languageWidth), style.Justify(style.End))
	ui.Show(func() bool { return app.window.overlay.Get() == overlayLanguage }, func() {
		page := app.session.layout.current().content.(*textPage)
		ui.DynamicOnFunc(func() []paletteItem {
			return app.languageArgs(page.doc.Editor.Buffer.Language())
		}, func(items []paletteItem) {
			app.renderChoicePicker(languageAnchor, locales.PickerLanguage, items)
		}, sameLanguageChoices)
	})
}

// pickerLabelWidth 按实际字体测量，宽度向上取整到偶数像素。
func pickerLabelWidth(label string) int {
	return 2 * int(math.Ceil(float64(ui.ShapeText(label, style.FontSize(12), 0).Width)/2))
}

// languageWidth 按最长语言名预留空间，切换时保持左侧状态项和右侧箭头的位置。
func (app *App) languageWidth() float32 {
	width := 88

	for _, mode := range app.modes {
		width = max(width, pickerLabelWidth(mode.Language.Name)+2*tabLabelPadding+4+12)
	}
	return float32(width)
}

func statusStaticItem[V ui.StringValue](label V) {
	ui.Row().Style(style.Height(style.Fill), style.Padding(0, 8), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	})
}

// statusActionItem 绘制带下拉箭头的状态栏项，主题配色与标签栏统一。
func statusActionItem(label func() string, hasAccent, isSelected func() bool, onClick func()) ui.Element {
	return ui.Row().Label(label).OnClick(onClick).Style(
		style.Height(style.Fill), style.Align(style.Center), style.Gap(4), style.Padding(0, 8), style.Cursor(style.CursorPointer),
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
		ui.Text(label).Style(style.FontSize(12))
		dropdownChevron(isSelected)
	})
}

func dropdownChevron(isOpen func() bool) {
	ui.Icon(iconChevronDown).Style(style.Size(12, 12), style.Rotate(func() float32 {
		if isOpen() {
			return 180
		}
		return 0
	}))
}
