package app

import (
	"encoding/json/v2"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/locales"
)

// arrayPreview 只为预览拼接文字，含分隔符或首尾空白的字符串加引号以免混淆。
func (field settingField) arrayPreview(items []any) string {
	if len(items) == 0 {
		return locales.SettingsNone()
	}
	labels := make([]string, len(items))
	item := settingField{Field: *field.Items, config: field.config}

	for index, value := range items {
		label := item.valueLabel(value, "")

		if label == "" || strings.ContainsAny(label, ",\"\r\n") || label != strings.TrimSpace(label) {
			quoted, _ := json.Marshal(label)
			label = string(quoted)
		}
		labels[index] = label
	}
	return strings.Join(labels, ", ")
}

// appendArrayItem 让新数组独占底层切片，避免修改默认值。
func appendArrayItem(items []any, value any) []any {
	return append(slices.Clip(items), value)
}

// replaceArrayItem 只替换对应项，元素相同时仍按位置区分。
func replaceArrayItem(items []any, index int, value any) []any {
	next := slices.Clone(items)
	next[index] = value
	return next
}

// arrayActions 由同一数组的所有行共享，限制拖拽范围并复用表格和浮层的操作。
type arrayActions struct {
	move   func(from, to int)
	remove func(index int)
}

// newArrayActions 按行从 1 开始编号单元格，-1 表示添加按钮。浮层按单列表格处理。
func newArrayActions(items func() []any, commit func(any), focus *ui.Signal[int], columns int) *arrayActions {
	return &arrayActions{
		move: func(from, to int) {
			if to < 0 || to >= len(items()) {
				return
			}
			column := max(0, focus.Peek()-1) % columns
			focus.Set(to*columns + column + 1)
			// 数字框失焦时才提交，移动前先让修改落到原行。
			ui.Flush()

			// MyGo 使用插入位置，向下拖动时插到目标行后。
			if to > from {
				to++
			}
			commit(ui.MoveItems(items(), []int{from}, to))
		},
		remove: func(index int) {
			next := slices.Delete(slices.Clone(items()), index, index+1)
			commit(next)

			if len(next) == 0 {
				focus.Set(-1)
			} else {
				focus.Set(min(index, len(next)-1)*columns + 1)
			}
		},
	}
}

type arrayDrag struct {
	owner *arrayActions
	index int
}

// grip 仅手柄可拖动，输入框仍然能正常选取文字。
func (actions *arrayActions) grip(index int) ui.Element {
	label := func() string { return locales.SettingsMoveItem(strconv.Itoa(index + 1)) }
	return ui.Box().Drag(arrayDrag{actions, index}).Label(label).Tooltip(func() string { return label() + " (Alt + ↑ / ↓)" }).Style(
		style.Size(tabRowHeight, tabRowHeight), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center),
		style.Cursor(style.CursorGrab), style.TextColor(style.Palette.TextMuted), style.Hover(style.TextColor(style.Palette.Text)),
	).Children(func() { ui.Icon(iconGrip).Style(style.Size(tabIconSize, tabIconSize)) })
}

// removeButton 在行尾保留固定命中区域。
func (actions *arrayActions) removeButton(index int) ui.Element {
	label := func() string { return locales.SettingsRemoveItem(strconv.Itoa(index + 1)) }
	return ui.Box().Focusable().Label(label).Tooltip(label).OnClick(func() { actions.remove(index) }).Style(
		style.Size(tabRowHeight, tabRowHeight), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center),
		style.Cursor(style.CursorPointer), style.TextColor(style.Palette.TextMuted), style.Hover(style.TextColor(style.Palette.Text)),
	).Children(func() { ui.Icon(iconClose).Style(style.Size(tabIconSize, tabIconSize)) })
}

// bind 拖放和键盘移动使用同一行号，向上移动画上边线，向下移动画下边线。
func (actions *arrayActions) bind(row ui.Element, index int) {
	from := index
	row.OnDragOver(func(source arrayDrag, isOver bool) {
		from = index

		if isOver && source.owner == actions {
			from = source.index
		}
		row.Repaint()
	}).DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
		if from == index {
			return
		}
		if from < index {
			bounds.Y += bounds.H - 2
		}
		bounds.H = 2
		painter.Fill(bounds, style.Palette.Accent, 0)
	}).OnDrop(func(source arrayDrag, _ ui.Point) {
		if source.owner == actions && source.index != index {
			actions.move(source.index, index)
		}
	})
	actions.shortcuts(row, index)
}

// shortcuts 输入框优先处理方向键，调序快捷键须直接挂到取得焦点的元素上。
func (actions *arrayActions) shortcuts(control ui.Element, index int) {
	control.OnShortcut(ui.Alt, ui.KeyUp, func() { actions.move(index, index-1) }).
		OnShortcut(ui.Alt, ui.KeyDown, func() { actions.move(index, index+1) })
}

