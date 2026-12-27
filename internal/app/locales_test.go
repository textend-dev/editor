package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/text"
	"github.com/textend-dev/editor/locales"
)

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

	for _, label := range []string{"Untitled", "新建标签页", "Ln 1, Col 6", "Spaces: 2", "Plain Text"} {
		if !tester.HasExactText(label) {
			t.Fatalf("missing %q in %q", label, tester.Texts())
		}
	}
	if !tester.Focused("Textend 编辑器") || doc.Editor.Selection() != selection || !doc.IsDirty() {
		t.Fatal("switching to Chinese changed editor focus, selection or unsaved state")
	}
	if err := tester.RightClick("Untitled"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(tester.Menu(), "关闭其他标签页") {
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
	tester.Type("Western")

	if !tester.HasExactText("Western") || !tester.HasExactText("Windows-1252") || tester.HasExactText("Windows-1251") {
		t.Fatalf("encoding search: %q", tester.Texts())
	}
}

// installChinesePack 给界面测试加载最小中文词表，结束后恢复 MyGo 全局翻译表。
func installChinesePack(t *testing.T) {
	t.Helper()

	catalog := fstest.MapFS{"zh.json": &fstest.MapFile{Data: []byte(`{
		"editorLabel": "Textend 编辑器",
		"menuNewTab": "新建标签页",
		"tabCloseOthers": "关闭其他标签页",
		"tabRemoveFromSplit": "移出分屏",
		"tabUnsplit": "解除分屏",
		"updateAvailable": "发现新版本 Textend {version}。",
		"updateCurrentVersion": "当前版本为 Textend {version}。",
		"updateViewRelease": "查看发布页",
		"dialogCancel": "取消",
		"mygo.find": "查找",
		"mygo.replace": "替换",
		"mygo.goToLine": "转到行"
	}`)}}

	if err := locales.Catalog.Set(catalog); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := locales.Catalog.Remove("zh"); err != nil {
			t.Error(err)
		}
	})
}

// TestLocalizedFindBar 确认界面语言覆盖 MyGo 内置查找栏，切回英语仍使用同一份正文。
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
