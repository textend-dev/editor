package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/extension"
)

const testThemePackage = "@textend/extension-theme-ayu"

// installTestTheme 从开发目录安装并执行真实的后台入口，分别交付安装和启用结果。
func installTestTheme(t *testing.T, app *App, dialogs *fakeDialogs, callbacks <-chan func()) string {
	t.Helper()
	folder := t.TempDir()
	writeExtensionFile(t, folder, "package.json", `{"name":"@textend/extension-theme-ayu","textend":{"id":"ayu","name":"Ayu"},"exports":"./main.ts"}`)
	writeExtensionFile(t, folder, "main.ts", `import { defineTheme } from "@textend/core"
		defineTheme({ id: "ayu-mirage", name: "Ayu Mirage", appearance: "dark", src: import.meta.resolve("./colors.json") })`)
	writeExtensionFile(t, folder, "colors.json", `{"ui":{"background":"#123"},"syntax":{"keyword":{"color":"#fed","bold":true}}}`)
	app.extensions.run("", manageExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		return loader.Add(ctx, folder, extension.Development)
	}, func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)
	return folder
}

// TestExtensionTheme 菜单、命令和设置共用变体。主题不会给纯文本安装分词规则。
func TestExtensionTheme(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	defer app.extensions.stop()
	callbacks := extensionCallbacks(app.extensions)
	doc := app.session.activeDoc()
	const draft = "const greeting = 'hello'"
	doc.Editor.Buffer.Set(draft)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	app.openPalette()
	tester.Frame()
	tester.Type("theme ")
	folder := installTestTheme(t, app, dialogs, callbacks)
	tester.Frame()
	item := app.menu().ItemByID("theme-ayu-mirage")

	if item == nil || item.Label != "Ayu Mirage" || !tester.HasExactText(item.Label) {
		t.Fatalf("主题列表不同步：%+v, %v", item, tester.Texts())
	}
	tester.Key(ui.Shift, ui.KeyTab)

	if app.window.theme.ID != "ayu-mirage" || app.committedThemeID() != "light" || !app.menu().ItemByID("theme-light").IsChecked() {
		t.Fatal("预览改变了配置或菜单勾选")
	}
	tester.Key(0, ui.KeyEscape)

	if app.window.theme.ID != "light" {
		t.Fatal("取消预览后未恢复内置主题")
	}
	item.Click(item, nil)
	tester.Frame()
	keyword := doc.Editor.Theme.Tokens[editor.TokenKeyword]

	if app.committedThemeID() != "ayu-mirage" || app.window.theme.Appearance != mygo.ThemeDark || !keyword.Bold || keyword.Color != style.Hex("#fed") {
		t.Fatal("未应用扩展主题的外观和语法样式")
	}
	if doc.Editor.Buffer.Language() != nil || len(doc.Editor.SemanticTokens) != 0 || !tester.HasExactText("Plain Text") {
		t.Fatal("只有主题时文档必须保持纯文本")
	}
	reload := func() {
		app.extensions.run(testThemePackage, reloadExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
			return testThemePackage, loader.Reload(ctx, testThemePackage)
		}, func(err error) {
			if err != nil {
				dialogs.errors = append(dialogs.errors, err.Error())
			}
		})
		receiveExtension(t, callbacks)
	}
	writeExtensionFile(t, folder, "colors.json", `{"ui":{"background":"#321"}}`)
	reload()

	if app.window.theme.UI.Background != style.Hex("#321") || doc.Editor.Theme.Background != style.Hex("#321") {
		t.Fatal("同一主题 ID 重载后未更新界面或编辑器")
	}
	saved, err := os.ReadFile(app.settings.Path)

	if err != nil {
		t.Fatal(err)
	}
	checkFallback := func() {
		t.Helper()
		disk, err := os.ReadFile(app.settings.Path)

		if err != nil || string(disk) != string(saved) || app.committedThemeID() != "ayu-mirage" || app.window.theme.ID != "light" ||
			!app.menu().ItemByID("theme-light").IsChecked() || app.menu().ItemByID("theme-ayu-mirage") != nil {
			t.Fatalf("主题不可用时应显示 Light 并保留选择：%s, %v", disk, err)
		}
	}
	writeExtensionFile(t, folder, "colors.json", "{")
	reload()
	checkFallback()
	writeExtensionFile(t, folder, "colors.json", "{}")
	reload()

	if app.window.theme.ID != "ayu-mirage" {
		t.Fatal("修复配色后未恢复原选择")
	}
	app.extensions.run(testThemePackage, uninstallExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		return testThemePackage, loader.Uninstall(testThemePackage)
	}, func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	receiveExtension(t, callbacks)
	checkFallback()
	installTestTheme(t, app, dialogs, callbacks)

	if app.window.theme.ID != "ayu-mirage" || doc.Editor.Theme != app.window.theme.Editor ||
		app.session.activeDoc() != doc || doc.Editor.Buffer.String() != draft || !doc.Editor.Buffer.CanUndo() || !doc.IsDirty() {
		t.Fatal("重装未恢复主题，或主题切换破坏了文档和撤销历史")
	}
}