// arrayControl 将数组预览固定为一行，编辑浮层跟随控件的宽度和位置。
func arrayControl(field settingField, value func() any, commit func(any), attrs ...style.Attr) ui.Element {
	items := func() []any { return value().([]any) }
	preview := func() string { return field.arrayPreview(items()) }
	isOpen := ui.NewSignal(false)
	anchor := ui.Row().Focusable().FocusRing(false).Label(field.title).Description(field.description).Value(preview).
		OnClick(func() { isOpen.Set(!isOpen.Peek()) }).Style(settingPopupStyle(isOpen, attrs...)).Children(func() {
		ui.Text(preview).TooltipTruncated().Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true),
			style.TextColor(style.Palette.Text), style.When(func() bool { return len(items()) == 0 }, style.TextColor(style.Palette.TextMuted)))
		ui.Icon(iconMore).Style(style.Size(tabIconSize, tabIconSize), style.NoShrink(true))
	})

	if field.Items.Type == settings.Integer || field.Items.Type == settings.Number {
		// 点击浮层外时 MyGo 会先卸载输入框，提前移交焦点才能提交正在编辑的数字。
		ui.Watch(isOpen.Get, func(open, wasOpen bool) {
			if wasOpen && !open {
				anchor.Focus(ui.FocusOptions{PreventScroll: true})
			}
		})
	}
	ui.PopoverBase(anchor, isOpen, func(panel ui.Element) {
		if field.finish != nil {
			ui.OnCleanup(field.finish)
		}
		panel.Style(style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Border))
		arrayEditor(field, items, commit)
	}, ui.Placement{MatchWidth: true, EdgeMargin: -1})
	return anchor
}

// newArrayItem 优先使用声明的默认值，缺省时选取符合类型及约束的初值。
func newArrayItem(field settings.Field) any {
	if field.Default != nil {
		return field.Default
	}
	if len(field.Choices) > 0 {
		return field.Choices[0].Value
	}
	minimum := 0

	if field.Minimum != nil {
		minimum = max(0, *field.Minimum)
	}

	switch field.Type {
	case settings.Boolean:
		return false
	case settings.Integer:
		return minimum
	case settings.Number:
		return float64(minimum)
	default:
		return ""
	}
}

// arrayEditor 在调序后将目标行滚入视口。
func arrayEditor(field settingField, items func() []any, commit func(any)) {
	count := func() int { return len(items()) }
	focus := ui.NewSignal(1)

	if ui.Untrack(count) == 0 {
		focus.Set(-1)
	}
	actions := newArrayActions(items, commit, focus, 1)
	window := ui.Current().Size()
	ui.Column().Style(style.Width(style.Fill), style.Overflow(style.Scroll), style.Height(func() float32 {
		return min(float32(count()*tabRowHeight), 180, window.Get().Height*0.32)
	})).Children(func() {
		ui.DynamicOn(count, func(length int) {
			for index := range length {
				row := ui.Row().Style(style.Width(style.Fill), style.Height(tabRowHeight), style.NoShrink(true), style.Align(style.Center),
					style.Hover(style.Background(style.Palette.SurfaceHover)), style.FocusWithin(style.Background(style.Palette.Selection)))
				actions.bind(row, index)
				row.Children(func() {
					actions.grip(index)
					ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center)).Children(func() {
						item := settingField{Field: *field.Items, config: field.config, itemTitle: field.itemLabel(index)}
						control := settingControl(item, nil, func() any { return items()[index] }, func(value any) {
							commit(replaceArrayItem(items(), index, value))
						}, style.Background(style.Transparent), style.PaddingX(0))
						control.FocusBind(focus, index+1)
						ui.Watch(control.Focused, func(isFocused, _ bool) {
							if isFocused {
								row.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true})
							}
						})

						if len(item.Choices) == 0 {
							actions.shortcuts(control, index)
						}
					})
					actions.removeButton(index)
				})
			}
		})
	})
	ui.Row().Label(locales.SettingsAddItem).FocusBind(focus, -1).Style(
		style.Width(style.Fill), style.Height(tabRowHeight), style.Align(style.Center), style.Gap(8), style.PaddingX(8),
		style.TextColor(style.Palette.Accent), style.Cursor(style.CursorPointer), style.FontSize(12),
		style.When(func() bool { return count() > 0 }, style.BorderWidth(1, 0, 0, 0), style.BorderColor(style.Palette.Border)),
		style.Hover(style.Background(style.Palette.SurfaceHover)),
	).OnClick(func() {
		next := appendArrayItem(items(), newArrayItem(*field.Items))
		commit(next)
		focus.Set(len(next))
	}).Children(func() {
		ui.Icon(iconPlus).Style(style.Size(tabIconSize, tabIconSize))
		ui.Text(locales.SettingsAddItem)
	})
}
