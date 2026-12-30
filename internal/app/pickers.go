package app

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/text"
	"github.com/textend-dev/editor/locales"
)

const pickerColumnGap = 8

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

// pickerBuffer 返回选择器可操作的正文，只有编码和行尾操作需要文档可写。
func (app *App) pickerBuffer(kind overlayKind) *editor.Buffer {
	doc := app.session.activeDoc()

	if doc == nil || doc.Editor.ReadOnly && (kind == overlayEncoding || kind == overlayEOL) {
		return nil
	}
	return doc.Editor.Buffer
}

// toggleStatusPicker 再次点击当前状态项时收起选择器。
func (app *App) toggleStatusPicker(kind overlayKind) {
	if app.window.overlay.Peek() == kind {
		app.closeOverlay()
		return
	}
	if app.pickerBuffer(kind) != nil {
		app.window.overlay.Set(kind)
	}
}

// closeOverlay 关闭浮层并回滚未提交的主题预览。
func (app *App) closeOverlay() {
	app.window.overlay.Set(overlayNone)
	app.applyThemeVariant(app.committedThemeID())
}

// revealOverlayRow 将键盘选中的行滚入补全栏或选择器的视口。
func revealOverlayRow(selected *ui.Signal[int], rows []ui.Element) {
	ui.Watch(selected.Get, func(index, _ int) {
		if index >= 0 && index < len(rows) {
			rows[index].ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
}

// attachPicker 紧贴状态项上方打开选择器，最右侧的语言菜单向左展开。
func (app *App) attachPicker(anchor ui.Element, label func() string, width int, build func(ui.Element)) {
	kind := app.window.overlay.Peek()

	// 缩窄后状态项可能已换到下一行，浮层不能继续留在屏幕上。
	ui.Watch(anchor.InView(ui.InViewOptions{}).Get, func(isVisible, wasVisible bool) {
		if wasVisible && !isVisible && app.window.overlay.Peek() == kind {
			app.closeOverlay()
		}
	})
	align := style.Start

	if kind == overlayLanguage {
		align = style.End
	}
	// MyGo 会把放不下的浮层移到侧栏上方，只有贴边时才共用分隔线。
	size := ui.Current().Size()
	border := func() style.Attr {
		if kind != overlayServers && kind != overlayLanguage {
			return style.BorderWidth(1)
		}
		space := size.Get().Width - app.window.sidebar.slotWidth() - float32(width)
		isRight := app.isSidebarRight()

		switch {
		case space < 0:
			return style.BorderWidth(1)
		case !isRight && (kind == overlayServers || space == 0):
			return style.BorderWidth(1, 1, 1, 0)
		case isRight && (kind == overlayLanguage || space == 0):
			return style.BorderWidth(1, 0, 1, 1)
		default:
			return style.BorderWidth(1)
		}
	}
	ui.AttachTo(anchor, ui.Placement{Side: ui.SideTop, Align: align, EdgeMargin: -1}, func(panel ui.Element) {
		panel.KeepFocus().Role(ui.RoleDialog).Label(label).
			OnFocusLeave(app.closeOverlay).
			OnPressOutside(app.closeOverlay).
			OverlayShortcut(0, ui.KeyEscape, app.closeOverlay).
			Style(style.Width(width), style.Padding(0), style.Background(style.Palette.Surface), style.Dynamic(border), style.BorderColor(style.Palette.Border))
		build(panel)
	})
}

// renderChoicePicker 行尾和语言菜单直接使用对应命令的参数，光标移动时不执行命令。
func (app *App) renderChoicePicker(anchor ui.Element, label func() string, items []paletteItem) {
	initial := 0
	width := 144

	for index, item := range items {
		if item.IsActive {
			initial = index
		}
		width = max(width, pickerLabelWidth(item.Label)+2*pageInset+2)
	}
	selected := ui.NewSignal(initial)
	chosen := ui.NewSelector(selected)
	apply := func(index int) {
		_ = items[index].Run(nil)
		app.closeOverlay()
	}

	app.attachPicker(anchor, label, width, func(panel ui.Element) {
		// 打开时接收键盘导航，关闭时把焦点交回编辑器。
		panel.Focusable().AutoFocus().OverlayShortcut(0, ui.KeyDown, func() {
			advancePickerRow(selected, len(items), 1)
		}).OverlayShortcut(0, ui.KeyUp, func() {
			advancePickerRow(selected, len(items), -1)
		}).OverlayShortcut(0, ui.KeyEnter, func() {
			apply(selected.Peek())
		}).Children(func() {
			ui.ScrollView().Scrollbars(false).Style(style.Width(style.Fill), style.MaxHeight(240), style.Padding(0)).Children(func() {
				rows := make([]ui.Element, len(items))

				for index, item := range items {
					rows[index] = pickerRow(item.Label, item.Doc, item.IsActive,
						func() bool { return chosen.Is(index) }, func() { apply(index) })
				}
				revealOverlayRow(selected, rows)
			})
		})
	})
}

func encodingDescription(name string) string {
	if name == "Unicode" {
		return name
	}
	return locales.Catalog.Say("encoding"+strings.ReplaceAll(name, " ", ""), nil)
}

// 选择器和命令面板都接受分类的英文原名及当前界面显示的译名。
func matchesEncoding(info text.EncodingInfo, filter string) bool {
	contains := func(value string) bool { return strings.Contains(strings.ToLower(value), filter) }

	return filter == "" || contains(info.ID) || contains(info.Description) ||
		info.MatchesAlias(filter) || contains(encodingDescription(info.Description))
}

func (app *App) renderEncodingPicker(anchor ui.Element) {
	currentLabel := text.EncodingLabel(app.session.activeDoc())
	encodings := text.Encodings()
	initial := 0
	width := 204

	for index, encoding := range encodings {
		if encoding.ID == currentLabel {
			initial = index
		}
		labels := pickerLabelWidth(encoding.ID) + pickerLabelWidth(encodingDescription(encoding.Description))
		width = max(width, labels+pickerColumnGap+2*pageInset+2)
	}
	query := ui.NewSignal("")
	selected := ui.NewSignal(initial)
	chosen := ui.NewSelector(selected)
	matches := ui.NewMemoFunc(func() []text.EncodingInfo {
		filter := strings.ToLower(strings.TrimSpace(query.Get()))
		filtered := make([]text.EncodingInfo, 0, len(encodings))

		for _, encoding := range encodings {
			if matchesEncoding(encoding, filter) {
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

	app.attachPicker(anchor, locales.PickerReopenAs, width, func(panel ui.Element) {
		panel.Children(func() {
			ui.Row().Style(
				style.Height(controlHeight), style.Width(style.Fill), style.Padding(0, pageInset), style.Align(style.Center),
				style.Background(style.Palette.Background), style.BorderWidth(0, 0, 1, 0), style.BorderColor(style.Palette.Border),
				style.When(func() bool { return len(matches.Get()) == 0 }, style.BorderColor(style.Transparent)),
			).Children(func() {
				ui.TextInputBase(query).Placeholder(locales.PickerSearchEncodings()).OnChange(func() {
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
				}).Label(locales.PickerSearchEncodings()).AutoFocus().Style(style.Grow(1), style.FontSize(12), style.TextColor(style.Palette.Text))
			})

			ui.ScrollView().Scrollbars(false).Style(style.Width(style.Fill), style.MaxHeight(240), style.Padding(0)).Children(func() {
				ui.Dynamic(func() {
					options := matches.Get()
					rows := make([]ui.Element, len(options))

					for index, encoding := range options {
						rows[index] = pickerRow(encoding.ID, encodingDescription(encoding.Description), encoding.ID == currentLabel,
							func() bool { return chosen.Is(index) }, func() { apply(encoding.ID) })
					}
					revealOverlayRow(selected, rows)
				})
			})
		})
	})
}

// 未选中时，首次按上键从末项开始，下键从首项开始。
func advancePickerRow(selected *ui.Signal[int], count, delta int) {
	if count == 0 {
		return
	}
	index := selected.Peek()

	if index < 0 && delta < 0 {
		index = 0
	}
	selected.Set((index + count + delta) % count)
}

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
		style.Height(controlHeight), style.Width(style.Fill), style.Padding(0, pageInset), style.Gap(pickerColumnGap),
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
			ui.Text(description).Style(style.SingleLine(true), style.FontSize(12), style.TextColor(metaColor), style.Opacity(metaOpacity))
		}
	})
}
