package app

import (
	"math"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/locales"
)

// paletteInset 让命令说明、候选项和输入行从同一位置开始。
const paletteInset = 8

func (app *App) openPalette() {
	app.window.overlay.Set(overlayPalette)
}

// renderPalette 在状态栏位置显示命令输入框，补全列表位于它上方。
// Tab 预览只改输入框和选中项，保留手动输入的筛选词。
func (app *App) renderPalette() {
	query := ui.NewSignal("")
	filter := ui.NewSignal("")
	selected := ui.NewSignal(-1)
	context := ui.NewMemo(func() paletteContext {
		app.window.revision.Get()
		return app.paletteContext()
	})
	matches := ui.NewMemoFunc(func() paletteResolution {
		return app.resolvePalette(filter.Get(), context.Get())
	}, nil)
	window := app.window
	window.previewThemeID = func() string {
		index := selected.Peek()
		resolution := matches.Peek()

		if resolution.Command == "theme" && index >= 0 && index < len(resolution.Items) {
			return resolution.Items[index].ID
		}
		return ""
	}
	ui.OnCleanup(func() { window.previewThemeID = nil })
	var input *ui.TextInputElement
	isReplacingQuery := false

	setFilter := func(text string) {
		selected.Set(-1)
		filter.Set(text)
	}
	replaceQuery := func(text string) {
		// ReplaceText 同步触发 OnChange。程序化补全保留其撤销记录，
		// 不触发手动编辑时的筛选和主题回滚。
		isReplacingQuery = true
		input.ReplaceText(0, math.MaxInt, text)
		isReplacingQuery = false
		// 文本已相同时 ReplaceText 不移动光标。SetTextSelection 会把偏移限制在末尾。
		input.SetTextSelection(math.MaxInt, math.MaxInt)
	}
	// 后台注册可能改变候选顺序。同一层内跟随已补全的候选，候选消失时恢复筛选词。
	ui.WatchFunc(matches.Get, func(current, previous paletteResolution) {
		index := selected.Peek()

		if index < 0 || index >= len(previous.Items) {
			return
		}
		// 参数层消失时按完整输入重新匹配，避免把已补全的参数当成无参命令执行。
		if previous.Command != current.Command {
			setFilter(query.Peek())
			return
		}
		key := previous.Items[index].key()

		if index < len(current.Items) && current.Items[index].key() == key {
			return
		}
		next := slices.IndexFunc(current.Items, func(item paletteItem) bool { return item.key() == key })
		selected.Set(next)

		if next < 0 {
			replaceQuery(filter.Peek())
		}
	}, nil)
	advance := func(delta int) {
		resolution := matches.Peek()

		if count := len(resolution.Items); count > 0 {
			index := selected.Peek()

			if index < 0 && delta == -1 {
				index = 0
			}
			index = (index + delta + count) % count
			selected.Set(index)
			item := resolution.Items[index]

			if item.Preview != nil {
				item.Preview()
			}
			text := item.Label

			if resolution.Command != "" {
				text = resolution.Command + " " + text
			}
			replaceQuery(text)
		}
	}
	executeOrDrill := func(resolution paletteResolution, index int) {
		if len(resolution.Items) == 0 {
			return
		}
		if index < 0 || index >= len(resolution.Items) {
			index = 0
		}
		item := resolution.Items[index]

		if item.HasArgs {
			text := item.Label + " "
			replaceQuery(text)
			setFilter(text)
			return
		}
		if item.Run != nil && item.Run(nil) == nil {
			app.closeOverlay()
		}
	}
	handleKey := func(key ui.TextKey) bool {
		switch {
		case key.Key == ui.KeyTab && (key.Mods == 0 || key.Mods == ui.Shift):
			if key.Mods == ui.Shift {
				advance(-1)
			} else {
				advance(1)
			}
		case key.Mods != 0:
			return false
		case key.Key == ui.KeyDown:
			advance(1)
		case key.Key == ui.KeyUp:
			advance(-1)
		case key.Key == ui.KeyEnter:
			index := selected.Peek()
			resolution := matches.Peek()

			if index < 0 && key.Text() != filter.Peek() {
				resolution = app.resolvePalette(key.Text(), context.Peek())
			}
			executeOrDrill(resolution, index)
		default:
			return false
		}
		return true
	}

	// 面板空白区接收点击，防止点击穿透到正文，同时让输入框保留焦点。
	ui.Column().TabStop(false).KeepFocus().
		Role(ui.RoleDialog).
		Label(locales.PaletteTitle).
		OnPressOutside(app.closeOverlay).
		OverlayShortcut(0, ui.KeyEscape, app.closeOverlay).
		Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0)).
		Children(func() {
			description := ui.NewMemo(func() string {
				return matches.Get().description(selected.Get())
			})
			ui.Show(func() bool { return description.Get() != "" }, func() {
				ui.Row().Style(
					style.Height(28), style.PaddingX(paletteInset), style.Align(style.Center),
					style.Background(style.Palette.Background), style.BorderWidth(1, 1, 0, 0), style.BorderColor(style.Palette.Border),
				).Children(func() {
					ui.Text(description).Style(style.SingleLine(true), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				})
			})

			ui.Dynamic(func() {
				resolution := matches.Get()

				if len(resolution.Items) == 0 {
					return
				}
				rows := make([]ui.Element, len(resolution.Items))
				ui.ScrollView().Scrollbars(false).Style(
					style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Height(controlHeight), style.Width(style.Fill),
					style.Background(style.Palette.Surface), style.BorderWidth(1, 0, 0, 0), style.BorderColor(style.Palette.Border),
				).Children(func() {
					for index, item := range resolution.Items {
						rows[index] = paletteRow(item, func() bool { return selected.Get() == index }, func() {
							executeOrDrill(resolution, index)
						})
					}
				})
				revealOverlayRow(selected, rows)
			})

			ui.Row().Style(
				style.Height(controlHeight), style.Width(style.Fill), style.PaddingX(paletteInset), style.Gap(6), style.Align(style.Center),
				style.Background(style.Palette.Background), style.BorderWidth(1, 0, 0, 0), style.BorderColor(style.Palette.Border),
			).Children(func() {
				ui.Text(">").Style(style.FontSize(12), style.FontWeight(style.Semibold), style.TextColor(style.Palette.Accent))
				input = ui.TextInputBase(query).Placeholder(locales.PalettePlaceholder).OnTextKey(handleKey).OnChange(func() {
					if isReplacingQuery {
						return
					}
					setFilter(query.Peek())
					app.applyThemeVariant(app.committedThemeID())
				})
				input.Label(locales.PaletteQuery).AutoFocus().Style(style.Grow(1), style.FontSize(12), style.TextColor(style.Palette.Text))
			})
		})
}

func paletteRow(item paletteItem, isSelected func() bool, onClick func()) ui.Element {
	textColor := style.TextColor(func() style.Color {
		switch {
		case item.IsActive:
			return style.Palette.Accent
		case isSelected():
			return style.Palette.Text
		default:
			return style.Palette.TextMuted
		}
	})
	hover := style.Hover(style.Background(style.Palette.SurfaceHover), style.TextColor(style.Palette.Text))

	if item.IsActive {
		hover = style.Hover(style.Background(style.Palette.SurfaceHover))
	}

	return ui.Row().OnClick(onClick).Style(
		style.Height(controlHeight), style.Shrink(0), style.PaddingX(paletteInset), style.Align(style.Center), style.Cursor(style.CursorPointer),
		style.Background(func() style.Color {
			if isSelected() {
				return style.Palette.SurfaceHover
			}
			return style.Palette.Surface
		}), textColor, hover,
	).Children(func() {
		ui.Text(item.Label).Style(style.SingleLine(true), style.FontSize(12))
	})
}
