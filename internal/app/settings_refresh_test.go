package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/settings"
)

// TestSettingsRefresh 安装顺序靠前的扩展时，保留另一组尚未提交的数字输入。
func TestSettingsRefresh(t *testing.T) {
	app, _ := newTestApp(t)
	host := &extensionHost{
		statuses:    ui.NewSignalFunc([]extension.Status(nil), nil),
		settings:    make(map[string]*extensionSettings),
		settingsDir: t.TempDir(),
	}
	page := app.newSettingsPage()
	page.host = host
	add := func(id, name, title string) extension.Package {
		pkg := extension.Package{Manifest: extension.Manifest{ID: id, PackageName: "@textend/extension-" + id, Name: name}}
		host.settings[pkg.PackageName] = &extensionSettings{
			path:   host.settingsPath(id),
			fields: []settings.Field{{Key: "size", Title: title, Type: settings.Integer, Default: 12}},
			values: ui.NewSignalFunc(map[string]any{"size": 12}, nil),
		}
		return pkg
	}
	minimap := extension.Status{Installation: extension.Installation{
		Source: extension.Release, Release: add("minimap", "Minimap", "Width"),
	}}
	host.statuses.Set([]extension.Status{minimap})
	page.showExtension("minimap")
	tester := ui.NewTester(func() { page.mount() }, 700, 500)
	t.Cleanup(tester.Close)
	clickSetting(t, tester, "Width")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("34")
	git := extension.Status{Installation: extension.Installation{
		Source: extension.Release, Release: add("git", "Git", "History Size"),
	}}
	host.statuses.Set([]extension.Status{minimap, git})
	tester.Frame()
	labels := tester.Texts()
	first := slices.Index(labels, "Git")

	if !tester.Focused("Width") || first < 0 || first >= slices.Index(labels, "Minimap") {
		t.Fatalf("安装扩展后焦点或分组顺序错误：%v", labels)
	}
	tester.Key(0, ui.KeyEnter)
	config := host.settings[minimap.Release.PackageName]

	if got := config.value([]string{"size"}); got != 34 {
		t.Fatalf("输入值丢失，提交后得到 %v", got)
	}
	clickSetting(t, tester, "Restore Width to 12")

	if config.value([]string{"size"}) != 12 {
		t.Fatal("单项恢复未生效")
	}
	minimap.Development = add("minimap", "Minimap", "Preview Width")
	minimap.Source = extension.Development
	host.statuses.Set([]extension.Status{minimap, git})
	tester.Frame()

	if !tester.HasExactText("Preview Width") || tester.HasExactText("Width") {
		t.Fatalf("没有切换到开发版设置：%v", tester.Texts())
	}
	clickSetting(t, tester, "Search settings")
	tester.Type("history")

	if tester.HasExactText("Preview Width") || !tester.HasExactText("History Size") {
		t.Fatal(tester.Texts())
	}
	page.showExtension("minimap")
	tester.Frame()

	if !tester.Focused("Minimap") || !tester.HasExactText("Preview Width") {
		t.Fatalf("定位扩展时没有清除搜索并聚焦分组：%v", tester.Texts())
	}
}
