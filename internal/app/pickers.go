package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/text"
)

// eolOption 描述行尾选择器中的一个目标行尾。
type eolOption struct {
	Label       string
	Description string
	Ending      string
}

var eolOptions = []eolOption{
	{Label: "LF", Description: "Unix", Ending: "\n"},
	{Label: "CRLF", Description: "Windows", Ending: "\r\n"},
	{Label: "CR", Description: "Classic Mac", Ending: "\r"},
}

// toggleStatusPicker 切换状态栏的编码或行尾弹窗，只允许为可编辑文档打开。
func (app *App) toggleStatusPicker(kind overlayKind) {
	if app.window.overlay.Peek() == kind {
		app.closeOverlay()
		return
	}
	if doc := app.session.activeDoc(); doc != nil && !doc.Editor.ReadOnly {
		app.window.overlay.Set(kind)
	}
}

// closeOverlay 关闭浮层并回滚未提交的主题预览。
func (app *App) closeOverlay() {
	app.window.overlay.Set(overlayNone)
	app.applyThemeVariant(app.committedThemeID())
}

// revealOverlayRow 将键盘选中的行滚入补全栏或编码列表的视口。
func revealOverlayRow(selected *ui.Signal[int], rows []ui.Element) {
	ui.Watch(selected.Get, func(index, _ int) {
		if index >= 0 && index < len(rows) {
			rows[index].ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
}

// attachPicker 在状态项左上方按零间距打开选择器。
func (app *App) attachPicker(anchor ui.Element, label string, width int, build func(ui.Element)) {
	ui.AttachTo(anchor, ui.Placement{Side: ui.SideTop, Align: style.Start, EdgeMargin: -1}, func(panel ui.Element) {
		panel.KeepFocus().Role(ui.RoleDialog).Label(label).
			OnPressOutside(app.closeOverlay).
			OverlayShortcut(0, ui.KeyEscape, app.closeOverlay).
			Style(style.Width(width), style.Padding(0), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border))
		build(panel)
	})
}

// renderEOLPicker 绘制无内边距的行尾选择器。
func (app *App) renderEOLPicker(anchor ui.Element) {
	doc := app.session.activeDoc()
	currentLabel := text.LineEndingLabel(doc.Editor.Buffer)
	initial := 0
	for index, option := range eolOptions {
		if option.Label == currentLabel {
			initial = index
			break
		}
	}
	selected := ui.NewSignal(initial)
	apply := func(index int) {
		app.applyLineEnding(doc, eolOptions[index].Ending)
		app.closeOverlay()
	}

	app.attachPicker(anchor, "Line endings", 144, func(panel ui.Element) {
		// 打开时接收键盘导航，关闭时把焦点交回编辑器。
		panel.Focusable().AutoFocus().OverlayShortcut(0, ui.KeyDown, func() {
			advancePickerRow(selected, len(eolOptions), 1)
		}).OverlayShortcut(0, ui.KeyUp, func() {
			advancePickerRow(selected, len(eolOptions), -1)
		}).OverlayShortcut(0, ui.KeyEnter, func() {
			apply(selected.Peek())
		}).Children(func() {
			for index, option := range eolOptions {
				pickerRow(option.Label, option.Description, option.Label == currentLabel,
					func() bool { return selected.Get() == index }, func() { apply(index) })
			}
		})
	})
}

// renderEncodingPicker 绘制无内边距的编码选择器。
func (app *App) renderEncodingPicker(anchor ui.Element) {
	currentLabel := text.EncodingLabel(app.session.activeDoc())
	encodings := text.Encodings()
	initial := 0
	for index, encoding := range encodings {
		if encoding.ID == currentLabel {
			initial = index
			break
		}
	}
	query := ui.NewSignal("")
	selected := ui.NewSignal(initial)
	matches := ui.NewMemoFunc(func() []text.EncodingInfo {
		filter := query.Get()
		filtered := make([]text.EncodingInfo, 0, len(encodings))
		for _, encoding := range encodings {
			if encoding.Matches(filter) {
				filtered = append(filtered, encoding)
			}
		}
		return filtered
	}, nil)
	apply := func(encodingID string) {
		app.closeOverlay()
		_ = app.applyEncoding(nil, false, encodingID)
		app.invalidateWindow()
	}

	app.attachPicker(anchor, "Reopen as", 204, func(panel ui.Element) {
		panel.Children(func() {
			ui.Row().Style(
				style.Height(tabRowHeight), style.Width(style.Fill), style.Padding(0, tabLabelPadding), style.Align(style.Center),
				style.Background(style.Palette.Background), style.BorderWidth(0, 0, 1, 0), style.BorderColor(style.Palette.Border),
			).Children(func() {
				ui.TextInputBase(query).Placeholder("Search encodings…").OnChange(func() {
					selected.Set(0)
				}).OnTextKey(func(key ui.TextKey) bool {
					if key.Mods != 0 {
						return false
					}
					options := matches.Peek()
					switch key.Key {
					case ui.KeyDown:
						advancePickerRow(selected, len(options), 1)
					case ui.KeyUp:
						advancePickerRow(selected, len(options), -1)
					case ui.KeyEnter:
						if index := selected.Peek(); index < len(options) {
							apply(options[index].ID)
						}
					default:
						return false
					}
					return true
				}).Label("Search encodings…").AutoFocus().Style(style.Grow(1), style.FontSize(12), style.TextColor(style.Palette.Text))
			})

			ui.ScrollView().Scrollbars(false).Style(style.Width(style.Fill), style.MaxHeight(240), style.Padding(0)).Children(func() {
				ui.Dynamic(func() {
					options := matches.Get()
					rows := make([]ui.Element, len(options))
					for index, encoding := range options {
						rows[index] = pickerRow(encoding.ID, encoding.Description, encoding.ID == currentLabel,
							func() bool { return selected.Get() == index }, func() { apply(encoding.ID) })
					}
					revealOverlayRow(selected, rows)
				})
			})
		})
	})
}

// advancePickerRow 在选择器选项间循环移动键盘选中态。
func advancePickerRow(selected *ui.Signal[int], count, delta int) {
	if count > 0 {
		selected.Set((selected.Peek() + count + delta) % count)
	}
}

// pickerRow 绘制编码或行尾选择器中的 30px 整行项。
func pickerRow(name, description string, isActive bool, isSelected func() bool, onClick func()) ui.Element {
	background := style.Background(func() style.Color {
		switch {
		case isActive:
			return style.Palette.Background
		case isSelected():
			return style.Palette.SurfaceHover
		default:
			return style.Palette.Surface
		}
	})
	textColor := style.TextColor(func() style.Color {
		switch {
		case isActive:
			return style.Palette.Accent
		case isSelected():
			return style.Palette.Text
		default:
			return style.Palette.TextMuted
		}
	})
	attrs := []style.Attr{
		style.Height(tabRowHeight), style.Width(style.Fill), style.Padding(0, tabLabelPadding), style.Gap(8),
		style.Align(style.Center), style.Cursor(style.CursorPointer), background, textColor,
	}
	metaColor, metaOpacity := style.Palette.TextMuted, float32(1)
	if isActive {
		metaColor, metaOpacity = style.Palette.Accent, 0.85
	} else {
		attrs = append(attrs, style.Hover(style.Background(style.Palette.SurfaceHover), style.TextColor(style.Palette.Text)))
	}
	return ui.Row().OnClick(onClick).Style(attrs...).Children(func() {
		ui.Text(name).Style(style.SingleLine(true), style.Grow(1), style.FontSize(12))
		if description != "" {
			ui.Text(description).Style(style.SingleLine(true), style.FontSize(11), style.TextColor(metaColor), style.Opacity(metaOpacity))
		}
	})
}
