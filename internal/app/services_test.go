package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/language"
)

// serviceSession 启动命令故意指向不存在的文件。等待后台任务结束后，在主线程交付启动结果。
func serviceSession(t *testing.T, dataDir string) (*App, <-chan func(), func()) {
	t.Helper()
	app, _ := newTestApp(t)
	app.setDataDir(dataDir)
	app.initExtensions(dataDir)
	services := &app.session.services
	results := make(chan func(), 2)
	services.Dispatch = func(run func()) { results <- run }
	t.Cleanup(func() {
		app.session.releaseServers()
		services.Wait()
	})
	deliver := func() {
		services.Wait()

		for len(results) > 0 {
			(<-results)()
		}
	}
	return app, extensionCallbacks(app.extensions), deliver
}

// installService 两个包共用设置键，分别支持自己的模式和外部的 Lua 模式。
func installService(t *testing.T, app *App, callbacks <-chan func(), id string) string {
	t.Helper()
	directory := t.TempDir()
	name := "textend-extension-" + id

	if err := os.Mkdir(filepath.Join(directory, "languages"), 0700); err != nil {
		t.Fatal(err)
	}
	writeExtensionFile(t, directory, "package.json", fmt.Sprintf(`{"name":%q,"textend":{"id":%q,"name":%q}}`, name, id, id))
	writeExtensionFile(t, directory, "index.ts", fmt.Sprintf(`
		import { defineLanguage, defineLanguageServer } from "@textend/core"
		defineLanguage({ id: "%[1]s", name: "Source", src: import.meta.resolve("./languages/source.json"), files: ["*.%[1]s"] })
		defineLanguageServer({ languages: ["%[1]s", "lua"], section: "server" })
	`, id))
	writeExtensionFile(t, directory, "languages/source.json", `{"lineComments":["//"]}`)
	writeExtensionFile(t, directory, "schema.json", fmt.Sprintf(`{"type":"object","properties":{
		"server":{"type":"object","properties":{
			"enabled":{"type":"boolean","title":"Enable Language Server","default":true},
			"command":{"type":"string","title":"Command","default":%q}
		}}
	}}`, filepath.Join(directory, id+"-server")))
	app.extensions.run("", manageExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		return loader.Add(ctx, directory, extension.Development)
	}, func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)
	return name
}

// pageServer 同时核对注册归属、配置段与真实启动失败后保留的连接。
func pageServer(t *testing.T, page *textPage, id string) *language.Connection {
	t.Helper()
	servers := page.binding.Connections()

	if len(servers) != 1 || servers[0].ExtensionID() != id || servers[0].Section() != "server" ||
		servers[0].Name() != id+"-server" || servers[0].Failure() == nil {
		t.Fatalf("文档 %q 未按扩展 %q 的设置绑定服务器：%v", page.doc.Path, id, servers)
	}
	return servers[0]
}

