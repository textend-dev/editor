package app

import (
	"fmt"
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/locales"
)

// settingField 在控件上绑定文案，原始声明始终用于配置校验、编辑和恢复。
type settingField struct {
	settings.Field
	config    *extensionSettings
	itemTitle func() string
	finish    func()
}

// settingLabel 只翻译字段标题和说明，应用的选项值和单位保留原文。
func settingLabel(config *extensionSettings, label string) string {
	if config != nil {
		return config.text(label)
	}
	if label == "" {
		return ""
	}
	return locales.Catalog.Say(label, nil)
}

// title 在数组中包含当前行号，其余控件直接显示声明的标题。
func (field settingField) title() string {
	if field.itemTitle != nil {
		return field.itemTitle()
	}
	return settingLabel(field.config, field.Title)
}

// description 与标题共用当前设置项的词典。
func (field settingField) description() string {
	return settingLabel(field.config, field.Description)
}

// itemLabel 为表格单元格和数组元素保留父项的标题与编号，语言切换后原位更新。
func (field settingField) itemLabel(index int) func() string {
	return func() string {
		return locales.SettingsItem(field.title(), strconv.Itoa(index+1))
	}
}

// settingControl 供应用设置、扩展设置和表格单元格共用，读写目标和恢复范围由调用方决定。
func settingControl(field settingField, placeholder func() string, value func() any, commit func(any), attrs ...style.Attr) ui.Element {
	switch field.Type {
	case settings.Array:
		return arrayControl(field, value, commit, attrs...)
	case settings.Boolean:
		checked, save := settingBinding(func() bool { return value().(bool) }, commit)
		box := ui.CheckboxBase(checked).Label(field.title).Description(field.description)
		return box.OnChange(func() { save(checked.Peek()) }).Style(
			style.Size(14, 14), style.Cursor(style.CursorPointer), style.Justify(style.Center),
			style.BorderWidth(1), style.BorderColor(style.Palette.BorderStrong),
			style.Hover(style.BorderColor(style.Palette.Accent)),
			style.Checked(style.BorderColor(style.Palette.Accent), style.Background(style.Palette.Accent)),
		).Style(attrs...).Children(func() {
			ui.Icon(iconCheck).Hidden(func() bool { return !checked.Get() }).
				Style(style.Size(12, 12), style.TextColor(style.Palette.AccentText))
		})
	}
	text, save := settingBinding(func() string { return fmt.Sprint(value()) }, commit)

	if len(field.Choices) != 0 {
		return settingSelect(field, text, save, attrs...)
	}
	var input *ui.TextInputElement
	box := ui.Row().Style(settingControlStyle(), style.Cursor(style.CursorText))
	box.OnClick(func() { input.Focus() }).Children(func() {
		field.affix(field.Prefix)
		input = ui.TextInputBase(text)
		input.Label(field.title).Description(field.description).FocusRing(false).Style(
			style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Overflow(style.Clip),
			style.FontSize(14), style.TextColor(style.Palette.Text),
		)
		field.affix(field.Suffix)
	})
	box.Style(style.When(input.Focused, style.Hover())).Style(attrs...)

	if field.Type == settings.String {
		if placeholder != nil {
			input.Placeholder(placeholder)
		}
		input.OnChange(func() { save(text.Peek()) })

		if field.finish != nil {
			input.OnSubmit(field.finish).OnFocusLeave(field.finish)
			ui.OnCleanup(field.finish)
		}
	} else {
		bindSettingNumber(field.Field, box, input, text, value, save)
	}
	return input.Element
}

// settingBinding 同步外部变化。只在值实际变化时更新控件，提交失败时显示原值。
func settingBinding[T comparable](read func() T, commit func(any)) (*ui.Signal[T], func(any)) {
	var initial T
	local := ui.NewSignal(initial)
	ui.Watch(read, func(next, _ T) { local.Set(next) })
	return local, func(next any) {
		commit(next)
		local.Set(read())
	}
}

// settingControlStyle 使用父列的宽度，悬停和聚焦只变底色。
func settingControlStyle() style.Attr {
	return style.Of(
		style.Width(style.Fill), style.Height(tabRowHeight), style.PaddingX(8), style.Gap(6),
		style.Align(style.Center), style.FontSize(14), style.Overflow(style.Clip),
		style.Background(style.Palette.Surface), style.Hover(style.Background(style.Palette.SurfaceHover)),
		style.FocusWithin(style.Background(style.Palette.Selection)),
	)
}