// TestPaletteThemeIdentity 预览期间插入同名主题，回车仍应提交预览中的变体。
func TestPaletteThemeIdentity(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	defer app.extensions.stop()
	callbacks := extensionCallbacks(app.extensions)
	installTestTheme(t, app, dialogs, callbacks)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()

	// 按包名排列时，新变体会占据原先 Ayu Mirage 的位置。
	folder := t.TempDir()
	writeExtensionFile(t, folder, "package.json", `{"name":"@textend/extension-theme-another","textend":{"id":"another","name":"Another"}}`)
	writeExtensionFile(t, folder, "index.ts", `import { defineTheme } from "@textend/core"
		defineTheme({ id: "another", name: "Ayu Mirage", appearance: "light", src: import.meta.resolve("./colors.json") })`)
	writeExtensionFile(t, folder, "colors.json", "{}")
	app.extensions.run("", manageExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		return loader.Add(ctx, folder, extension.Development)
	}, func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	receiveExtension(t, callbacks)
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("theme ")
	tester.Key(ui.Shift, ui.KeyTab)
	receiveExtension(t, callbacks)
	tester.Frame()

	if app.menu().ItemByID("theme-another") == nil || app.window.theme.ID != "ayu-mirage" || app.committedThemeID() != "light" {
		t.Fatal("同名主题未加载或打断了预览")
	}
	tester.Key(0, ui.KeyEnter)

	if id := app.committedThemeID(); id != "ayu-mirage" {
		t.Fatalf("预览 ayu-mirage，回车却保存了 %q", id)
	}
}

// TestThemeStartup 首屏只读取所选配色。后台结果不得覆盖用户在等待期间做出的新选择。
func TestThemeStartup(t *testing.T) {
	app, dialogs := newTestApp(t)
	dataDir := filepath.Dir(filepath.Dir(app.settings.Path))
	app.initExtensions(dataDir)
	folder := installTestTheme(t, app, dialogs, extensionCallbacks(app.extensions))
	app.extensions.stop()

	if err := app.setTheme(nil, "ayu-mirage"); err != nil {
		t.Fatal(err)
	}
	app.session.activeDoc().Editor.Buffer.Set("draft")

	if err := app.saveSession(); err != nil {
		t.Fatal(err)
	}
	restart := func() *App {
		t.Helper()
		restarted := New()
		restarted.setDataDir(dataDir)
		restarted.initExtensions(dataDir)
		t.Cleanup(restarted.session.watcher.close)
		t.Cleanup(restarted.extensions.stop)

		if err := restarted.settings.Load(); err != nil {
			t.Fatal(err)
		}
		restarted.restoreTheme()

		if restored, err := restarted.restoreSession(); err != nil || !restored {
			t.Fatalf("会话未恢复：%v", err)
		}
		return restarted
	}
	restarted := restart()
	doc := restarted.session.activeDoc()

	if restarted.extensions.statuses.Peek()[0].IsActive || restarted.window.theme.ID != "ayu-mirage" ||
		restarted.window.theme.Appearance != mygo.ThemeDark || doc.Editor.Theme.Background != style.Hex("#123") || doc.Editor.Buffer.String() != "draft" {
		t.Fatal("恢复草稿时没有直接使用所选主题，或提前执行了入口")
	}
	callbacks := extensionCallbacks(restarted.extensions)
	restarted.extensions.start()

	if err := restarted.setTheme(nil, "dark"); err != nil {
		t.Fatal(err)
	}
	receiveExtension(t, callbacks)

	if restarted.window.theme.ID != "dark" || restarted.menu().ItemByID("theme-ayu-mirage") == nil {
		t.Fatal("后台注册改变了用户刚选中的主题")
	}
	if err := restarted.setTheme(nil, "ayu-mirage"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(folder, "colors.json")); err != nil {
		t.Fatal(err)
	}
	missing := restart()

	if missing.window.theme.ID != "light" || missing.committedThemeID() != "ayu-mirage" || missing.session.activeDoc().Editor.Theme != missing.window.theme.Editor {
		t.Fatal("启动时缺少配色文件没有保留主题选择并回退到 Light")
	}
}
