package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
)

const luaPackage = "@textend/extension-language-lua"

// installLuaExtension 将 Untitled 和点号列入规则，确保无路径文档不会按标题或空路径的基名匹配。
func installLuaExtension(t *testing.T, app *App, dialogs *fakeDialogs, callbacks <-chan func()) string {
	t.Helper()
	folder := t.TempDir()

	if err := os.Mkdir(filepath.Join(folder, "languages"), 0700); err != nil {
		t.Fatal(err)
	}
	writeExtensionFile(t, folder, "package.json", `{"name":"`+luaPackage+`","textend":{"id":"language-lua","name":"Lua"}}`)
	writeExtensionFile(t, folder, "index.ts", `import { defineLanguage } from "@textend/core"
		defineLanguage({ id: "lua", name: "Lua", src: import.meta.resolve("./languages/lua.json"), files: ["*.lua", "Untitled", "."] })`)
	writeExtensionFile(t, folder, "languages/lua.json", `{"lineComments":["--"]}`)
	dialogs.openPath = folder
	app.installExtension(extension.Development)
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)

	if len(dialogs.errors) != 0 {
		t.Fatal(dialogs.errors)
	}
	return folder
}

// TestLanguageModeLifecycle 已打开的前后台文档随扩展启用、重载和失败同步调整语言，保留编辑状态。
func TestLanguageModeLifecycle(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	defer app.extensions.stop()
	callbacks := extensionCallbacks(app.extensions)
	dir := t.TempDir()
	first := writeTestFile(t, dir, "init.lua")
	notes := writeTestFile(t, dir, "notes.txt")
	app.openFiles("", first, notes, writeTestFile(t, dir, "main.lua"))
	active := app.session.activeDoc()
	background := app.session.byPath(first)
	plain := app.session.byPath(notes)
	state := active.Editor
	const draft = "function test()\n  local value = 1\n  return value\nend"
	state.Buffer.Set(draft)
	state.Select(0, 8)
	selection := state.Selection()
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()

	folder := installLuaExtension(t, app, dialogs, callbacks)
	tester.Frame()
	mode := state.Buffer.Language()

	if mode == nil || mode.LineComment != "--" || background.Editor.Buffer.Language() != mode || plain.Editor.Buffer.Language() != nil || !tester.HasExactText("Lua") {
		t.Fatalf("启用后未按文件名绑定语言或刷新状态栏：%v，%v", dialogs.errors, tester.Texts())
	}
	if state.NoFolding || state.NoIndentGuides || !state.KeepFoldMarkers {
		t.Fatal("启用语言后未显示折叠标记和缩进参考线")
	}
	reload := func(rules string) {
		t.Helper()
		writeExtensionFile(t, folder, "languages/lua.json", rules)
		app.extensions.run(luaPackage, reloadExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
			return luaPackage, loader.Reload(ctx, luaPackage)
		}, app.showExtensionError)
		receiveExtension(t, callbacks)
		tester.Frame()
	}
	reload(`{"lineComments":["#"]}`)

	if updated := state.Buffer.Language(); updated == nil || updated.LineComment != "#" || background.Editor.Buffer.Language() != updated {
		t.Fatal("重载同名模式后未对前后台文档应用新规则")
	}
	state.Fold(0)

	if len(state.Folded()) != 1 {
		t.Fatal("未能折叠函数体")
	}
	reload("{")

	if len(dialogs.errors) != 1 || state.Buffer.Language() != nil || background.Editor.Buffer.Language() != nil || !tester.HasExactText("Plain Text") {
		t.Fatalf("重载失败后未回到纯文本：%v，%v", dialogs.errors, tester.Texts())
	}
	if !state.NoFolding || !state.NoIndentGuides || state.KeepFoldMarkers || len(state.Folded()) != 0 {
		t.Fatal("回到纯文本后未展开正文或清除语言相关标记")
	}
	if app.session.activeDoc() != active || !state.Focused() || state.Buffer.String() != draft || state.Selection() != selection || !active.IsDirty() {
		t.Fatal("语言变更影响了焦点、草稿或选区")
	}
	if !state.Buffer.Undo() || state.Buffer.String() != "main.lua" {
		t.Fatal("语言变更破坏了撤销历史")
	}
}

