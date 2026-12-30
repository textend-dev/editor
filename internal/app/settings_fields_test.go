package app

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/locales"
)

// TestApplicationSettings 只在测试中遍历 Config，核对实际 JSON 路径、值类型和默认值。
func TestApplicationSettings(t *testing.T) {
	app := New()
	app.settings = settings.New("dark")
	defaults := map[string]any{"": "en"}
	kinds := map[reflect.Kind]settings.Kind{
		reflect.String: settings.String,
		reflect.Int:    settings.Integer,
		reflect.Bool:   settings.Boolean,
	}
	var collect func(reflect.Value, string)
	collect = func(config reflect.Value, prefix string) {
		for index := range config.NumField() {
			key := prefix + config.Type().Field(index).Tag.Get("json")
			value := config.Field(index)

			if value.Kind() == reflect.Struct {
				collect(value, key+".")
			} else {
				defaults[key] = value.Interface()
			}
		}
	}
	collect(reflect.ValueOf(app.settings.Defaults()), "")
	groups := app.applicationSettings()
	page := app.newSettingsPage()
	var titles []string

	for _, group := range groups {
		titles = append(titles, group.label())

		for _, field := range group.fields {
			key := strings.Join(group.path(field.Key), ".")
			want, exists := defaults[key]

			if (field.Key == "locale") != (key == "") {
				t.Fatalf("只有界面语言由 MyGo 保存：%q → %q", field.Key, key)
			}
			if !exists || !field.IsDefault(want) || page.currentValue(group, settingRow{field: field, path: group.path(field.Key)}) != want {
				t.Fatalf("设置 %q 的路径或默认值不匹配，声明为 %#v，配置为 %#v", key, field.Default, want)
			}
			if field.Type != kinds[reflect.TypeOf(want).Kind()] || field.Title == "" {
				t.Fatalf("设置项声明错误：%+v", field)
			}
			for _, label := range []string{field.Title, field.Description} {
				if _, _, ok := locales.Catalog.Message("en", label); label != "" && !ok {
					t.Errorf("设置项 %q 缺少英文文案 %q", field.Key, label)
				}
			}
			delete(defaults, key)
		}
	}

	if len(defaults) != 0 {
		t.Fatalf("以下配置没有对应的设置项：%v", defaults)
	}
	if !slices.Equal(titles, []string{"General", "Editor", "Tabs", "Files"}) {
		t.Fatalf("设置分组顺序错误：%v", titles)
	}
	width := groups[2].fields[1]

	if width.Key != "width" || width.Minimum == nil || *width.Minimum != 1 || width.Suffix != "px" {
		t.Fatalf("标签栏宽度声明错误：%+v", width)
	}
}

// TestSettingChoices 切换语言只改变文案和动态候选，保持已生成的声明与配置值不变。
func TestSettingChoices(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	defer tester.SetLocale("")
	tester.SetLocale("en")
	tester.Key(ui.Cmd, ui.KeyComma)
	english := app.applicationSettings()
	// 模拟恢复设置页后才注册语言包，界面语言仍是英语。
	installChinesePack(t)
	tester.SetLocale("en")
	clickSetting(t, tester, "English")

	if !tester.HasExactText("中文") {
		t.Fatal("设置页打开后加载的语言包没有出现在下拉列表中")
	}
	tester.Key(0, ui.KeyEscape)
	tester.SetLocale("zh")
	chinese := app.applicationSettings()

	if len(english[0].fields[0].Choices) != 1 || len(chinese[0].fields[0].Choices) != 2 {
		t.Fatal("语言选项没有随可用的语言包变化")
	}
	for _, field := range chinese[0].fields {
		items := app.resolvePalette(field.Key+" ", app.paletteContext()).Items

		if len(items) != len(field.Choices) {
			t.Fatalf("%s 候选数量与命令面板不一致", field.Key)
		}

		for index, choice := range field.Choices {
			if choice.Title != items[index].Label {
				t.Errorf("%s 候选 %q 与命令面板 %q 不一致", field.Key, choice.Title, items[index].Label)
			}
		}
	}

	for index, group := range chinese {
		for position, field := range group.fields {
			original := english[index].fields[position]

			if field.Key != original.Key || !field.IsDefault(original.Default) {
				t.Fatalf("切换语言改变了字段或默认值：%+v", field)
			}
			if group.parent != "" && !slices.Equal(field.Choices, original.Choices) {
				t.Errorf("切换语言改变了固定选项：%+v → %+v", original.Choices, field.Choices)
			}
		}
	}
}
