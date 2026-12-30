package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/settings"
)

// extensionCallbacks 让测试在主线程上接收后台结果，时机由调用方决定。
func extensionCallbacks(host *extensionHost) <-chan func() {
	callbacks := make(chan func(), len(host.statuses.Peek())+1)
	host.dispatch = func(apply func()) { callbacks <- apply }
	return callbacks
}

// awaitStartup 等待每个已启用的入口独立交付，执行入口本身不占用管理队列。
func awaitStartup(t *testing.T, host *extensionHost, callbacks <-chan func()) {
	t.Helper()
	for host.isBusy.Peek() || slices.ContainsFunc(host.statuses.Peek(), func(s extension.Status) bool { return s.IsEnabled && !s.IsActive && !s.HasLoadError }) {
		receiveExtension(t, callbacks)
	}
}

// TestExtensionLifecycle 自动启用的扩展独立于页面、窗口和文档会话。重启后再执行一次入口。
func TestExtensionLifecycle(t *testing.T) {
	dataDir := t.TempDir()
	development := t.TempDir()
	const name = "@textend/extension-git"

	for file, contents := range map[string]string{
		"package.json": `{"name":"@textend/extension-git","textend":{"id":"git","name":"Git"},"exports":"./main.ts"}`,
		"main.ts": `
			import { useApp, useExtension } from '@textend/core';
			if (useApp().settings().tabs.width !== 160 || !useExtension().settings()?.blame) {
				throw Error('missing initial settings');
			}
		`,
		"schema.json": `{"type":"object","properties":{"blame":{"type":"boolean","title":"Blame","default":true}}}`,
	} {
		if err := os.WriteFile(filepath.Join(development, file), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	app := New()
	app.initExtensions(dataDir)
	callbacks := extensionCallbacks(app.extensions)
	app.extensions.run("", manageExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		return loader.Add(ctx, development, extension.Development)
	}, func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	apply := <-callbacks

	if !app.extensions.isBusy.Peek() || len(app.extensions.statuses.Peek()) != 0 {
		t.Fatal("published installation outside the main thread")
	}
	app.onWindowClosed()
	apply()
	installed := app.extensions.statuses.Peek()

	if len(installed) != 1 || installed[0].IsEnabled || installed[0].IsActive || app.extensions.progress.Peek()[name].operation != enableExtension {
		t.Fatalf("安装后首次启用前状态错误：%+v", installed)
	}
	receiveExtension(t, callbacks)
	statuses := app.extensions.statuses.Peek()

	if app.extensions.isBusy.Peek() || len(statuses) != 1 || statuses[0].Selected().PackageName != name || !statuses[0].IsEnabled || !statuses[0].IsActive || statuses[0].HasLoadError {
		t.Fatalf("after closing the window: %+v", statuses)
	}
	// 入口移到子目录后，重载仍读取包根目录中更新的声明和译文。
	dir := filepath.Join(development, "lib", "background")

	for _, folder := range []string{dir, filepath.Join(development, "i18n")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeExtensionFile(t, development, "package.json", `{"name":"@textend/extension-git","textend":{"id":"git","name":"Git"},"exports":{".":"./lib/background/start.ts"}}`)
	writeExtensionFile(t, dir, "start.ts", `
		import { useExtension } from '@textend/core';
		if (!useExtension().settings()?.history) throw Error('outdated schema');
	`)
	writeExtensionFile(t, development, "schema.json", `{"type":"object","properties":{
		"blame":{"type":"boolean","title":"t:blame","default":true},
		"history":{"type":"boolean","title":"History","default":true}
	}}`)
	writeExtensionFile(t, development, "i18n/en.json", `{"blame":"Show blame"}`)
	app.extensions.run(name, reloadExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		return name, loader.Reload(ctx, name)
	}, func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	// 重载已读取声明，设置页在接收结果之前又保存了一次。
	apply = <-callbacks
	changes := []settings.Change{{Path: []string{"blame"}, Value: false}}

	if _, err := app.writeSettings(nil, app.extensions.settings[name], changes, ""); err != nil {
		t.Fatal(err)
	}
	apply()
	statuses = app.extensions.statuses.Peek()

	if config := app.extensions.settings[name]; config == nil || config.value([]string{"blame"}) != false || config.text(config.fields[0].Title) != "Show blame" {
		t.Fatal("重载后未读取包根目录中更新的设置和私有译文")
	}
	app.extensions.stop()
	path := filepath.Join(dataDir, "config", "extensions", "git.json")

	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"blame":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := app.extensions.loader.Status(name); ok {
		t.Fatal("quit retained the extension")
	}
	restarted := New()
	restarted.setDataDir(dataDir)

	if err := restarted.sessionStore.Clear(); err != nil {
		t.Fatal(err)
	}
	// 入口暂时缺失时仍能按清单定位用户配置、设置声明和译文。
	if err := os.Remove(filepath.Join(dir, "start.ts")); err != nil {
		t.Fatal(err)
	}
	restarted.initExtensions(dataDir)
	defer restarted.extensions.stop()
	restored := restarted.extensions.statuses.Peek()
	config := restarted.extensions.settings[name]

	if config == nil || config.path != path || config.value([]string{"blame"}) != false || config.text(config.fields[0].Title) != "Show blame" {
		t.Fatal("未恢复扩展配置")
	}

	if len(restored) != 1 || restored[0].Installation != statuses[0].Installation || restored[0].IsActive || restarted.extensions.isBusy.Peek() {
		t.Fatalf("after restart: %+v", restored)
	}
	writeExtensionFile(t, dir, "start.ts", `
		import { useExtension } from '@textend/core';
		if (useExtension().settings()?.blame !== false) throw Error('missing saved settings');
	`)
	callbacks = extensionCallbacks(restarted.extensions)
	restarted.extensions.start()
	awaitStartup(t, restarted.extensions, callbacks)

	if got := restarted.extensions.statuses.Peek(); len(got) != 1 || got[0] != statuses[0] {
		t.Fatalf("after startup activation: %+v", got)
	}
}

// TestUninstallBeforeStartup 取消卸载 A、确认卸载 B、解除 C 的未选中开发目录，只启动 A 和 C。
func TestUninstallBeforeStartup(t *testing.T) {
	dataDir := t.TempDir()
	app, dialogs := newTestApp(t)
	app.initExtensions(dataDir)
	callbacks := extensionCallbacks(app.extensions)

	for id, version := range map[string]string{"a": "1.0.0", "b": "2.0.0", "c": "3.0.0"} {
		pkg := extension.Manifest{PackageName: "textend-extension-" + id, ID: id, Version: version}
		dialogs.openPath = releaseArchive(t, pkg)
		app.installExtension(extension.Release)
		receiveExtension(t, callbacks)
		receiveExtension(t, callbacks)
	}
	development := t.TempDir()
	writeExtensionFile(t, development, "package.json", `{"name":"textend-extension-c","textend":{"id":"c","name":"Local C"}}`)
	writeExtensionFile(t, development, "index.ts", "export {}")
	loader := app.extensions.loader
	name, err := loader.Add(t.Context(), development, extension.Development)

	if err != nil {
		t.Fatal(err)
	}
	if err := loader.Switch(t.Context(), name, extension.Release); err != nil {
		t.Fatal(err)
	}
	app.extensions.stop()

	// B 的入口永不返回，确认卸载后应跳过该入口。
	writeExtensionFile(t, filepath.Join(dataDir, "extensions", "textend-extension-b"), "index.ts", "while (true) {}")
	app.initExtensions(dataDir)
	host := app.extensions
	defer host.stop()
	callbacks = extensionCallbacks(host)
	app.openExtensions(nil)
	tester := ui.NewTester(app.View, 920, 560)
	defer tester.Close()

	// 暂不交付队首任务的结果，确保用户确认卸载时启动任务尚未取得加载器。
	host.run("", manageExtension, func(context.Context, *extension.Loader) (string, error) {
		return "", nil
	}, app.showExtensionError)
	host.start()

	// 归档里的示例扩展同名，用版本号定位各自的行。
	remove := func(version, command string, button int) {
		t.Helper()

		if err := tester.RightClick(version); err != nil {
			t.Fatal(err)
		}
		dialogs.confirmResult.Button = button
		clickExtension(t, tester, command)
	}
	remove("1.0.0", "Uninstall…", 1)
	remove("2.0.0", "Uninstall…", 0)
	remove("3.0.0", "Unlink Development Folder…", 0)

	if !tester.HasExactText("Uninstalling…") {
		t.Fatal(tester.Texts())
	}
	awaitStartup(t, host, callbacks)
	statuses := host.statuses.Peek()

	if len(statuses) != 2 || statuses[0].Selected().ID != "a" || statuses[1].Selected().ID != "c" ||
		!statuses[0].IsActive || !statuses[1].IsActive || statuses[1].Development.Directory != "" || len(dialogs.errors) != 0 {
		t.Fatalf("启动与卸载结果错误：%+v，%v", statuses, dialogs.errors)
	}
}

// TestExtensionLanguageMode 自动启用后主线程才收到模式，子模块能按自己的相对路径加载规则并分词。
func TestExtensionLanguageMode(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	defer app.extensions.stop()
	callbacks := extensionCallbacks(app.extensions)
	source := t.TempDir()

	if err := os.Mkdir(filepath.Join(source, "languages"), 0700); err != nil {
		t.Fatal(err)
	}
	writeExtensionFile(t, source, "package.json", `{"name":"@textend/extension-language-lua","textend":{"id":"language-lua","name":"Lua"}}`)
	writeExtensionFile(t, source, "index.ts", `import "./languages/register.ts"`)
	writeExtensionFile(t, source, "languages/register.ts", `
		import { defineLanguage } from "@textend/core"
		const src = import.meta.resolve("./lua.json")
		const result = defineLanguage({ id: "lua", name: "Lua", src })

		if (result !== undefined) throw new Error("defineLanguage must return undefined")
	`)
	writeExtensionFile(t, source, "languages/lua.json", `{"words":{"local":"keyword"}}`)
	dialogs.openPath = source
	app.installExtension(extension.Development)
	receiveExtension(t, callbacks)
	installed := app.extensions.statuses.Peek()

	if len(installed) != 1 || len(installed[0].Languages()) != 0 {
		t.Fatalf("安装后提前发布了语言模式：%+v", installed)
	}
	receiveExtension(t, callbacks)
	active := app.extensions.statuses.Peek()

	if len(active) != 1 || len(active[0].Languages()) != 1 || len(dialogs.errors) != 0 {
		t.Fatalf("启用后未收到语言模式：%+v，%v", active, dialogs.errors)
	}
	mode := active[0].Languages()[0]

	if active[0].Selected().ID != "language-lua" || mode.ID != "lua" || mode.Language.Name != "Lua" || len(mode.Files) != 0 {
		t.Fatalf("手动模式的标识或匹配列表有误：%+v", mode)
	}
	tokens, _ := mode.Language.Tokenizer.Tokenize("local", 0, nil)

	if len(tokens) != 1 || tokens[0].Kind != editor.TokenKeyword {
		t.Fatalf("未按扩展规则识别关键字：%+v", tokens)
	}
}

// TestDisableQueuedReload 在 A 重载期间禁用等候重载的 B，B 的入口不应再执行。
func TestDisableQueuedReload(t *testing.T) {
	app, dialogs := newTestApp(t)
	dir := t.TempDir()
	app.initExtensions(dir)
	host := app.extensions
	defer host.stop()
	callbacks := extensionCallbacks(host)

	for id, version := range map[string]string{"a": "1.0.0", "b": "2.0.0"} {
		dialogs.openPath = releaseArchive(t, extension.Manifest{PackageName: "textend-extension-" + id, ID: id, Version: version})
		app.installExtension(extension.Release)
		receiveExtension(t, callbacks)
		receiveExtension(t, callbacks)
	}
	writeExtensionFile(t, filepath.Join(dir, "extensions", "textend-extension-b"), "index.ts", `throw new Error("unexpected reload")`)
	app.openExtensions(nil)
	tester := ui.NewTester(app.View, 920, 560)
	defer tester.Close()
	action := func(version, label string) {
		t.Helper()

		if err := tester.RightClick(version); err != nil {
			t.Fatal(err)
		}
		clickExtension(t, tester, label)
	}

	// 暂不交付 A 的结果，让 B 的两次操作稳定落在同一段排队时间内。
	action("1.0.0", "Reload")
	action("2.0.0", "Reload")
	action("2.0.0", "Disable")

	for host.isBusy.Peek() {
		receiveExtension(t, callbacks)
	}
	tester.Frame()
	first, _ := host.loader.Status("textend-extension-a")
	second, ok := host.loader.Status("textend-extension-b")

	if !first.IsActive || !ok || second.IsEnabled || second.IsActive || second.HasLoadError || len(dialogs.errors) != 0 ||
		len(host.progress.Peek()) != 0 || !tester.HasExactText("2 installed, 1 enabled") {
		t.Fatalf("禁用排队中的扩展后：%v，%v", tester.Texts(), dialogs.errors)
	}
}

// TestQueuedSwitch 切换排队时，切回原版或解除关联保留原实例，禁用则记住目标版本但不执行入口。
func TestQueuedSwitch(t *testing.T) {
	const unlink = "Unlink Development Folder…"

	for _, test := range []struct {
		name, command string
		isStartup     bool
		source        extension.Source
		isEnabled     bool
	}{
		{"reverse", "Switch to Development", false, extension.Development, true},
		{"reverse during startup", "Switch to Development", true, extension.Development, true},
		{"disable", "Disable", false, extension.Release, false},
		{"unlink", unlink, false, extension.Release, true},
		{"unlink during startup", unlink, true, extension.Release, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			dir := t.TempDir()
			app.initExtensions(dir)
			callbacks := extensionCallbacks(app.extensions)
			const name = "textend-extension-demo"
			dialogs.openPath = releaseArchive(t, extension.Manifest{PackageName: name, ID: "demo", Version: "1.0.0"})
			app.installExtension(extension.Release)
			receiveExtension(t, callbacks)
			receiveExtension(t, callbacks)
			dev := t.TempDir()
			writeExtensionFile(t, dev, "package.json", `{"name":"textend-extension-demo","textend":{"id":"demo","name":"Local demo"}}`)
			writeExtensionFile(t, dev, "index.ts", "export {}")
			dialogs.openPath = dev
			app.installExtension(extension.Development)
			receiveExtension(t, callbacks)
			current, target := dev, filepath.Join(dir, "extensions", name)
			command, label := "Switch to Release", "Sample"

			if test.command == unlink {
				app.extensions.run(name, switchToRelease, func(ctx context.Context, loader *extension.Loader) (string, error) {
					return name, loader.Switch(ctx, name, extension.Release)
				}, app.showExtensionError)
				receiveExtension(t, callbacks)
				current, target = target, current
				command, label = "Switch to Development", "Local demo"
				dialogs.confirmResult.Button = 0
			}

			if test.isStartup {
				app.extensions.stop()
				app.initExtensions(dir)
				callbacks = extensionCallbacks(app.extensions)
			} else {
				writeExtensionFile(t, current, "index.ts", `throw new Error("unexpected restart")`)
			}
			host := app.extensions
			defer host.stop()
			writeExtensionFile(t, target, "index.ts", `throw new Error("unexpected switch")`)
			app.openExtensions(nil)
			tester := ui.NewTester(app.View, 920, 560)
			defer tester.Close()

			// 暂不交付队首结果，两次点击都发生在切换取得加载器之前。
			host.run("", manageExtension, func(context.Context, *extension.Loader) (string, error) {
				return "", nil
			}, app.showExtensionError)

			if test.isStartup {
				host.start()
			}
			clickExtension(t, tester, "Enabled")
			clickExtension(t, tester, command)

			if err := tester.RightClick(label); err != nil {
				t.Fatal(err)
			}
			clickExtension(t, tester, test.command)

			if tester.HasExactText("Development") != (test.source == extension.Development) {
				t.Errorf("排队期间的选择错误：%v", tester.Texts())
			}
			for host.isBusy.Peek() {
				receiveExtension(t, callbacks)
			}
			status, _ := host.loader.Status(name)

			if status.Source != test.source || status.IsEnabled != test.isEnabled || status.IsActive != test.isEnabled ||
				status.HasLoadError || len(dialogs.errors) != 0 || len(host.progress.Peek()) != 0 {
				t.Fatalf("切换结果：%s，启用 %t，运行 %t，错误 %v", status.Source, status.IsEnabled, status.IsActive, dialogs.errors)
			}
			if test.command == unlink && status.Development.Directory != "" {
				t.Fatal("确认解除关联后仍保留开发目录")
			}
			restored, err := extension.Open(filepath.Join(dir, "extensions"))

			if err != nil {
				t.Fatal(err)
			}
			defer restored.Close()

			if saved, ok := restored.Status(name); !ok || saved.Installation != status.Installation {
				t.Fatalf("重启后的选择错误：%+v", saved)
			}
		})
	}
}

// TestQueuedEnable 取消排队的首次启用后，保留安装记录，下一次手动启用可以立即排队。
func TestQueuedEnable(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	host := app.extensions
	defer host.stop()
	callbacks := extensionCallbacks(host)
	const name = "textend-extension-demo"
	dialogs.openPath = releaseArchive(t, extension.Manifest{PackageName: name, ID: "demo", Version: "1.0.0"})
	app.installExtension(extension.Release)

	// 后一项已经排队，安装完成后自动启用要等它交回加载器。
	host.run("", manageExtension, func(context.Context, *extension.Loader) (string, error) {
		return "", nil
	}, app.showExtensionError)
	receiveExtension(t, callbacks)
	job := host.progress.Peek()[name]

	if job == nil || job.operation != enableExtension || len(host.queue) != 1 {
		t.Fatal("首次启用未排队")
	}
	host.cancelJob(job)

	if len(host.progress.Peek()) != 0 || len(host.queue) != 0 || host.statuses.Peek()[0].IsEnabled {
		t.Fatal("取消排队的启用未恢复到禁用状态")
	}
	host.enable(name, app.showExtensionError)
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)

	if host.isBusy.Peek() || !host.statuses.Peek()[0].IsActive || len(dialogs.errors) != 0 {
		t.Fatalf("取消后重试失败：%v, %v", host.statuses.Peek(), dialogs.errors)
	}
}

// TestCancelQueuedRetry 取消重试后立即清掉上次的错误，另一项安装完成时也不能带回旧错误。
func TestCancelQueuedRetry(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	host := app.extensions
	defer host.stop()
	callbacks := extensionCallbacks(host)
	const name = "textend-extension-retry"
	dialogs.openPath = t.TempDir()
	writeExtensionFile(t, dialogs.openPath, "package.json", `{"name":"textend-extension-retry","textend":{"id":"retry","name":"Retry"}}`)
	writeExtensionFile(t, dialogs.openPath, "index.ts", `throw new Error("failed")`)
	app.installExtension(extension.Development)
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)
	app.openExtensions(nil)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()

	// Demo 排在 Retry 前面，安装完成后 Retry 的下标会改变。
	dialogs.openPath = releaseArchive(t, extension.Manifest{PackageName: "textend-extension-demo", ID: "demo", Version: "1.0.0"})
	app.installExtension(extension.Release)
	clickExtension(t, tester, "Load Failed")
	clickExtension(t, tester, "Enable")
	clickExtension(t, tester, "Cancel")

	if !tester.HasExactText("Disabled") || tester.HasExactText("Load Failed") || len(host.queue) != 0 {
		t.Fatalf("取消排队后未立即恢复禁用状态：%v", tester.Texts())
	}
	receiveExtension(t, callbacks)
	tester.Frame()

	if !tester.HasExactText("Disabled") || tester.HasExactText("Load Failed") {
		t.Fatalf("安装完成后旧错误再次出现：%v", tester.Texts())
	}
	receiveExtension(t, callbacks)
	tester.Frame()
	status, ok := host.loader.Status(name)

	if !ok || status.IsEnabled || status.HasLoadError || !tester.HasExactText("Disabled") || !tester.HasExactText("Enabled") || len(dialogs.errors) != 1 {
		t.Fatalf("另一扩展安装后状态错误：%+v，%v，%v", status, tester.Texts(), dialogs.errors)
	}
}

