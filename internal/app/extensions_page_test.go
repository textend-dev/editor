package app

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/marketplace"
	"github.com/textend-dev/editor/locales"
)

// TestInstalledPage 从菜单进入，切到文档后用命令面板返回同一页，搜索不改变计数。
func TestInstalledPage(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	var statuses []extension.Status

	for id, name := range map[string]string{"z": "Alpha", "a": "Beta"} {
		pkg := extension.Package{Manifest: extension.Manifest{PackageName: "textend-extension-" + id, ID: id, Name: name, Version: "1.1.0", Description: "Test " + name}}
		statuses = append(statuses, extension.Status{Installation: extension.Installation{Release: pkg, Source: extension.Release, IsEnabled: id == "z"}})
	}
	app.extensions.statuses.Set(statuses)
	tester := ui.NewTester(app.View, 920, 600)
	defer tester.Close()
	tester.SetSystemMenus(true)
	first := app.session.layout.current()
	action := app.menu().ItemByID("extensions")
	action.Click(action, nil)
	tester.Frame()
	current := app.session.layout.current()
	page := current.content.(*extensionsPage)
	entries := page.results()

	if len(entries) != 2 || entries[0].Selected().Name != "Alpha" || !tester.HasExactText("Installed") || !tester.HasExactText("Marketplace") {
		t.Fatal(tester.Texts())
	}
	if err := tester.Click("Search installed"); err != nil {
		t.Fatal(err)
	}
	tester.Type("bEtA")

	if tester.HasExactText("Alpha") || !tester.HasExactText("Disabled") || !tester.HasExactText("2 installed, 1 enabled") {
		t.Fatal(tester.Texts())
	}
	if err := tester.Click("Add Extension"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(tester.Menu(), []string{locales.ExtensionsInstall(), locales.ExtensionsLoadDevelopment()}) {
		t.Fatal(tester.Menu())
	}
	if err := tester.ChooseMenuItem(locales.ExtensionsLoadDevelopment()); err != nil {
		t.Fatal(err)
	}
	if !dialogs.openOptions.Directory || page.query.Peek() != "bEtA" || app.extensions.isBusy.Peek() {
		t.Fatal("canceling the folder picker changed the search or started a task")
	}
	app.selectTab(first)
	tester.Frame()
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("extensions")
	tester.Key(0, ui.KeyEnter)

	if app.session.layout.current() != current || len(app.session.layout.tabs()) != 2 || !tester.HasExactText("Beta") || tester.HasExactText("Alpha") {
		t.Fatal(tester.Texts())
	}
	if err := tester.RightClick("Test Beta"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasExactText("Uninstall…") || !tester.HasExactText("Enable") || tester.HasExactText("Disable") || tester.HasExactText("Reload") || tester.HasExactText("Settings…") {
		t.Fatal(tester.Texts())
	}
	tester.Key(0, ui.KeyEscape)
	tester.Key(ui.Cmd, ui.KeyW)

	if app.session.layout.current() != first || len(app.session.layout.tabs()) != 1 {
		t.Fatal("closing Extensions also closed or replaced the empty document")
	}
}

// TestInstalledPackageNames 两个包的显示名称相同，右键卸载只影响点中的包。
func TestInstalledPackageNames(t *testing.T) {
	app, dialogs := newTestApp(t)
	dataDir := t.TempDir()

	for _, pkg := range []extension.Manifest{
		{PackageName: "@textend/extension-git", ID: "git", Description: "Official Git"},
		{PackageName: "textend-extension-git", ID: "other-git", Description: "Other Git"},
	} {
		directory := filepath.Join(dataDir, "extensions", pkg.PackageName)

		if err := os.MkdirAll(directory, 0700); err != nil {
			t.Fatal(err)
		}
		manifest := `{"name":"` + pkg.PackageName + `","textend":{"id":"` + pkg.ID + `","name":"Git"},"version":"1.0.0","description":"` + pkg.Description + `"}`
		writeExtensionFile(t, directory, "package.json", manifest)
		writeExtensionFile(t, directory, "index.ts", "")
	}
	app.initExtensions(dataDir)
	defer app.extensions.stop()
	callbacks := extensionCallbacks(app.extensions)
	app.openExtensions(nil)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()

	if !tester.HasExactText("2 installed, 0 enabled") {
		t.Fatal(tester.Texts())
	}
	if err := tester.RightClick("Other Git"); err != nil {
		t.Fatal(err)
	}
	dialogs.confirmResult.Button = 0

	if err := tester.Click("Uninstall…"); err != nil || !app.extensions.isBusy.Peek() {
		t.Fatalf("uninstall: %v, %v", err, tester.Texts())
	}
	receiveExtension(t, callbacks)
	tester.Frame()

	if !tester.HasExactText("Official Git") || tester.HasExactText("Other Git") || !tester.HasExactText("1 installed, 0 enabled") {
		t.Fatal(tester.Texts())
	}
}

// TestInstalledIDConflict 拒绝重复 ID 的包，保留原扩展的启用状态和配置。
func TestInstalledIDConflict(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	host := app.extensions
	defer host.stop()
	callbacks := extensionCallbacks(host)
	const official = "@textend/extension-git"
	dialogs.openPath = releaseArchive(t, extension.Manifest{PackageName: official, ID: "git", Version: "1.0.0"})
	app.installExtension(extension.Release)
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)

	const original = `{"enabled":true}`

	if err := os.MkdirAll(host.settingsDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeExtensionFile(t, host.settingsDir, "git.json", original)
	dialogs.openPath = t.TempDir()
	writeExtensionFile(t, dialogs.openPath, "package.json", `{"name":"textend-extension-git","textend":{"id":"git","name":"Other Git"}}`)
	writeExtensionFile(t, dialogs.openPath, "index.ts", "export {}")
	writeExtensionFile(t, dialogs.openPath, "schema.json", `{"type":"object","properties":{"width":{"type":"integer","title":"Width","default":80}}}`)
	app.installExtension(extension.Development)
	receiveExtension(t, callbacks)
	statuses := host.statuses.Peek()

	if len(statuses) != 1 || statuses[0].Selected().PackageName != official || !statuses[0].IsActive || host.isBusy.Peek() {
		t.Errorf("冲突包进入安装或启用流程：%v", statuses)
	}
	if len(dialogs.errors) != 1 || !strings.Contains(dialogs.errors[0], `ID "git"`) {
		t.Errorf("未提示 ID 冲突：%v", dialogs.errors)
	}
	if data, err := os.ReadFile(host.settingsPath("git")); err != nil || string(data) != original {
		t.Errorf("原扩展配置被改写：%s，%v", data, err)
	}
}

// releaseArchive 按 npm pack 的 package/ 结构创建本地安装包。
func releaseArchive(t *testing.T, pkg extension.Manifest) string {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "example.tar.gz"))

	if err != nil {
		t.Fatal(err)
	}
	compressed := gzip.NewWriter(file)
	archive := tar.NewWriter(compressed)

	for name, contents := range map[string]string{
		"package.json": `{"name":"` + pkg.PackageName + `","textend":{"id":"` + pkg.ID + `","name":"Sample"},"version":"` + pkg.Version + `"}`,
		"index.ts":     `const version: string = "` + pkg.Version + `"`,
	} {
		if err := archive.WriteHeader(&tar.Header{Name: "package/" + name, Size: int64(len(contents)), Mode: 0600}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(contents)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(archive.Close(), compressed.Close(), file.Close()); err != nil {
		t.Fatal(err)
	}
	return file.Name()
}

func writeExtensionFile(t *testing.T, folder, file, contents string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(folder, file), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

// TestInstalledActions 安装后自动启用，切换来源沿用启用选择，两个来源始终共用一行。
func TestInstalledActions(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(filepath.Dir(filepath.Dir(app.settings.Path)))
	callbacks := extensionCallbacks(app.extensions)
	defer app.extensions.stop()
	app.openExtensions(nil)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	tester.SetSystemMenus(true)
	click := func(label string) { clickExtension(t, tester, label) }
	finish := func() {
		t.Helper()

		if !app.extensions.isBusy.Peek() {
			t.Fatalf("action did not start: %v", tester.Texts())
		}
		receiveExtension(t, callbacks)
		tester.Frame()
	}
	add := func(label, path string) {
		t.Helper()
		dialogs.openPath = path
		click(locales.ExtensionsAdd())

		if err := tester.ChooseMenuItem(label); err != nil {
			t.Fatal(err)
		}
		finish()
	}
	add(locales.ExtensionsInstall(), releaseArchive(t, extension.Manifest{PackageName: "@textend/extension-sample", ID: "demo", Version: "1.2.3"}))
	finish()

	if len(dialogs.errors) != 0 {
		t.Fatal(dialogs.errors)
	}
	if dialogs.openOptions.Directory || !slices.Contains(dialogs.openOptions.Filters[0].Extensions, "tgz") || !tester.HasExactText("1.2.3") || !tester.HasExactText("Enabled") {
		t.Fatal(tester.Texts())
	}
	folder := t.TempDir()
	writeExtensionFile(t, folder, "package.json", `{"name":"@textend/extension-sample","textend":{"id":"demo","name":"Local sample"},"description":"Local description","exports":"./main.ts"}`)
	writeExtensionFile(t, folder, "main.ts", `const development: boolean = true`)
	add(locales.ExtensionsLoadDevelopment(), folder)

	if !dialogs.openOptions.Directory || !tester.HasExactText("Development") || !tester.HasExactText("1.2.3") || !tester.HasExactText("1 installed, 1 enabled") {
		t.Fatal(tester.Texts())
	}
	click("Enabled")

	if !tester.HasExactText("Switch to Release") || tester.HasExactText("Uninstall…") || !tester.HasExactText("Disable") || !tester.HasExactText("Reload") {
		t.Fatal(tester.Texts())
	}
	// 暂不交付重载结果，检查两个菜单和市场更新入口是否跟随所选版本。
	page := app.session.layout.current().content.(*extensionsPage)
	listing := marketplace.Listing{Manifest: app.extensions.statuses.Peek()[0].Release.Manifest}
	listing.Version = "1.3.0"
	page.appendResults(marketplace.Page{Items: []marketplace.Listing{listing}, Total: 1})
	checkLoading := func(command string, source extension.Source) {
		t.Helper()
		before := app.extensions.statuses.Peek()[0]
		isRelease := source == extension.Release
		isDevelopment := source == extension.Development
		click(command)

		if tester.HasExactText("Development") != isDevelopment || tester.HasExactText("Local sample") != isDevelopment || tester.HasExactText("Sample") != isRelease {
			t.Fatalf("selection during %s: %v", command, tester.Texts())
		}
		if command == "Reload" || command == "Switch to Release" {
			if err := tester.RightClick("1.2.3"); err != nil {
				t.Fatal(err)
			}
		} else {
			click("Enabled")
		}

		if tester.HasExactText("Switch to Release") != isDevelopment || tester.HasExactText("Switch to Development") != isRelease {
			t.Fatalf("menu during %s: %v", command, tester.Texts())
		}
		for _, label := range []string{"Disable", "Reload", "Unlink Development Folder…"} {
			item, ok := tester.AccessByRole(ui.RoleMenuItem, label)

			if !ok || item.Disabled != (isRelease && label == "Unlink Development Folder…") {
				t.Fatalf("%s during %s: present=%t disabled=%t", label, command, ok, item.Disabled)
			}
		}
		tester.Key(0, ui.KeyEscape)
		click("Marketplace")

		if !tester.HasExactText("Uninstall") || tester.HasExactText("Update to 1.3.0") != isRelease || app.extensions.statuses.Peek()[0] != before {
			t.Fatalf("marketplace or snapshot during %s: %v", command, tester.Texts())
		}
		click("Installed")
		finish()

		if status := app.extensions.statuses.Peek()[0]; status.Source != source || !status.IsActive || status.HasLoadError {
			t.Fatalf("result after %s: %+v", command, status)
		}
		click("Enabled")
	}
	checkLoading("Reload", extension.Development)
	checkLoading("Switch to Release", extension.Release)

	if tester.HasExactText("Development") || !tester.HasExactText("Sample") {
		t.Fatal(tester.Texts())
	}
	checkLoading("Reload", extension.Release)

	if item, ok := tester.AccessByRole(ui.RoleMenuItem, "Unlink Development Folder…"); !ok || item.Disabled {
		t.Fatal("unlink unavailable after release reload")
	}
	checkLoading("Switch to Development", extension.Development)
	checkLoading("Switch to Release", extension.Release)
	click("Disable")
	finish()
	writeExtensionFile(t, folder, "main.ts", `throw new Error("disabled extension ran")`)

	// 在主线程接收切换结果前关闭并重开页面，结果仍应交给当前页面。
	click("Disabled")
	click("Switch to Development")
	tester.Key(ui.Cmd, ui.KeyW)

	if app.session.activeDoc() == nil {
		t.Fatal("the pending switch prevented closing Extensions")
	}
	app.openExtensions(nil)
	tester.Frame()
	finish()

	if !tester.HasExactText("Local sample") || !tester.HasExactText("Disabled") || !tester.HasExactText("1 installed, 0 enabled") || len(dialogs.errors) != 0 {
		t.Fatalf("switched page: %v, %v", tester.Texts(), dialogs.errors)
	}
	settings := filepath.Join(filepath.Dir(app.settings.Path), "extensions", "demo.json")

	if err := os.MkdirAll(filepath.Dir(settings), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	click("Disabled")
	click("Unlink Development Folder…")

	if tester.HasExactText("Uninstalling…") {
		t.Fatal("保留正式版时不应显示卸载进度")
	}
	finish()

	if dialogs.confirmOptions.CheckboxLabel != "" || !tester.HasExactText("Disabled") || tester.HasExactText("Development") {
		t.Fatal(tester.Texts())
	}
	dialogs.confirmResult.Button = 1
	click("Disabled")
	click("Uninstall…")

	if dialogs.confirmOptions.CheckboxLabel == "" || dialogs.confirmOptions.CheckboxChecked || app.extensions.isBusy.Peek() {
		t.Fatalf("unexpected removal: %+v", dialogs.confirmOptions)
	}
	dialogs.confirmResult.Button = 0
	dialogs.confirmResult.CheckboxChecked = true
	click("Disabled")
	click("Uninstall…")
	finish()

	if _, err := os.Stat(settings); !errors.Is(err, os.ErrNotExist) || !tester.HasExactText("No extensions installed") {
		t.Fatalf("settings: %v, page: %v", err, tester.Texts())
	}
	if _, err := os.Stat(filepath.Join(folder, "main.ts")); err != nil {
		t.Fatal(err)
	}
}

// TestInstalledRetry 首次启用失败后用右键重试，重载失败后从状态菜单重试。
func TestInstalledRetry(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	defer app.extensions.stop()
	callbacks := extensionCallbacks(app.extensions)
	app.openExtensions(nil)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	click := func(label string) { clickExtension(t, tester, label) }
	finish := func() {
		receiveExtension(t, callbacks)
		tester.Frame()
	}
	checkOrder := func(first, second string) {
		t.Helper()
		top, hasTop := tester.Find(first)
		bottom, hasBottom := tester.Find(second)

		if !hasTop || !hasBottom || top.Y >= bottom.Y || tester.HasExactText("Enable") {
			t.Fatalf("应先显示 %s 再显示 %s，实际为 %v", first, second, tester.Texts())
		}
	}
	folder := t.TempDir()
	dialogs.openPath = folder
	writeExtensionFile(t, folder, "package.json", `{"name":"textend-extension-retry","textend":{"id":"retry","name":"Retry"},"description":"Retry example"}`)
	writeExtensionFile(t, folder, "index.ts", `throw new Error("enable failure")`)
	app.installExtension(extension.Development)
	finish()
	finish()

	if len(dialogs.errors) != 1 || !strings.Contains(dialogs.errors[0], "enable failure") || !tester.HasExactText("Load Failed") || !tester.HasExactText("1 installed, 0 enabled") {
		t.Fatal(tester.Texts(), dialogs.errors)
	}
	if err := tester.RightClick("Retry example"); err != nil {
		t.Fatal(err)
	}
	if !tester.HasExactText("Enable") || tester.HasExactText("Disable") || tester.HasExactText("Reload") {
		t.Fatal(tester.Texts())
	}
	const validScript = `const active: boolean = true`
	writeExtensionFile(t, folder, "index.ts", validScript)
	click("Enable")
	finish()
	click("Enabled")
	checkOrder("Disable", "Reload")
	writeExtensionFile(t, folder, "index.ts", `throw new Error("reload failure")`)

	if err := os.Mkdir(filepath.Join(folder, "i18n"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeExtensionFile(t, folder, "schema.json", `{"type":"object","properties":{"active":{"type":"boolean","title":"Active","description":"t:hint","default":true}}}`)
	writeExtensionFile(t, folder, "i18n/en.json", `{"hint":"Previous hint"}`)
	click("Reload")
	finish()

	if len(dialogs.errors) != 2 || !strings.Contains(dialogs.errors[1], "reload failure") || !tester.HasExactText("1 installed, 1 enabled") || app.extensions.statuses.Peek()[0].IsActive {
		t.Fatal(tester.Texts(), dialogs.errors)
	}
	click("Load Failed")
	checkOrder("Reload", "Disable")

	// 入口连续失败时，状态不变，但设置声明和私有译文可能都已修改。
	writeExtensionFile(t, folder, "schema.json", `{"type":"object","properties":{"active":{"type":"boolean","title":"Show preview","description":"t:hint","default":true}}}`)
	writeExtensionFile(t, folder, "i18n/en.json", `{"hint":"Preview while typing"}`)
	click("Reload")
	finish()
	click("Load Failed")
	click("Settings…")

	if len(dialogs.errors) != 3 || !tester.HasExactText("Show preview") || !tester.HasExactText("Preview while typing") {
		t.Fatal(tester.Texts(), dialogs.errors)
	}
	app.openExtensions(nil)
	tester.Frame()
	click("Load Failed")
	writeExtensionFile(t, folder, "index.ts", validScript)
	click("Reload")
	finish()

	if len(dialogs.errors) != 3 || !tester.HasExactText("Enabled") || !app.extensions.statuses.Peek()[0].IsActive {
		t.Fatal(tester.Texts(), dialogs.errors)
	}
}

// TestExtensionsSplitCommands 验证菜单和选择器不会把命令交给另一个分屏，关闭后正常归还焦点。
func TestExtensionsSplitCommands(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	pkg := extension.Package{Manifest: extension.Manifest{PackageName: "textend-extension-demo", ID: "demo", Name: "Demo", Description: "Description"}}
	app.extensions.statuses.Set([]extension.Status{{Installation: extension.Installation{Source: extension.Release, Release: pkg}}})
	textTab := app.session.layout.current()
	textTab.document().Editor.Buffer.Set("draft")
	app.openExtensions(nil)
	extensionsTab := app.session.layout.current()
	app.session.layout.split(extensionsTab, textTab, splitRight)
	app.selectTab(textTab)
	tester := ui.NewTester(app.View, 1000, 600)
	defer tester.Close()
	dialogs.closeChoices = []closeChoice{closeDontSave}

	if err := tester.RightClick("Description"); err != nil || !tester.HasExactText("Uninstall…") {
		t.Fatalf("context menu: %v, %v", err, tester.Texts())
	}
	tester.Key(ui.Cmd, ui.KeyS)
	tester.Key(ui.Cmd, ui.KeyW)

	if dialogs.saveDefaultPath != "" || len(dialogs.closeChoices) != 1 || app.session.tabCount() != 2 {
		t.Fatal("document commands escaped the open extension menu")
	}
	tester.Key(0, ui.KeyEscape)
	app.selectTab(textTab)
	tester.Frame()

	if err := tester.Click("UTF-8"); err != nil || app.window.overlay.Peek() != overlayEncoding {
		t.Fatal("missing encoding picker", err)
	}
	action := app.menu().ItemByID("close-tab")
	action.Click(action, nil)
	tester.Frame()

	if app.session.layout.current() != extensionsTab || !tester.Focused(locales.ExtensionsTitle()) || app.window.overlay.Peek() != overlayNone {
		t.Fatal("closed document kept the keyboard focus")
	}
	tester.Key(ui.Cmd, ui.KeyW)

	if app.session.activeDoc() == nil {
		t.Fatal("closing the last UI tab did not open a document")
	}
}

// TestInstalledScroll 切回同一页时保留滚动位置，改变搜索条件后从首条结果开始。
func TestInstalledScroll(t *testing.T) {
	app, _ := newTestApp(t)
	app.initExtensions(t.TempDir())
	var statuses []extension.Status

	for index := range 32 {
		id := strconv.Itoa(index)
		pkg := extension.Package{Manifest: extension.Manifest{PackageName: "textend-extension-" + id, ID: id, Name: "Example " + id}}
		statuses = append(statuses, extension.Status{Installation: extension.Installation{Source: extension.Release, Release: pkg}})
	}
	app.extensions.statuses.Set(statuses)
	textTab := app.session.layout.current()
	app.openExtensions(nil)
	page := app.session.layout.current().content.(*extensionsPage)
	tester := ui.NewTester(app.View, 800, 500)
	defer tester.Close()
	page.scroll.ScrollTo(0, 560)
	tester.Frame()
	position := page.scroll.Y()
	app.selectTab(textTab)
	tester.Frame()
	app.openExtensions(nil)
	tester.Frame()

	if position == 0 || page.scroll.Y() != position {
		t.Fatalf("scroll after remount: %v -> %v", position, page.scroll.Y())
	}
	if err := tester.Click("Search installed"); err != nil {
		t.Fatal(err)
	}
	tester.Type("Example 1")

	if page.scroll.Y() != 0 || !tester.HasExactText("Example 1") {
		t.Fatalf("filtered scroll: %v, %v", page.scroll.Y(), tester.Texts())
	}
}
