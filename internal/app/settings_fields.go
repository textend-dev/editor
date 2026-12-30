package app

import (
	"slices"
	"strings"

	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/locales"
)

// settingGroup 按设置页的显示顺序组织字段。parent 是配置中的父对象键。
type settingGroup struct {
	id           string
	isDisabled   bool
	hasLoadError bool
	config       *extensionSettings
	arrays       func() map[string]any
	rows         []settingRow
	title        string
	parent       string
	fields       []settings.Field
}

// path 返回分段的 JSON 路径。界面语言由 MyGo 保存，没有 JSON 路径。
func (group settingGroup) path(key string) []string {
	if group.config != nil {
		return []string{key}
	}
	if group.parent != "" {
		return []string{group.parent, key}
	}
	if key == "locale" {
		return nil
	}
	return []string{key}
}

// label 应用分组按当前语言显示，扩展名沿用清单中的原文。
func (group settingGroup) label() string {
	if group.config != nil {
		return group.title
	}
	return locales.Catalog.Say(group.title, nil)
}

// applicationSettings 只存消息键，避免切换语言时 ui.For 重建正在编辑的控件。
func (app *App) applicationSettings() []settingGroup {
	defaults := app.settings.Defaults()
	variants := app.themes
	themes := make([]settings.Choice, 0, len(variants))

	for _, variant := range variants {
		themes = append(themes, settings.Choice{Value: variant.ID, Title: variant.Name})
	}
	return []settingGroup{
		{
			id: "general", title: "settingsGeneral",
			fields: []settings.Field{
				{
					Key: "locale", Type: settings.String, Title: "menuLanguage",
					Default: locales.Catalog.Source(), Choices: localeChoices(),
				},
				{
					Key: "theme", Type: settings.String, Title: "menuTheme",
					Default: defaults.Theme, Choices: themes,
				},
			},
		},
		{
			title: "settingsEditor", parent: "editor",
			fields: []settings.Field{
				{
					Key: "fontFamily", Type: settings.String, Title: "settingsFontFamily",
					Default: defaults.Editor.FontFamily,
				},
				{
					Key: "lineNumbers", Type: settings.String, Title: "settingsLineNumbers",
					Default: defaults.Editor.LineNumbers, Choices: settings.LineNumbers(),
				},
				{
					Key: "noScrollPastEnd", Type: settings.Boolean, Title: "settingsNoScrollPastEnd",
					Description: "settingsNoScrollPastEndDescription",
					Default:     defaults.Editor.NoScrollPastEnd,
				},
			},
		},
		{
			title: "settingsTabs", parent: "tabs",
			fields: []settings.Field{
				{
					Key: "position", Type: settings.String, Title: "settingsPosition",
					Default: defaults.Tabs.Position, Choices: settings.TabPositions(),
				},
				{
					Key: "width", Type: settings.Integer, Title: "settingsWidth",
					Description: "settingsWidthDescription",
					Default:     defaults.Tabs.Width, Minimum: new(settings.MinTabWidth), Suffix: "px",
				},
			},
		},
		{
			title: "settingsFiles", parent: "files",
			fields: []settings.Field{
				{
					Key: "hotExit", Type: settings.String, Title: "settingsHotExit",
					Description: "settingsHotExitDescription",
					Default:     defaults.Files.HotExit, Choices: settings.HotExitModes(),
				},
			},
		},
	}
}

// settingRow 保留完整配置路径，标题只用于显示和搜索。
type settingRow struct {
	field   settings.Field
	path    []string
	heading []string
}

// heading 在显示或搜索时才拼接译文，切换语言不改变分组和行的身份。
func (group settingGroup) heading(titles []string) string {
	var label strings.Builder

	for index, title := range titles {
		if index > 0 {
			label.WriteString(" › ")
		}
		label.WriteString(group.config.text(title))
	}
	return label.String()
}

// filter 有标题的对象单独成节，省略标题的对象并入当前节。每节只保留命中的设置。
func (group *settingGroup) filter(query string) {
	contains := func(value string) bool { return strings.Contains(strings.ToLower(value), query) }
	matches := func(field settings.Field) bool {
		return contains(field.Key) || contains(settingLabel(group.config, field.Title)) || contains(settingLabel(group.config, field.Description))
	}
	isGroupMatch := query == "" || contains(group.label()) || contains(group.id) || contains(group.parent)
	sections := make([][]settingRow, 1)
	var visit func([]settings.Field, []string, []string, int)
	visit = func(fields []settings.Field, parent, heading []string, section int) {
		isSectionMatch := isGroupMatch || contains(group.heading(heading))

		for _, field := range fields {
			path := group.path(field.Key)

			if parent != nil {
				path = append(slices.Clip(parent), field.Key)
			}
			if field.Type == settings.Object {
				child, title := section, heading

				if field.Title != "" {
					child = len(sections)
					sections = append(sections, nil)

					title = append(slices.Clip(heading), field.Title)
				}
				visit(field.Properties, path, title, child)
				continue
			}
			if !isSectionMatch && !contains(strings.Join(path, ".")) && !matches(field) {
				if field.Items == nil || !slices.ContainsFunc(field.Items.Properties, matches) {
					continue
				}
			}
			row := settingRow{field: field, path: path}

			if len(sections[section]) == 0 {
				row.heading = heading
			}
			sections[section] = append(sections[section], row)
		}
	}
	visit(group.fields, nil, nil, 0)
	group.rows = slices.Concat(sections...)
}
