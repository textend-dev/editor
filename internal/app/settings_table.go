package app

import (
	"maps"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/locales"
)

const (
	settingsTableRowHeight = 36
	settingsTableRows      = 4
)

// settingsTable 对象数组整体提交和恢复。编辑单个单元格时只复制该行和外层数组。
func settingsTable(field settingField, value func() any, commit func(any), paneWidth func() float32, label func()) {
	columns := make([]settingField, len(field.Items.Properties))

	for index, column := range field.Items.Properties {
		columns[index] = settingField{Field: column, config: field.config}
	}
	items := func() []any { return value().([]any) }
	count := func() int { return len(items()) }
	scroll := ui.NewScrollState()
	layout := tableLayout(columns, paneWidth, scroll)
	// 单元格按行从 1 编号，-1 表示标题栏的添加按钮。
	focus := ui.NewSignal(0)
	ui.Watch(focus.Get, layout.reveal)
	actions := newArrayActions(items, commit, focus, len(columns))
	add := func() {
		row := make(map[string]any, len(columns))

		for _, column := range columns {
			row[column.Key] = column.Default
		}
		index := count()
		commit(appendArrayItem(items(), row))
		focus.Set(index*len(columns) + 1)
	}
	renderRow := func(index int) {
		hover := ui.NewSignal(false)
		row := ui.Box().Role(ui.RoleRow).OnHover(hover.Set).Style(layout.grid, style.Height(settingsTableRowHeight))
		inactive := func() bool { return !hover.Get() && !row.FocusWithin() }
		actions.bind(row, index)
		row.Children(func() {
			tableEdge(false).Children(func() {
				actions.grip(index).Style(style.When(inactive, style.Opacity(0)))
			})

			for position, column := range columns {
				get := func() any { return items()[index].(map[string]any)[column.Key] }
				set := func(next any) {
					data := items()
					item := maps.Clone(data[index].(map[string]any))
					item[column.Key] = next
					commit(replaceArrayItem(data, index, item))
				}
				layout.cell(position, column.Type).Role(ui.RoleCell).Style(style.PaddingX(4)).Children(func() {
					column.itemTitle = column.itemLabel(index)
					control := tableControl(column, get, set, inactive).FocusBind(focus, index*len(columns)+position+1)

					if len(column.Choices) == 0 {
						actions.shortcuts(control, index)
					}
				})
			}
			tableEdge(true).Children(func() {
				actions.removeButton(index).Style(style.When(inactive, style.Opacity(0)))
			})
		})
	}

	ui.Column().Style(style.Width(style.Fill), style.MinWidth(0)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.MinHeight(controlHeight), style.PaddingLeft(settingsIndent), style.Align(style.Center)).Children(func() {
			label()
			ui.Box().Label(locales.SettingsAddItem).Tooltip(locales.SettingsAddItem).FocusBind(focus, -1).
				OnClick(add).Style(tableButton()).Children(func() {
				ui.Icon(iconPlus).Style(style.Size(14, 14))
			})
		})
		ui.DynamicOn(count, func(length int) {
			if length == 0 {
				ui.Row().Style(style.Height(controlHeight), style.PaddingLeft(controlHeight+12), style.Align(style.Center)).Children(func() {
					ui.Text(locales.SettingsNone).Style(style.FontSize(14), style.TextColor(style.Palette.TextMuted))
				})
				return
			}
			ui.Column().Role(ui.RoleTable).Label(field.title).Description(field.description).TrackScroll(scroll).Style(
				style.Width(style.Fill), style.Height(controlHeight+settingsTableRowHeight*min(length, settingsTableRows)),
				style.Overflow(style.ScrollBoth), style.NoShrink(true),
			).Children(func() {
				layout.header(columns)

				for index := range length {
					renderRow(index)
				}
			})
		})
	})
}

// tableControl 静止时保留原控件的焦点和命中区域，只隐藏底色、图标和复选框。
func tableControl(column settingField, value func() any, commit func(any), inactive func() bool) ui.Element {
	if column.Type == settings.Boolean {
		ui.Row().PassThrough(true).AccessHidden(true).Style(style.Position(style.Absolute), style.Width(style.Fill), style.Height(style.Fill),
			style.Align(style.Center), style.Justify(style.Center), style.Invisible(func() bool { return !inactive() })).Children(func() {
			ui.Text(func() string { return column.valueLabel(value(), "") }).Style(style.FontSize(14))
		})
		return settingControl(column, nil, value, commit, style.When(inactive, style.Opacity(0)))
	}
	return settingControl(column, locales.SettingsNone, value, commit,
		style.When(inactive, style.Background(style.Transparent), style.TextColor(style.Transparent)))
}

// tableColumns 让表头和各行共用网格轨道、固定列与翻页范围。
type tableColumns struct {
	grid    style.Attr
	pinned  func() bool
	width   func() float32
	offsets []float32
	scroll  *ui.ScrollState
}