// TestActivationWithInvalidSchema 安装成功后照常启用，设置声明有误只报告一次。
func TestActivationWithInvalidSchema(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	defer app.extensions.stop()
	callbacks := extensionCallbacks(app.extensions)
	folder := t.TempDir()
	dialogs.openPath = folder
	writeExtensionFile(t, folder, "package.json", `{"name":"textend-extension-demo","textend":{"id":"demo","name":"Demo"}}`)
	writeExtensionFile(t, folder, "index.ts", "export {}")
	writeExtensionFile(t, folder, "schema.json", "{")
	app.installExtension(extension.Development)
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)

	if !app.extensions.statuses.Peek()[0].IsActive || len(dialogs.errors) != 1 {
		t.Fatalf("启用结果错误：%v，%v", app.extensions.statuses.Peek(), dialogs.errors)
	}
	const name = "textend-extension-demo"
	app.extensions.run(name, manageExtension, func(_ context.Context, loader *extension.Loader) (string, error) {
		return name, loader.Disable(name)
	}, app.showExtensionError)
	receiveExtension(t, callbacks)

	if app.extensions.statuses.Peek()[0].IsEnabled || len(dialogs.errors) != 1 {
		t.Fatalf("禁用时重复报告了设置声明错误：%v", dialogs.errors)
	}
}