// TestDocumentLanguagePath 打开、首次写盘和另存成功后按文件名绑定，取消或写盘失败不换模式。
func TestDocumentLanguagePath(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	defer app.extensions.stop()
	installLuaExtension(t, app, dialogs, extensionCallbacks(app.extensions))
	folder := t.TempDir()
	blank := app.session.activeDoc().Editor
	app.selectLanguage(modeKey{})
	app.openFiles("", writeTestFile(t, folder, "first.lua"))
	first := app.session.activeDoc()
	mode := first.Editor.Buffer.Language()

	if first.Editor != blank || mode == nil || mode.Name != "Lua" {
		t.Fatal("复用空白页打开文件时未绑定语言")
	}
	doc := app.session.openUntitled()
	doc.Editor.Insert("draft")
	buffer := doc.Editor.Buffer

	if buffer.Language() != nil {
		t.Fatal("没有路径的文档应保持纯文本")
	}
	app.selectLanguage(modeKey{})
	dialogs.savePath = filepath.Join(folder, "new.lua")

	if err := app.saveActive(nil); err != nil || buffer.Language() != mode {
		t.Fatalf("首次保存后语言错误：%v", err)
	}
	app.selectLanguage(modeKey{})

	if err := app.saveActive(nil); err != nil || buffer.Language() != nil {
		t.Fatalf("普通保存改变了手选的纯文本模式：%v", err)
	}
	for _, attempt := range []struct {
		path      string
		wantError bool
	}{
		{"", false},
		{filepath.Join(folder, "missing", "copy.txt"), true},
	} {
		dialogs.savePath = attempt.path

		if err := app.saveActiveAs(nil); (err != nil) != attempt.wantError {
			t.Fatalf("另存到 %q 返回意外的结果：%v", attempt.path, err)
		}
		if buffer.Language() != nil || filepath.Base(doc.Path) != "new.lua" {
			t.Fatal("未写盘却改变了语言或路径")
		}
	}
	dialogs.savePath = filepath.Join(folder, "copy.lua")

	if err := app.saveActiveAs(nil); err != nil || doc.Editor.Buffer != buffer || buffer.Language() != mode {
		t.Fatalf("另存成功后应保留缓冲区并重新匹配语言：%v", err)
	}
	dialogs.savePath = filepath.Join(folder, "copy.txt")

	if err := app.saveActiveAs(nil); err != nil || doc.Editor.Buffer != buffer || buffer.Language() != nil {
		t.Fatalf("另存为纯文本后应保留缓冲区并去掉语言：%v", err)
	}
}

// TestLanguageModeHotExit 先还原会话，等扩展入口执行后再按原路径绑定未保存的草稿。
func TestLanguageModeHotExit(t *testing.T) {
	app, dialogs := newTestApp(t)
	dataDir := filepath.Dir(filepath.Dir(app.settings.Path))
	app.initExtensions(dataDir)
	callbacks := extensionCallbacks(app.extensions)
	installLuaExtension(t, app, dialogs, callbacks)
	app.openFiles("", writeTestFile(t, t.TempDir(), "saved.lua"))
	first := app.session.activeDoc()
	app.selectLanguage(modeKey{})
	first.Editor.Insert("change")
	first.Editor.Select(0, 6)

	if err := app.saveSession(); err != nil {
		t.Fatal(err)
	}
	app.extensions.stop()
	restarted, _ := newTestApp(t)
	restarted.setDataDir(dataDir)
	restarted.initExtensions(dataDir)
	defer restarted.extensions.stop()
	onReady := extensionCallbacks(restarted.extensions)

	if restored, err := restarted.restoreSession(); !restored || err != nil {
		t.Fatalf("恢复会话失败：%v", err)
	}
	draft := restarted.session.activeDoc()

	if draft.Editor.Buffer.Language() != nil {
		t.Fatal("运行扩展入口前不应从会话索引恢复语言")
	}
	restarted.extensions.start()
	awaitStartup(t, restarted.extensions, onReady)

	if current := draft.Editor.Buffer.Language(); current == nil || current.Name != "Lua" || !draft.IsDirty() ||
		draft.Editor.Buffer.String() != first.Editor.Buffer.String() || draft.Editor.Selection() != first.Editor.Selection() {
		t.Fatal("扩展启动后没有按原路径绑定草稿，或改变了正文、选区与未保存状态")
	}
}

