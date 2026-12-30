package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/internal/text"
	"github.com/textend-dev/editor/locales"
)

// TestPaletteLocaleTag 验证命令面板按语言标识搜索时忽略地区代码的大小写。
func TestPaletteLocaleTag(t *testing.T) {
	app, _ := newTestApp(t)
	catalog, err := i18n.NewCatalog(fstest.MapFS{
		"en.json":    &fstest.MapFile{Data: []byte(`{"menuSave":"Save"}`)},
		"pt-BR.json": &fstest.MapFile{Data: []byte(`{"menuSave":"Salvar"}`)},
	}, "en")

	if err != nil {
		t.Fatal(err)
	}
	previous := locales.Catalog
	locales.Catalog = catalog
	t.Cleanup(func() { locales.Catalog = previous })

	for _, query := range []string{"pt-BR", "pt-br"} {
		items := app.resolvePalette("locale "+query, app.paletteContext()).Items

		if len(items) != 1 || items[0].Label != i18n.Autonym("pt-BR") {
			t.Fatalf("搜索 %q 得到 %v", query, items)
		}
	}
}

// TestDisplayLanguage 保持文档、光标和撤销记录，只切换界面文案。
func TestDisplayLanguage(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	defer tester.SetLocale("")

	doc := app.session.activeDoc()
	tester.Type("first")
	selection := doc.Editor.Selection()
	installChinesePack(t)
	tester.SetLocale("zh")

	for _, label := range []string{"未命名", "新建标签页", "Ln 1, Col 6", "Spaces: 2", "Plain Text"} {
		if !tester.HasExactText(label) {
			t.Fatalf("missing %q in %q", label, tester.Texts())
		}
	}
	if !tester.Focused("Textend 编辑器") || doc.Editor.Selection() != selection || !doc.IsDirty() {
		t.Fatal("switching to Chinese changed editor focus, selection or unsaved state")
	}
	items := app.resolvePalette("language plain", app.paletteContext()).Items

	if len(items) != 1 || items[0].Label != "Plain Text" {
		t.Fatalf("language plain: %v", items)
	}
	if err := tester.RightClick("未命名"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(tester.Menu(), "关闭其他") || !slices.Contains(tester.Menu(), "全部关闭") {
		t.Fatalf("tab menu: %q", tester.Menu())
	}
	tester.CloseMenu()
	tester.SetLocale("en")

	if !tester.HasExactText("Untitled") || !tester.HasExactText("Plain Text") || app.session.activeDoc() != doc {
		t.Fatalf("switching back to English: %q", tester.Texts())
	}
	tester.Key(ui.Cmd, ui.KeyZ)

	if doc.Editor.Buffer.Len() != 0 {
		t.Fatal("switching languages lost the undo history")
	}
}

// TestLocalizedEditorMenu 从中文子菜单执行转换，验证显示名称和编辑命令的对应关系。
func TestLocalizedEditorMenu(t *testing.T) {
	app, _ := newTestApp(t)
	installChinesePack(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.SetLocale("zh")
	defer tester.SetLocale("")
	tester.Type("hello world")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.RightClickAt(ui.Point{X: 190, Y: 10})

	if err := tester.ChooseMenuItem("转换", "小驼峰命名"); err != nil {
		t.Fatal(err)
	}
	if got := app.session.activeDoc().Editor.Buffer.String(); got != "helloWorld" {
		t.Fatalf("小驼峰命名得到 %q", got)
	}
}

// TestLocalizedErrorMessage 确保只展示正文和详情的原生弹窗也能读到中文摘要和备份路径。
func TestLocalizedErrorMessage(t *testing.T) {
	app, _ := newTestApp(t)
	installChinesePack(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.SetLocale("zh")
	defer tester.SetLocale("")
	err := errors.New("defineLanguage requires id, name and src")
	options := errorMessage(locales.ErrorExtension(), err)

	if options.Message != "扩展出错" || options.Detail != err.Error() || !slices.Equal(options.Buttons, []string{"确定"}) {
		t.Fatalf("扩展错误提示：%+v", options)
	}
	recovery := &fileio.RecoveryError{
		Path: "/tmp/文档.txt", BackupPath: "/tmp/.textend-123", Err: errors.Join(os.ErrPermission, fileio.ErrTargetChanged),
	}
	options = errorMessage(locales.ErrorSave(), fmt.Errorf("document: save: %w", recovery))
	want := "无法恢复原文件“/tmp/文档.txt”。原文件已备份至“/tmp/.textend-123”。\n\n" + recovery.Err.Error()

	if options.Message != "无法保存文件" || options.Detail != want {
		t.Fatalf("恢复失败提示：%+v", options)
	}
}

func TestInvalidSettingsInChinese(t *testing.T) {
	app, dialogs := newTestApp(t)
	installChinesePack(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.SetLocale("zh")
	defer tester.SetLocale("")

	if err := os.WriteFile(app.settings.Path, []byte(`{"files":{"hotExit":"Off"},"tabs":{"width":0}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.settings.Load(); err == nil || !app.resolveSettingsError(err) {
		t.Fatalf("恢复默认设置后应继续启动：%v", err)
	}
	prompt := dialogs.confirmOptions

	if prompt.Message != "设置无效" || !slices.Equal(prompt.Buttons, []string{"恢复默认设置", "退出 Textend"}) ||
		!strings.Contains(prompt.Detail, `files.hotExit 的值 "Off" 无效`) || !strings.Contains(prompt.Detail, `"off"`) ||
		!strings.Contains(prompt.Detail, "不小于 1 的整数") {
		t.Fatalf("启动设置提示：%+v", prompt)
	}
}

// TestLocalizedMenus 检查语言选项、最近文件位置和只读文件的保存权限。
func TestLocalizedMenus(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	installChinesePack(t)
	tester.SetLocale("zh")
	defer tester.SetLocale("")

	tester.Type("draft")
	app.session.activeDoc().Editor.ReadOnly = true
	menu := app.menu()
	languages := menu.ItemByID("locale")

	if languages == nil || languages.Label != "界面语言" || len(languages.Submenu) != 2 {
		t.Fatalf("language menu: %+v", languages)
	}
	for index, name := range []string{"English", "中文"} {
		entry := languages.Submenu[index]

		if entry.Label != name || entry.Checked != (name == "中文") {
			t.Errorf("language item %d: %q, checked=%t", index, entry.Label, entry.Checked)
		}
	}
	if save := menu.ItemByID(saveMenuID); save == nil || save.Label != "保存" || save.IsEnabled() {
		t.Fatal("Save should be disabled")
	}
	if saveAs := menu.ItemByID(saveAsMenuID); saveAs == nil || saveAs.Label != "另存为…" || !saveAs.IsEnabled() {
		t.Fatal("Save As should be enabled")
	}
	for _, item := range menu.Items() {
		if item.Label != "文件" {
			continue
		}
		for index, action := range item.Submenu {
			if action.Role == mygo.RoleOpenRecent && index > 0 && item.Submenu[index-1].ID == openFileMenuID {
				return
			}
		}
	}
	t.Fatal("Open Recent should follow Open File")
}

// TestLocalizedFileStatus 验证真实文件名、混合行尾和编码搜索互相独立。
func TestLocalizedFileStatus(t *testing.T) {
	app, _ := newTestApp(t)
	path := filepath.Join(t.TempDir(), "Untitled")

	if err := os.WriteFile(path, []byte("a\nb\r\nc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.openDocument(nil, path, locales.ErrorOpen()); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	installChinesePack(t)
	tester.SetLocale("zh")
	defer tester.SetLocale("")

	if !tester.HasExactText("Untitled") || !tester.HasExactText("Mixed") {
		t.Fatalf("file name or line endings: %q", tester.Texts())
	}
	if err := tester.Click("Mixed"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("CRLF"); err != nil {
		t.Fatal(err)
	}
	if text.WithLineEndings(doc.Editor.Buffer) != "a\r\nb\r\nc" || !tester.HasExactText("CRLF") {
		t.Fatal("could not convert mixed line endings")
	}
	if err := tester.Click("UTF-8"); err != nil {
		t.Fatal(err)
	}
	for _, info := range text.Encodings() {
		label := encodingDescription(info.Description)

		if info.Description != "Unicode" && (label == info.Description || strings.HasPrefix(label, "encoding")) {
			t.Errorf("%s 的分类未翻译：%q", info.ID, label)
		}
	}
	for _, query := range []string{"Western", "西欧", "CP1252"} {
		tester.Key(ui.Cmd, ui.KeyA)
		tester.Type(query)

		if !tester.HasExactText("西欧") || !tester.HasExactText("Windows-1252") || tester.HasExactText("Windows-1251") {
			t.Fatalf("encoding search %q: %q", query, tester.Texts())
		}
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("简体中文")

	if !tester.HasExactText("GBK") || !tester.HasExactText("GB18030") || !tester.HasExactText("HZ-GB-2312") || tester.HasExactText("Big5") {
		t.Fatalf("简体中文编码：%q", tester.Texts())
	}
	for query, want := range map[string]string{
		"reopen-encoding 繁体":                "Big5",
		"save-encoding Traditional Chinese": "Big5",
		"reopen-encoding 泰文":                "Windows-874",
		"save-encoding CP1256":              "Windows-1256",
		"save-encoding CP858":               "IBM00858",
		"reopen-encoding csISOLatin1":       "ISO-8859-1",
	} {
		items := app.resolvePalette(query, app.paletteContext()).Items

		if len(items) != 1 || items[0].Label != want {
			t.Fatalf("%q: %v", query, items)
		}
	}
}

// installChinesePack 给当前界面测试加载本地中文包，结束后恢复 MyGo 全局翻译表。
func installChinesePack(t *testing.T) {
	t.Helper()

	loader, err := extension.Open(t.TempDir())

	if err != nil {
		t.Fatal(err)
	}
	defer loader.Close()
	name, err := loader.Add(t.Context(), "../../extensions/locale-zh", extension.Development)

	if err != nil {
		t.Fatal(err)
	}
	if err := loader.Enable(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	var packs localePacks

	if err := packs.load(locales.Catalog, nil, ""); err != nil {
		t.Fatal(err)
	}
	for _, status := range loader.Statuses() {
		if err := packs.refresh(status.Selected().PackageName, status.DisplayLanguages()); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(packs.close)
}

// newDisplayCatalog 使用与应用相同的内置英语，独立验证每次加载的结果。
func newDisplayCatalog(t *testing.T) *i18n.Catalog {
	t.Helper()
	catalog, err := i18n.NewCatalog(os.DirFS("../../locales"), "en")

	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

// TestLanguagePackRestart 按安装、重启和卸载的顺序读取本地记录，核对启动提示所用的语言。
func TestLanguagePackRestart(t *testing.T) {
	directory := t.TempDir()

	open := func() *extension.Loader {
		t.Helper()
		loader, err := extension.Open(directory)

		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(loader.Close)
		return loader
	}
	startup := func(loader *extension.Loader) *i18n.Catalog {
		t.Helper()
		catalog := newDisplayCatalog(t)
		var packs localePacks

		if err := packs.load(catalog, loader.Statuses(), "zh"); err != nil {
			t.Fatal(err)
		}
		return catalog
	}
	loader := open()
	catalog := startup(loader)

	if !slices.Equal(catalog.Languages(), []string{"en"}) || startupLocale(catalog, "") != "en" {
		t.Fatalf("initial languages: %v", catalog.Languages())
	}
	packageName, err := loader.Add(t.Context(), "../../extensions/locale-zh", extension.Development)

	if err != nil {
		t.Fatal(err)
	}
	if err := loader.Enable(t.Context(), packageName); err != nil {
		t.Fatal(err)
	}
	loader.Close()
	loader = open()
	catalog = startup(loader)

	if status, ok := loader.Status(packageName); !ok || !status.IsEnabled || status.IsActive ||
		startupLocale(catalog, "zh") != "zh" || catalog.Format("zh", "menuSave", nil) != "保存" {
		t.Fatalf("执行入口前未恢复中文：%+v, %v", status, catalog.Languages())
	}
	for key, want := range map[string]string{
		"editorLabel": "Textend 编辑器", "mygo.fold": "折叠", "mygo.find": "查找",
		"mygo.menuEdit": "编辑", "mygo.copy": "复制", "mygo.divider": "分隔条",
		"dialogOk": "确定", "mygo.ok": "确定",
	} {
		if got := catalog.Format("zh", key, nil); got != want {
			t.Errorf("首屏 %s = %q，期望 %q", key, got, want)
		}
	}
	ready := make(chan *extension.Activation, 1)
	if loader.StartEnabled(t.Context(), func(task *extension.Activation) { ready <- task }) != 1 {
		t.Fatal("未启动中文扩展")
	}
	if _, err := (<-ready).Commit(); err != nil {
		t.Fatal(err)
	}
	if err := loader.Disable(packageName); err != nil {
		t.Fatal(err)
	}
	loader.Close()
	loader = open()
	catalog = startup(loader)

	if status, ok := loader.Status(packageName); !ok || status.IsEnabled || status.IsActive || status.Selected().ID != "locale-zh" {
		t.Fatalf("unexpected language pack: %+v, %v", status, ok)
	}
	if !slices.Equal(catalog.Languages(), []string{"en"}) || startupLocale(catalog, "zh") != "en" {
		t.Fatalf("disabled pack supplied a language: %v", catalog.Languages())
	}
	if err := loader.Uninstall(packageName); err != nil {
		t.Fatal(err)
	}
	loader.Close()
	catalog = startup(open())

	if !slices.Equal(catalog.Languages(), []string{"en"}) || startupLocale(catalog, "zh") != "en" {
		t.Fatalf("languages after removal: %v", catalog.Languages())
	}
}

// TestLanguagePackHandoff 两个开发包在重启时交接中文，首屏译文不能占用本次注册。
func TestLanguagePackHandoff(t *testing.T) {
	const entry = `import { defineLocale } from "@textend/core"; defineLocale({id: "zh", src: import.meta.resolve("./zh.json")})`

	for _, order := range []struct{ previous, next string }{{"alpha", "beta"}, {"beta", "alpha"}} {
		t.Run(order.previous+"-to-"+order.next, func(t *testing.T) {
			root := t.TempDir()
			loader, err := extension.Open(filepath.Join(root, "extensions"))

			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(loader.Close)
			install := func(id, script string) string {
				t.Helper()
				dir := t.TempDir()
				writeExtensionFile(t, dir, "package.json", fmt.Sprintf(`{"name":"textend-extension-%s","textend":{"id":%q,"name":%q}}`, id, id, id))
				writeExtensionFile(t, dir, "zh.json", fmt.Sprintf(`{"menuSave":%q}`, id))
				writeExtensionFile(t, dir, "index.ts", script)
				name, err := loader.Add(t.Context(), dir, extension.Development)

				if err != nil {
					t.Fatal(err)
				}
				if err := loader.Enable(t.Context(), name); err != nil {
					t.Fatal(err)
				}
				return dir
			}
			previous := install(order.previous, entry)
			next := install(order.next, "export {}")
			loader.Close()
			writeExtensionFile(t, previous, "index.ts", "export {}")
			writeExtensionFile(t, next, "index.ts", entry)

			app := New()
			app.initExtensions(root)
			host := app.extensions
			defer host.stop()
			catalog := newDisplayCatalog(t)

			if err := host.locales.load(catalog, host.statuses.Peek(), "zh"); err != nil {
				t.Fatal(err)
			}
			if got := catalog.Format("zh", "menuSave", nil); got != order.previous {
				t.Fatalf("首屏译文 = %q，期望 %q", got, order.previous)
			}
			callbacks := extensionCallbacks(host)
			host.start()
			awaitStartup(t, host, callbacks)

			if got := catalog.Format("zh", "menuSave", nil); got != order.next ||
				len(host.locales.tags) != 1 || !slices.Equal(host.locales.tags["textend-extension-"+order.next], []string{"zh"}) {
				t.Fatalf("交接后译文 = %q，语言包 = %v，期望 %q 提供中文", got, host.locales.tags, order.next)
			}
		})
	}
}

// TestPartialDisplayLanguages 一份损坏的译文不妨碍其他包，单条缺失时回退到英语。
func TestPartialDisplayLanguages(t *testing.T) {
	catalog := newDisplayCatalog(t)
	loader, err := extension.Open(t.TempDir())

	if err != nil {
		t.Fatal(err)
	}
	defer loader.Close()

	for _, pack := range []struct{ tag, data string }{{"de", "{"}, {"zh", `{"menuSave":"保存"}`}} {
		dir := t.TempDir()

		if err := os.Mkdir(filepath.Join(dir, "locales"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "locales", pack.tag+".json"), []byte(pack.data), 0600); err != nil {
			t.Fatal(err)
		}
		manifest := fmt.Sprintf(`{"name":"textend-extension-locale-%s","textend":{"id":"%s","name":"%s"}}`, pack.tag, pack.tag, pack.tag)
		entry := fmt.Sprintf(`import { defineLocale } from "@textend/core"; defineLocale({id: %q, src: import.meta.resolve(%q)})`, pack.tag, "./locales/"+pack.tag+".json")

		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(manifest), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "index.ts"), []byte(entry), 0600); err != nil {
			t.Fatal(err)
		}
		name, err := loader.Add(t.Context(), dir, extension.Development)

		if err != nil {
			t.Fatal(err)
		}
		err = loader.Enable(t.Context(), name)

		if pack.tag == "de" {
			if err == nil || !strings.Contains(err.Error(), "de.json") {
				t.Fatalf("malformed language pack: %v", err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	var packs localePacks

	if err := packs.load(catalog, nil, ""); err != nil {
		t.Fatal(err)
	}
	for _, status := range loader.Statuses() {
		if err := packs.refresh(status.Selected().PackageName, status.DisplayLanguages()); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(catalog.Languages(), []string{"en", "zh"}) ||
		catalog.Format("zh", "menuSave", nil) != "保存" || catalog.Format("zh", "menuFile", nil) != "File" {
		t.Fatalf("partial language pack: %v", catalog.Languages())
	}
}

// TestLocaleKeys 同名操作按界面语境区分。语言包不能直接覆盖框架内部键。
func TestLocaleKeys(t *testing.T) {
	catalog := newDisplayCatalog(t)
	var packs localePacks
	files := fstest.MapFS{
		"zh.json": {Data: []byte(`{
			"menuCopy": "复制菜单项", "textCopy": "复制文本",
			"tabClose": "关闭标签页", "findBarClose": "关闭查找栏",
			"menuFile": "文件", "menuSave": 123, "mygo.paste": "粘贴"
		}`)},
	}

	if err := packs.load(catalog, nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := packs.refresh("example", files); err != nil {
		t.Fatal(err)
	}

	for key, want := range map[string]string{
		"mygo.menuCopy": "复制菜单项", "mygo.copy": "复制文本",
		"tabClose": "关闭标签页", "mygo.close": "关闭查找栏",
		"menuFile": "文件", "menuSave": "Save",
	} {
		if got := catalog.Format("zh", key, nil); got != want {
			t.Errorf("%s = %q，期望 %q", key, got, want)
		}
	}
	if _, _, ok := catalog.Message("zh", "mygo.paste"); ok {
		t.Error("语言包直接覆盖了框架键")
	}
}

// TestLanguagePackSwitch 切换来源时撤销该包不再提供的语言，禁止覆盖内置英语和其他包的译文。
func TestLanguagePackSwitch(t *testing.T) {
	catalog := newDisplayCatalog(t)
	var packs localePacks

	if err := packs.load(catalog, nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := packs.refresh("translations", fstest.MapFS{
		"de.json": {Data: []byte(`{"menuSave":"Speichern"}`)},
		"fr.json": {Data: []byte(`{"menuSave":"Sauver"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	for _, tag := range []string{"en", "fr"} {
		collision := fstest.MapFS{tag + ".json": {Data: []byte(`{"menuSave":"Conflict"}`)}}

		if err := packs.refresh("other", collision); err == nil {
			t.Fatalf("允许另一个扩展覆盖已有语言 %q", tag)
		}
	}
	if err := packs.refresh("translations", fstest.MapFS{
		"fr.json": {Data: []byte(`{"menuSave":"Enregistrer"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(catalog.Languages(), []string{"en", "fr"}) ||
		catalog.Format("en", "menuSave", nil) != "Save" || catalog.Format("fr", "menuSave", nil) != "Enregistrer" {
		t.Fatalf("切换来源后可用的语言与译文不符 %v", catalog.Languages())
	}
}

// TestLocalizedFindBar 确认独立的中文包覆盖 MyGo 内置查找栏，切回英语仍使用同一份正文。
func TestLocalizedFindBar(t *testing.T) {
	app, _ := newTestApp(t)
	installChinesePack(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	defer tester.SetLocale("")

	for _, language := range []struct{ tag, label string }{{"en", "Find"}, {"zh", "查找"}, {"en", "Find"}} {
		tester.SetLocale(language.tag)
		tester.Key(ui.Cmd, ui.KeyF)

		if !tester.Focused(language.label) {
			t.Fatalf("finder in %s: %q", language.tag, tester.Texts())
		}
		tester.Key(0, ui.KeyEscape)
	}
}

// TestLocaleKeepsEditorInput 切换界面语言后，下一次输入仍应落在原来的编辑器输入框。
func TestLocaleKeepsEditorInput(t *testing.T) {
	installChinesePack(t)

	for _, field := range []struct {
		command editor.Command
		en, zh  string
	}{
		{editor.Find, "Find", "查找"},
		{editor.FindReplace, "Replace", "替换"},
		{editor.GoToLine, "Go to line", "转到行"},
	} {
		t.Run(field.en, func(t *testing.T) {
			app, _ := newTestApp(t)
			tester := ui.NewTester(app.View, 900, 600)
			defer tester.Close()
			defer tester.SetLocale("")
			tester.SetLocale("en")
			tester.Type("draft")
			state := app.session.activeDoc().Editor
			state.Run(field.command)
			tester.Frame()
			input, ok := tester.AccessByRole(ui.RoleTextField, field.en)

			if !ok {
				t.Fatalf("未找到输入框 %q", field.en)
			}
			tester.ClickAt(input.Bounds.Center())
			tester.Key(ui.Cmd, ui.KeyA)
			tester.Type("1")
			tester.SetLocale("zh")
			tester.Type("2")
			input, ok = tester.AccessByRole(ui.RoleTextField, field.zh)

			if !ok || !input.Focused || input.Value != "12" || state.Buffer.String() != "draft" {
				t.Fatalf("%s 焦点=%t，输入=%q，正文=%q", field.zh, input.Focused, input.Value, state.Buffer.String())
			}
		})
	}
}

// TestLanguagePackReload 保持当前语言和文档不变，重载后菜单与 MyGo 查找栏同时使用新译文。
func TestLanguagePackReload(t *testing.T) {
	app, _ := newTestApp(t)
	var packs localePacks

	if err := packs.load(locales.Catalog, nil, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := packs.refresh("chinese", nil); err != nil {
			t.Error(err)
		}
	})
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	defer tester.SetLocale("")

	tester.Type("draft")
	doc := app.session.activeDoc()

	check := func(save, find string) {
		t.Helper()

		if got := app.menu().ItemByID(saveMenuID).Label; got != save {
			t.Fatalf("保存菜单为 %q，预期 %q", got, save)
		}
		tester.Key(ui.Cmd, ui.KeyF)

		if !tester.Focused(find) {
			t.Fatalf("查找栏应显示 %q，实际为 %q", find, tester.Texts())
		}
		tester.Key(0, ui.KeyEscape)
	}
	if err := packs.refresh("chinese", fstest.MapFS{
		"zh.json": {Data: []byte(`{"menuSave":"保存","findBarFind":"查找"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	tester.SetLocale("zh")
	check("保存", "查找")

	if err := packs.refresh("chinese", fstest.MapFS{
		"zh.json": {Data: []byte(`{"menuSave":"保存文件","findBarFind":"查找文本"}`)},
	}); err != nil {
		t.Fatal(err)
	}
	check("保存文件", "查找文本")

	if err := packs.refresh("chinese", nil); err != nil {
		t.Fatal(err)
	}
	check("Save", "Find")

	if len(localeChoices()) != 1 || app.session.activeDoc() != doc || doc.Editor.Buffer.String() != "draft" {
		t.Fatal("卸载后应只保留内置英语，当前文档及草稿保持不变")
	}
	tester.Key(ui.Cmd, ui.KeyZ)

	if doc.Editor.Buffer.Len() != 0 {
		t.Fatal("更新译文导致撤销记录丢失")
	}
}