// affix 只显示前后缀，不把它们放进可编辑文本。
func (field settingField) affix(label string) {
	if label != "" {
		ui.Text(func() string { return field.config.text(label) }).Style(style.MaxWidth(style.Percent(33)), style.SingleLine(true),
			style.NoShrink(true), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
	}
}

// valueLabel 设置值与恢复提示共用显示名，扩展的 t: 标题按自己的词典解析。
func (field settingField) valueLabel(value any, placeholder string) string {
	if isChecked, ok := value.(bool); ok {
		if isChecked {
			return "On"
		}
		return "Off"
	}

	for _, choice := range field.Choices {
		if choice.Value == value {
			return field.config.text(choice.Title)
		}
	}
	if value == "" {
		return placeholder
	}
	return fmt.Sprint(value)
}

// settingPopupStyle 浮层取得焦点后，触发控件仍保持激活外观，优先于表格静止时的样式。
func settingPopupStyle(open *ui.Signal[bool], attrs ...style.Attr) style.Attr {
	return style.Of(settingControlStyle(), style.Cursor(style.CursorPointer), style.TextColor(style.Palette.TextMuted),
		style.Focused(style.Background(style.Palette.Selection)), style.Of(attrs...),
		style.When(open, style.Background(style.Palette.Selection), style.TextColor(style.Palette.TextMuted), style.Hover()))
}

// settingSelect 使用 MyGo 的选择和键盘导航，菜单与输入框共用尺寸。
func settingSelect(field settingField, selected *ui.Signal[string], save func(any), attrs ...style.Attr) ui.Element {
	isOpen := ui.NewSignal(false)
	selectBox := ui.SelectBaseOpen(selected, isOpen)
	title := func() string { return field.valueLabel(selected.Get(), "") }
	trigger := selectBox.Trigger.Label(field.title).Description(field.description).Value(title).FocusRing(false)
	trigger.OnChange(func() { save(selected.Peek()) }).Style(settingPopupStyle(isOpen, attrs...))
	trigger.Children(func() {
		ui.Text(title).TooltipTruncated().Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.TextColor(style.Palette.Text))
		dropdownChevron(isOpen.Get)
	})
	selectBox.Popup(func(panel ui.Element) {
		panel.Style(style.Width(trigger.LayoutBounds().W), style.Padding(0), style.Background(style.Palette.Background),
			style.BorderWidth(1), style.BorderColor(style.Palette.Border))

		for _, choice := range field.Choices {
			label := func() string { return field.config.text(choice.Title) }
			selectBox.Item(choice.Value).Label(label).FocusRing(false).Style(
				style.Height(tabRowHeight), style.Width(style.Fill), style.PaddingX(8), style.Align(style.Center),
				style.Cursor(style.CursorPointer), style.Focused(style.Background(style.Palette.SurfaceHover)),
				style.Checked(style.TextColor(style.Palette.Accent)),
			).Children(func() {
				ui.Text(label).TooltipTruncated().Style(style.FontSize(14), style.SingleLine(true))
			})
		}
	})
	return trigger
}

// bindSettingNumber 允许输入中间态，回车或失焦才提交，取消或校验失败则恢复原值。
func bindSettingNumber(field settings.Field, box ui.Element, input *ui.TextInputElement, text *ui.Signal[string], value func() any, save func(any)) {
	isInvalid := ui.NewMemo(func() bool {
		_, ok := field.ParseNumber(text.Get())
		return !ok
	})
	box.Invalid(isInvalid).Style(style.Dynamic(func() style.Attr {
		colors := ui.Current().Theme()
		return style.Invalid(style.Background(colors.Background.Mix(colors.Danger, 0.19)))
	}))
	input.OnTextKey(func(key ui.TextKey) bool {
		if key.Key != ui.KeyEscape {
			return false
		}
		text.Set(fmt.Sprint(value()))
		return true
	}).OnSubmit(func() { box.Focus() }).Invalid(isInvalid).Style(style.TextAlign(style.End))
	input.OnFocusLeave(func() {
		if next, ok := field.ParseNumber(text.Peek()); ok && next != value() {
			save(next)
		} else {
			text.Set(fmt.Sprint(value()))
		}
	})
}
