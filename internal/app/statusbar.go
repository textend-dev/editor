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

const statusItemGap = 4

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
		style.Height(controlHeight), style.Width(style.Fill), style.Align(style.Center),
		style.Background(style.Palette.Surface), style.BorderWidth(1, 0, 0, 0), style.BorderColor(style.Palette.Border),
	).Children(func() {
		app.serverStatus()
		ui.Show(func() bool {
			app.window.revision.Get()
			return app.session.activeDoc() != nil
		}, func() {
			// 从右端的语言模式开始排，放不下的整项换到可视区域之外。
			ui.Row().Style(style.Height(style.Fill), style.Gap(statusItemGap),
				style.Reverse(true), style.Wrap(true), style.Overflow(style.Clip)).Children(app.statusItems)
		}, func() {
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
	label := func() string {
		app.window.revision.Get()

		if doc := app.session.activeDoc(); doc != nil {
			return languageName(doc.Editor.Buffer.Language())
		}
		return ""
	}
	languageAnchor := app.statusActionItem(overlayLanguage, label)
	eol := ui.NewMemo(func() string {
		app.window.revision.Get()
		doc := app.session.activeDoc()

		if doc == nil {
			return ""
		}
		doc.Editor.Version()
		return text.LineEndingLabel(doc.Editor.Buffer)
	})
	eolAnchor := app.statusActionItem(overlayEOL, eol.Get)
	encoding := func() string {
		app.window.revision.Get()
		return text.EncodingLabel(app.session.activeDoc())
	}
	encodingAnchor := app.statusActionItem(overlayEncoding, encoding)
	statusStaticItem(fmt.Sprintf("Spaces: %d", defaultTabSize))
	statusStaticItem(func() string {
		app.window.revision.Get()
		doc := app.session.activeDoc()

		if doc == nil {
			return ""
		}
		cursor := doc.Editor.CursorPos()
		return fmt.Sprintf("Ln %d, Col %d", cursor.Line+1, cursor.Col+1)
	})

	ui.Show(func() bool { return app.window.overlay.Get() == overlayEOL }, func() {
		app.renderChoicePicker(eolAnchor, locales.PickerLineEndings, app.eolArgs(eol.Peek()))
	})
	ui.Show(func() bool { return app.window.overlay.Get() == overlayEncoding }, func() { app.renderEncodingPicker(encodingAnchor) })
	ui.Show(func() bool { return app.window.overlay.Get() == overlayLanguage }, func() {
		page := app.session.layout.current().content.(*textPage)
		ui.DynamicOnFunc(func() []paletteItem {
			return app.languageArgs(page.language())
		}, func(items []paletteItem) {
			app.renderChoicePicker(languageAnchor, locales.PickerLanguage, items)
		}, sameLanguageChoices)
	})
}

// pickerLabelWidth 按实际字体测量，宽度向上取整到偶数像素。
func pickerLabelWidth(label string) int {
	return 2 * int(math.Ceil(float64(ui.ShapeText(label, style.FontSize(12), 0).Width)/2))
}

func statusStaticItem[V ui.StringValue](label V) {
	ui.Row().Style(style.Height(style.Fill), style.Padding(0, 8), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.SingleLine(true), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	})
}

// statusActionItem 绘制带下拉箭头的状态栏项，主题配色与标签栏统一。
func (app *App) statusActionItem(kind overlayKind, label func() string) ui.Element {
	isSelected := func() bool { return app.window.overlay.Get() == kind }
	return ui.Row().Label(label).OnClick(func() { app.toggleStatusPicker(kind) }).Style(
		style.Height(style.Fill), style.Align(style.Center), style.Gap(4), style.Padding(0, 8), style.Cursor(style.CursorPointer),
		style.Dynamic(func() style.Attr {
			foreground, hover := style.Palette.TextMuted, style.Palette.Text
			background, hoverBackground := style.Transparent, style.Palette.SurfaceHover

			if isSelected() {
				foreground = style.Palette.Text
				background, hoverBackground = style.Palette.Background, style.Palette.Background
			}
			if kind == overlayEOL && label() == text.MixedLineEnding {
				foreground, hover = style.Palette.Accent, style.Palette.Accent
			}
			return style.Of(style.TextColor(foreground), style.Background(background),
				style.Hover(style.Background(hoverBackground), style.TextColor(hover)))
		}),
	).Children(func() {
		ui.Text(label).Style(style.SingleLine(true), style.FontSize(12))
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