// TestExtensionQuit 中途退出时取消任务，不阻塞主线程等待回调，也不弹出迟到的错误。
func TestExtensionQuit(t *testing.T) {
	app := New()
	app.initExtensions(t.TempDir())
	callbacks := extensionCallbacks(app.extensions)
	started := make(chan struct{})
	app.extensions.run("", manageExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}, func(err error) { t.Errorf("late quit callback: %v", err) })
	<-started
	app.extensions.stop()
	(<-callbacks)()
}

// TestIndependentStartup 首个入口一直等待时，其余扩展仍能相互调用并生效，用户也能重载前者。
func TestIndependentStartup(t *testing.T) {
	dataDir := t.TempDir()
	app := New()
	app.initExtensions(dataDir)
	slow, client, provider := t.TempDir(), t.TempDir(), t.TempDir()
	const name = "textend-extension-alpha"

	for id, folder := range map[string]string{"alpha": slow, "beta": client, "gamma": provider} {
		writeExtensionFile(t, folder, "package.json", `{"name":"textend-extension-`+id+`","textend":{"id":"`+id+`","name":"`+id+`"}}`)
		writeExtensionFile(t, folder, "index.ts", "export {}")
		loader := app.extensions.loader
		pkg, err := loader.Add(t.Context(), folder, extension.Development)
		if err != nil {
			t.Fatal(err)
		}
		if err := loader.Enable(t.Context(), pkg); err != nil {
			t.Fatal(err)
		}
	}
	app.extensions.stop()
	writeExtensionFile(t, slow, "index.ts", "await new Promise(() => {})")
	writeExtensionFile(t, provider, "index.ts", "export async function read() { return 42 }")
	writeExtensionFile(t, client, "index.ts", `
		import { useExtension } from '@textend/core';
		const provider = useExtension('textend-extension-gamma');
		await new Promise(resolve => provider.onChange(resolve));
		const { read } = await import('textend-extension-gamma');
		if (await read() !== 42) throw Error('unexpected result');
	`)
	app.initExtensions(dataDir)
	host := app.extensions
	defer host.stop()
	callbacks := extensionCallbacks(host)
	host.start()
	for !host.statuses.Peek()[1].IsActive {
		receiveExtension(t, callbacks)
		if statuses := host.statuses.Peek(); statuses[1].HasLoadError || statuses[2].HasLoadError {
			t.Fatalf("启动期间跨扩展调用失败：%+v", statuses)
		}
	}
	if status := host.statuses.Peek()[0]; status.IsActive || status.HasLoadError || host.isBusy.Peek() {
		t.Fatalf("等待中的入口不应占用管理队列：%+v", status)
	}

	writeExtensionFile(t, slow, "index.ts", "export {}")
	host.run(name, reloadExtension, reloadAction(name), func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	awaitStartup(t, host, callbacks)
	if statuses := host.statuses.Peek(); !statuses[0].IsActive || !statuses[1].IsActive {
		t.Fatalf("重载后状态错误：%+v", statuses)
	}
}