// TestManualLanguageReload 手选模式按两个 ID 跟随重载。撤销注册后重新匹配，重新注册也不恢复失效的选择。
func TestManualLanguageReload(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	defer app.extensions.stop()
	callbacks := extensionCallbacks(app.extensions)
	installLuaExtension(t, app, dialogs, callbacks)
	dir := t.TempDir()
	other := writeTestFile(t, dir, "other.lua")
	app.openFiles("", other, writeTestFile(t, dir, "main.lua"))
	active := app.session.activeDoc()
	background := app.session.byPath(other)
	app.session.activate(background)
	app.selectLanguage(modeKey{})
	app.session.activate(active)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()

	const name = "textend-extension-web"
	const script = `import { defineLanguage } from "@textend/core"
		const src = import.meta.resolve("./languages/web.json")
		defineLanguage({id: "javascript", name: "JavaScript", src, files: ["*.js"]})
	`
	const jsx = `defineLanguage({id: "javascriptreact", name: "JSX", src})`
	folder := t.TempDir()

	if err := os.Mkdir(filepath.Join(folder, "languages"), 0700); err != nil {
		t.Fatal(err)
	}
	writeExtensionFile(t, folder, "package.json", `{"name":"`+name+`","textend":{"id":"web","name":"Web"}}`)
	writeExtensionFile(t, folder, "index.ts", script+jsx)
	writeExtensionFile(t, folder, "languages/web.json", `{"lineComments":["//"]}`)
	dialogs.openPath = folder
	app.installExtension(extension.Development)
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)
	tester.Frame()
	reload := func(entry string) {
		t.Helper()
		writeExtensionFile(t, folder, "index.ts", entry)
		app.extensions.run(name, reloadExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
			return name, loader.Reload(ctx, name)
		}, app.showExtensionError)
		receiveExtension(t, callbacks)
		tester.Frame()
	}
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("language javascriptreact")
	tester.Key(0, ui.KeyEnter)
	first := active.Editor.Buffer.Language()

	if first == nil || first.Name != "JSX" || !tester.HasExactText("JSX") {
		t.Fatal("未能按模式 ID 选择没有文件规则的 JSX")
	}
	reload(script + jsx)

	if mode := active.Editor.Buffer.Language(); mode == nil || mode == first || mode.Name != "JSX" {
		t.Fatal("同一模式重载后没有保留手选并换用新规则")
	}
	if background.Editor.Buffer.Language() != nil {
		t.Fatal("切换语言或重载扩展改变了后台文档手选的纯文本模式")
	}
	if err := tester.Click("JSX"); err != nil {
		t.Fatal(err)
	}
	reload(script)

	if tester.HasExactText("JSX") || !tester.HasExactText("JavaScript") || !tester.HasExactText("Lua") {
		t.Fatalf("打开的菜单未撤掉 JSX 或文件未重新匹配 Lua：%v", tester.Texts())
	}
	tester.Key(0, ui.KeyEscape)
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("language ")
	tester.Key(ui.Shift, ui.KeyTab)
	reload(script + jsx)

	if !tester.HasExactText("JSX") || active.Editor.Buffer.Language().Name != "Lua" {
		t.Fatal("JSX 应重新出现在候选中，当前文档仍使用 Lua")
	}
	tester.Key(0, ui.KeyEnter)

	if languageName(active.Editor.Buffer.Language()) != "Lua" {
		t.Fatal("重载插入候选后，回车选中了与补全文字不同的语言")
	}
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("language ")
	tester.Key(0, ui.KeyTab)
	tester.Key(0, ui.KeyTab)
	writeExtensionFile(t, folder, "languages/web.json", "{")
	reload(script + jsx)

	if query, ok := tester.AccessNamed("Command palette query"); !ok || query.Value != "language " {
		t.Fatalf("候选消失后未恢复原始输入：%q", query.Value)
	}
	if len(dialogs.errors) != 1 || tester.HasExactText("JSX") || tester.HasExactText("JavaScript") || !tester.HasExactText("Lua") {
		t.Fatalf("重载失败后命令面板保留旧模式：%v，%v", tester.Texts(), dialogs.errors)
	}
}
