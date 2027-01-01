package app

import (
	"math"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/locales"
)

// 字段名与搜索文字对齐，缩进包含搜索图标和图文间距。
const settingsIndent = 20

// invalidArray 草稿尚未写完时保留已保存的显示值，禁止把它作为整项写回。
func (group settingGroup) invalidArray(row settingRow) bool {
	return row.field.Type == settings.Array && settingValue(group.arrays(), row.path) == nil
}

// renderGroup 恢复范围只取当前分组声明的叶子，搜索时不提供整组恢复。
func (page *settingsPage) renderGroup(group settingGroup, width func() float32, isUnfiltered bool) {
	// 数组按整项提交。表格和浮层必须用与写入目标相同的正文，不能从旧的配置补回其他行。
	if slices.ContainsFunc(group.rows, func(row settingRow) bool { return row.field.Type == settings.Array }) {
		config := group.config
		draft := ui.NewMemo(func() settingsDraft { return page.draft(config) })
		group.arrays = ui.NewMemoFunc(func() map[string]any {
			if buffer := draft.Get().buffer; buffer != nil {
				return settings.DraftValues([]byte(buffer.String()), config.fields)
			}
			return config.values.Get()
		}, nil).Get
	}
	container := ui.Column().Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(16, 0, 12, 0))
	container.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(20), style.Align(style.Center), style.Gap(8), style.MarginBottom(6)).Children(func() {
			title := ui.Text(group.label).TooltipTruncated().Style(style.SingleLine(true), style.FontWeight(600), style.FontSize(14))

			if group.config != nil {
				title.Focusable().Style(style.Focused(style.TextColor(style.Palette.Accent)))
				ui.Watch(page.target.Get, func(target, _ string) {
					if target == group.id {
						container.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Start})
						title.Focus(ui.FocusOptions{PreventScroll: true})
						page.target.Set("")
					}
				})
			}
			if group.hasLoadError || group.isDisabled {
				status := locales.ExtensionsDisabled

				if group.hasLoadError {
					status = locales.ExtensionsFailed
				}
				ui.Text(status).Style(style.SingleLine(true), style.TextColor(style.Palette.TextMuted))
			}
			if isUnfiltered {
				ui.Box().Style(style.Grow(1))
				ui.Show(func() bool {
					for _, row := range group.rows {
						if !row.field.IsDefault(page.currentValue(group, row)) {
							return true
						}
					}
					return false
				}, func() {
					ui.Text(locales.DialogRestoreDefaults).Focusable().Disabled(func() bool {
						return slices.ContainsFunc(group.rows, group.invalidArray)
					}).OnClick(func() {
						if !page.confirm(group.label()) {
							return
						}
						changes := make([]settings.Change, 0, len(group.rows))

						for _, row := range group.rows {
							changes = append(changes, settings.Change{Path: row.path, Value: row.field.Default})
						}
						page.commit(group.config, changes)
					}).Style(style.SingleLine(true), style.NoShrink(true), style.TextColor(style.Palette.Accent), style.Cursor(style.CursorPointer),
						style.Hover(style.Underline(true)))
				})
			}
		})

		for _, row := range group.rows {
			if len(row.heading) > 0 {
				ui.Text(func() string { return group.heading(row.heading) }).Style(style.Padding(16, 0, 4, settingsIndent),
					style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
			}
			page.renderRow(group, row, width)
		}
	})
}

// renderRow 所有普通行使用同一列宽，窄分屏改为上下排列。布尔项始终贴右。
func (page *settingsPage) renderRow(group settingGroup, row settingRow, width func() float32) {
	field := settingField{Field: row.field, config: group.config}
	value := func() any { return page.currentValue(group, row) }
	commit := func(next any) { page.commit(group.config, []settings.Change{{Path: row.path, Value: next}}) }
	placeholder := locales.SettingsNone

	if group.config == nil && field.Key == "fontFamily" {
		placeholder = func() string { return "System Monospace" }
	}
	isTable := field.Items != nil && field.Items.Type == settings.Object
	isCheck := field.Type == settings.Boolean
	hover := ui.NewSignal(false)
	line := ui.Row().OnHover(hover.Set).Style(style.Width(style.Fill), style.Padding(4, 0, 4, settingsIndent), style.MinHeight(36), style.NoShrink(true))

	if field.Type == settings.Array {
		line.Disabled(func() bool { return group.invalidArray(row) })
	}
	stack := func() bool { return !isCheck && width() < 440 }
	var control ui.Element
	label := func() {
		box := ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2))
		box.Style(style.When(stack, style.Width(style.Fill), style.Grow(0)))
		box.Children(func() {
			ui.Show(func() bool { return !field.IsDefault(value()) }, func() {
				name := func() string {
					var defaultText string

					switch {
					case isTable:
						defaultText = locales.SettingsDefault()
					case field.Type == settings.Array:
						defaultText = field.arrayPreview(field.Default.([]any))
					default:
						defaultText = field.valueLabel(field.Default, placeholder())
					}
					return locales.SettingsRestore(field.title(), defaultText)
				}
				// 在 28px 命中区内将中心移到 15px，与搜索图标对齐。
				ui.Box().Label(name).Tooltip(name).Focusable().FocusRing(false).OnClick(func() { commit(field.Default) }).Style(
					style.Position(style.Absolute), style.Left(-28), style.Top(-4), style.Size(28, 28),
					style.PaddingLeft(2), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer),
					style.TextColor(style.Palette.Accent), style.FocusVisible(style.TextColor(style.Palette.AccentHover)),
				).Children(func() {
					ui.Show(func() bool { return hover.Get() || line.FocusWithin() }, func() {
						ui.Icon(iconRestore).Style(style.Size(14, 14))
					}, func() {
						ui.Box().Style(style.Size(2, 16), style.Background(style.Palette.Accent))
					})
				})
			})
			title := ui.Text(field.title).Style(style.FontSize(14), style.LineHeight(20.0/14))

			if !isTable {
				title.OnClick(func() {
					control.Focus()

					if isCheck {
						commit(!value().(bool))
					}
				}).Style(style.Cursor(style.CursorPointer))
			}
			if field.Description != "" {
				ui.Text(field.description).Style(style.TextColor(style.Palette.TextMuted), style.FontSize(12), style.LineHeight(1.5))
			}
		})
	}

	if isTable {
		line.Style(style.PaddingLeft(0)).Children(func() {
			settingsTable(field, value, commit, width, label)
		})
		return
	}
	line.Style(style.Gap(16), style.Align(style.Center),
		style.When(stack, style.Direction(style.Vertical), style.Gap(6), style.Align(style.Start))).Children(func() {
		label()

		if isCheck {
			control = settingControl(field, placeholder, value, commit)
			return
		}
		ui.Box().Style(style.NoShrink(true), style.Width(func() float32 {
			return min(240, max(200, float32(math.Round(float64(width())/6)*2)))
		}), style.When(stack, style.Width(style.Fill))).Children(func() {
			edit := commit
			isArguments := field.Key == "arguments" && field.Items != nil && field.Items.Type == settings.String

			if group.config != nil && len(row.path) == 1 && isArguments {
				edit, field.finish = page.serverArguments(group.config, commit)
			}
			control = settingControl(field, placeholder, value, edit)
		})
	})
}