// tableLayout 用类型决定每列的最小宽度和剩余空间占比，首尾操作区一直保留原有宽度。
func tableLayout(columns []settingField, paneWidth func() float32, scroll *ui.ScrollState) tableColumns {
	tracks := []style.Track{style.Fixed(controlHeight)}
	offsets := make([]float32, len(columns)+1)

	for index, column := range columns {
		track := style.Fr(1).Min(144)

		switch {
		case column.Type == settings.Boolean || column.Type == settings.Integer || column.Type == settings.Number:
			track = style.Fr(0.6).Min(104)
		case len(column.Choices) > 0:
			track = style.Fr(0.8).Min(112)
		case column.Type == settings.Array:
			track = style.Fr(1).Min(176)
		}
		_, _, size, _ := track.Spec()
		offsets[index+1] = offsets[index] + size
		tracks = append(tracks, track)
	}
	tracks = append(tracks, style.Fixed(controlHeight))
	minimum := offsets[len(columns)] + 2*controlHeight
	width := func() float32 { return paneWidth() - 2*pageInset }
	return tableColumns{
		grid:   style.Of(style.Columns(style.Tracks(tracks...)), style.Width(func() float32 { return max(minimum, width()) }), style.NoShrink(true)),
		pinned: func() bool { return paneWidth() >= 560 },
		width:  width, offsets: offsets, scroll: scroll,
	}
}

// step 翻页时扣除两侧操作区和固定列。出现横向滚动时所有列均已收至最小宽度。
func (layout tableColumns) step() float32 {
	room := layout.width() - 2*controlHeight

	if layout.pinned() {
		room -= layout.offsets[1]
	}
	return room
}

// reveal 将键盘焦点留在表头、固定列和操作区之间。添加新行时一并回到最左侧。
func (layout tableColumns) reveal(key, previous int) {
	if key <= 0 {
		return
	}
	count := len(layout.offsets) - 1
	row, column := (key-1)/count, (key-1)%count
	top := float32(row * settingsTableRowHeight)
	bottom := top - (settingsTableRows-1)*settingsTableRowHeight
	x := layout.scroll.X()

	if column == 0 && previous == -1 {
		x = 0
	} else if column != 0 || !layout.pinned() {
		left, right := layout.offsets[column], layout.offsets[column+1]

		if layout.pinned() {
			left -= layout.offsets[1]
		}
		x = min(left, max(x, right-layout.width()+2*controlHeight))
	}
	layout.scroll.ScrollTo(x, min(top, max(layout.scroll.Y(), bottom)))
}

// cell 同一列的表头与数据使用同一个对齐方式和固定位置。
func (layout tableColumns) cell(index int, kind settings.Kind) ui.Element {
	cell := ui.Row().Style(style.Align(style.Center), style.Overflow(style.Clip))

	if index == 0 {
		cell.Style(style.When(layout.pinned, style.Position(style.Sticky), style.Left(controlHeight), style.Background(style.Palette.Background)))
	}

	switch kind {
	case settings.Boolean:
		cell.Style(style.Justify(style.Center))
	case settings.Integer, settings.Number:
		cell.Style(style.Justify(style.End))
	}
	return cell
}

// header 固定在滚动区域顶部，左右翻页仅改变本表的横向位置。
func (layout tableColumns) header(columns []settingField) {
	ui.Box().Role(ui.RoleRow).Style(layout.grid, style.Height(controlHeight), style.Position(style.Sticky), style.Top(0),
		style.ZIndex(2), style.Background(style.Palette.Background), style.TextColor(style.Palette.TextMuted)).Children(func() {
		layout.arrow(false)

		for index, column := range columns {
			layout.cell(index, column.Type).Role(ui.RoleColumnHeader).Label(column.title).Tooltip(column.description).
				Style(style.PaddingX(12)).Children(func() {
				ui.Text(column.title).Style(style.SingleLine(true), style.FontSize(12))
			})
		}
		layout.arrow(true)
	})
}

// arrow 两端没有更多列时隐藏相应的按钮，操作区的宽度不变。
func (layout tableColumns) arrow(isRight bool) {
	label, direction := locales.SettingsPreviousColumns, float32(-1)
	scroll := layout.scroll
	hidden := func() bool { return scroll.X() <= 0 }

	if isRight {
		label, direction = locales.SettingsNextColumns, 1
		hidden = func() bool { return scroll.X() >= scroll.MaxX() }
	}
	tableEdge(isRight).Children(func() {
		ui.Box().Label(label).Tooltip(label).Focusable().Hidden(hidden).Style(tableButton()).OnClick(func() {
			scroll.ScrollTo(scroll.X()+direction*layout.step(), scroll.Y())
		}).Children(func() {
			ui.Icon(iconChevronDown).Style(style.Size(12, 12), style.Rotate(-90*direction))
		})
	})
}

// tableEdge 首尾操作区贴在表格两边，横向滚动时手柄和删除按钮仍可点击。
func tableEdge(isRight bool) ui.Element {
	edge := style.Left(0)

	if isRight {
		edge = style.Right(0)
	}
	return ui.Box().Style(style.Position(style.Sticky), edge, style.ZIndex(1), style.Background(style.Palette.Background),
		style.Align(style.Center), style.Justify(style.Center))
}

// tableButton 添加和翻页按钮共用图标位置与点击区域。
func tableButton() style.Attr {
	return style.Of(style.Size(controlHeight, controlHeight), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center),
		style.Cursor(style.CursorPointer), style.TextColor(style.Palette.TextMuted), style.Hover(style.TextColor(style.Palette.Accent)))
}