// TestServerDocumentLifecycle 首次写盘后按路径关联，跨目录另存和 Hot Exit 重新匹配所有文档。
func TestServerDocumentLifecycle(t *testing.T) {
	dataDir := t.TempDir()
	app, callbacks, deliver := serviceSession(t, dataDir)
	installService(t, app, callbacks, "alpha")
	first := app.session.layout.current().content.(*textPage)
	app.selectLanguage(modeKey{extensionID: "alpha", modeID: "alpha"})
	first.doc.Editor.Insert("draft")

	if first.language() == nil || first.binding != nil {
		t.Fatal("手选语言的无路径文档不应连接服务器")
	}
	directory := t.TempDir()
	dialogs := app.dialogs.(*fakeDialogs)
	dialogs.savePath = filepath.Join(directory, "first.alpha")

	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	deliver()
	shared := pageServer(t, first, "alpha")
	app.openFiles("", writeTestFile(t, directory, "second.alpha"))
	second := app.session.layout.current().content.(*textPage)

	if pageServer(t, second, "alpha") != shared {
		t.Fatal("同目录的单文件模式未复用连接")
	}
	layout := &app.session.layout

	if !layout.split(layout.current(), app.session.tabFor(first.doc), splitRight) || pageServer(t, first, "alpha") != shared || pageServer(t, second, "alpha") != shared {
		t.Fatal("分屏后丢失共享连接")
	}
	dialogs.savePath = filepath.Join(t.TempDir(), "copy.alpha")

	if err := app.saveActiveAs(nil); err != nil {
		t.Fatal(err)
	}
	deliver()

	if pageServer(t, second, "alpha") == shared || pageServer(t, first, "alpha") != shared {
		t.Fatal("跨目录另存未迁移当前连接，或错误地改变了后台文档的归属")
	}
	second.doc.Editor.Insert("unsaved")

	if err := app.saveSession(); err != nil {
		t.Fatal(err)
	}
	app.session.releaseServers()
	app.extensions.stop()
	next, onReady, deliver := serviceSession(t, dataDir)
	defer next.extensions.stop()

	if restored, err := next.restoreSession(); !restored || err != nil {
		t.Fatalf("会话恢复失败：%v", err)
	}
	active := next.session.layout.current().content.(*textPage)
	background := next.session.tabFor(next.session.byPath(first.doc.Path)).content.(*textPage)

	if active.binding != nil || background.binding != nil {
		t.Fatal("扩展尚未启动时不应恢复连接")
	}
	next.extensions.start()
	receiveExtension(t, onReady)
	deliver()

	if pageServer(t, active, "alpha") == pageServer(t, background, "alpha") || !active.doc.IsDirty() ||
		active.doc.Editor.Buffer.String() != second.doc.Editor.Buffer.String() {
		t.Fatal("恢复后未按各自目录绑定服务器或改变了未保存的正文")
	}
}

// TestServerExtensionLifecycle 重载、禁用、重新启用和解除关联只替换所属扩展的文档绑定。
func TestServerExtensionLifecycle(t *testing.T) {
	app, callbacks, deliver := serviceSession(t, t.TempDir())
	defer app.extensions.stop()
	directory := t.TempDir()
	path := writeTestFile(t, directory, "one.alpha")
	app.openFiles("", path, writeTestFile(t, directory, "two.beta"))
	first := app.session.tabFor(app.session.byPath(path)).content.(*textPage)
	second := app.session.layout.current().content.(*textPage)
	name := installService(t, app, callbacks, "alpha")
	installService(t, app, callbacks, "beta")
	deliver()
	original := pageServer(t, first, "alpha")
	other := pageServer(t, second, "beta")
	app.openFiles("", writeTestFile(t, directory, "shared.lua"))
	shared := app.session.layout.current().content.(*textPage)
	installLuaExtension(t, app, app.dialogs.(*fakeDialogs), callbacks)

	if !slices.Equal(shared.binding.Connections(), []*language.Connection{original, other}) {
		t.Fatal("后启用的语言模式未绑定两个扩展各自的服务器")
	}
	app.session.activate(second.doc)
	host := app.extensions
	host.run(name, reloadExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		return name, loader.Reload(ctx, name)
	}, app.showExtensionError)
	receiveExtension(t, callbacks)
	deliver()
	original.Restart()

	if pageServer(t, first, "alpha") == original || original.Restarting() || pageServer(t, second, "beta") != other {
		t.Fatal("重载后未释放旧注册或影响了同名模式的其他扩展")
	}
	host.run(name, manageExtension, func(_ context.Context, loader *extension.Loader) (string, error) {
		return name, loader.Disable(name)
	}, app.showExtensionError)
	receiveExtension(t, callbacks)

	if first.binding != nil || pageServer(t, second, "beta") != other || pageServer(t, shared, "beta") != other {
		t.Fatal("禁用扩展后后台文档仍绑定服务器或改变了当前文档的连接")
	}
	host.enable(name, app.showExtensionError)
	receiveExtension(t, callbacks)
	deliver()
	pageServer(t, first, "alpha")
	status, _ := host.loader.Status(name)
	app.removeExtension(status, true)
	receiveExtension(t, callbacks)

	if first.binding != nil || pageServer(t, second, "beta") != other || app.session.activeDoc() != second.doc {
		t.Fatal("解除开发目录关联后未撤销专属连接，或改变了其他文档")
	}
}
