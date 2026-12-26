package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/text"
)

// TestPaletteThemeSwitchAndDirtySettingsSync 验证命令面板预览与提交对已修改设置的影响。
func TestPaletteThemeSwitchAndDirtySettingsSync(t *testing.T) {
	app, _ := newTestApp(t)

	if err := app.openSettingsFile(); err != nil {
		t.Fatalf("openSettings: %v", err)
	}
	settingsDoc := app.session.activeDoc()
	const manual = "{\n  \"customKey\": 123,\n  \"theme\": \"light\",\n  \"tabs\": {\"width\": 236}\n}\n"
	settingsDoc.Editor.Buffer.Set(manual)

	if !settingsDoc.IsDirty() {
		t.Fatal("settings.json should be dirty")
	}

	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Frame()
	commandText := func() string {
		t.Helper()
		query, ok := tester.AccessNamed("Command palette query")

		if !ok {
			t.Fatal("command palette input was not found")
		}
		return query.Value
	}

	// 从命令列表末尾进入主题选择，再用鼠标提交。
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)

	if app.window.overlay.Peek() != overlayPalette {
		t.Fatalf("after Cmd+Shift+P, overlay = %v, want overlayPalette", app.window.overlay.Peek())
	}
	tester.Key(ui.Shift, ui.KeyTab)

	if commandText() != "theme" {
		t.Fatalf("after Shift+Tab to last command, paletteQuery = %q, want %q", commandText(), "theme")
	}
	tester.Key(0, ui.KeyEnter)

	if commandText() != "theme " {
		t.Fatalf("after Enter on theme, paletteQuery = %q, want %q", commandText(), "theme ")
	}
	if err := tester.Click("Dark"); err != nil {
		t.Fatal(err)
	}

	if app.window.theme.ID != "dark" {
		t.Errorf("theme = %q, want dark", app.window.theme.ID)
	}
	expected := strings.Replace(manual, "light", "dark", 1)
	disk, err := os.ReadFile(settingsDoc.Path)

	if err != nil || string(disk) != expected || settingsDoc.Editor.Buffer.String() != expected || settingsDoc.IsDirty() {
		t.Fatalf("theme selection must save the whole settings draft: disk=%q, error=%v", disk, err)
	}
	restarted := New()
	restarted.settings.Path = settingsDoc.Path

	if err := restarted.settings.Load(); err != nil || restarted.window.theme.ID != "dark" || restarted.settings.Current().Tabs.Width != 236 {
		t.Fatalf("saved settings did not survive restart: %+v, err=%v", restarted.settings.Current(), err)
	}

	// 用补全键来回预览，确认筛选词不变。输入空格后才进入参数列表。
	app.openPalette()
	tester.Frame()
	tester.Type("th")
	tester.Key(0, ui.KeyTab)

	if got := commandText(); got != "theme" || !tester.HasExactText("close-others") {
		t.Fatalf("after first Tab on 'th': input = %q, candidates = %v", got, tester.Texts())
	}
	tester.Key(0, ui.KeyTab)

	if commandText() != "close-others" {
		t.Fatalf("after 2nd Tab on 'th': query=%q, want 'close-others'", commandText())
	}
	tester.Key(ui.Shift, ui.KeyTab)

	if commandText() != "theme" {
		t.Fatalf("after Shift+Tab: query=%q, want 'theme'", commandText())
	}
	tester.Type(" ")

	if got := commandText(); got != "theme " || !tester.HasExactText("Light") {
		t.Fatalf("after typing space: input = %q, candidates = %v", got, tester.Texts())
	}
	tester.Key(0, ui.KeyTab)

	if app.window.theme.ID != "light" || app.committedThemeID() != "dark" {
		t.Fatalf("1st Tab preview: theme=%q committed=%q, want light and dark", app.window.theme.ID, app.committedThemeID())
	}
	tester.Key(0, ui.KeyTab)

	if app.window.theme.ID != "dark" || app.committedThemeID() != "dark" {
		t.Fatalf("2nd Tab preview: theme=%q committed=%q, want dark and dark", app.window.theme.ID, app.committedThemeID())
	}
	tester.Key(0, ui.KeyTab)

	if disk, err := os.ReadFile(settingsDoc.Path); err != nil || string(disk) != expected || settingsDoc.IsDirty() || settingsDoc.Editor.Buffer.String() != expected {
		t.Fatalf("preview altered settings or disk: %q, err=%v", disk, err)
	}
	tester.Key(0, ui.KeyEscape)

	if app.window.theme.ID != "dark" || app.window.overlay.Peek() != overlayNone {
		t.Fatalf("after Escape cancel: theme=%q overlay=%v, want dark and overlayNone", app.window.theme.ID, app.window.overlay.Peek())
	}

	app.openPalette()
	tester.Frame()
	tester.Type("theme ")
	tester.Key(0, ui.KeyTab)
	tester.Key(0, ui.KeyTab)
	tester.Key(ui.Shift, ui.KeyTab)

	if commandText() != "theme Light" || app.window.theme.ID != "light" {
		t.Fatalf("after Tab/Shift+Tab in theme args: query=%q theme=%q", commandText(), app.window.theme.ID)
	}
	tester.Key(0, ui.KeyEnter)

	if app.window.theme.ID != "light" || app.committedThemeID() != "light" || app.window.overlay.Peek() != overlayNone {
		t.Errorf("after Enter on 'theme Light': theme=%q committed=%q overlay=%v", app.window.theme.ID, app.committedThemeID(), app.window.overlay.Peek())
	}
	if disk, err := os.ReadFile(settingsDoc.Path); err != nil || string(disk) != manual || settingsDoc.IsDirty() {
		t.Fatalf("palette confirmation did not restore the selected theme on disk: %q, err=%v", disk, err)
	}

	// 窗口宽度变化时，补全栏和输入行的总高度始终为 60 像素。
	app.openPalette()
	tester.Resize(600, 600)
	tester.Frame()
	narrowPalette, hasNarrowPalette := tester.Find("Command palette")
	tester.Resize(1400, 600)
	tester.Frame()
	widePalette, hasWidePalette := tester.Find("Command palette")

	if !hasNarrowPalette || !hasWidePalette || widePalette.H != narrowPalette.H || widePalette.H != 60 {
		t.Errorf("wildmenu palette height: narrow=%v wide=%v, want both equal to 60", narrowPalette.H, widePalette.H)
	}
}

// TestPaletteLocale 验证命令保持英文，语言候选可按名称或标识查找，切换前不预览。
func TestPaletteLocale(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	installChinesePack(t)
	tester.SetLocale("zh")
	t.Cleanup(func() { tester.SetLocale("") })

	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("locale en")

	if !tester.HasExactText("切换界面语言。") || !tester.HasExactText("English") || tester.HasExactText("中文") {
		t.Fatalf("locale en: %v", tester.Texts())
	}
	tester.Key(0, ui.KeyTab)

	if !tester.Focused("命令面板输入框") || !tester.HasExactText("切换界面语言。") {
		t.Fatal("Tab should keep the command input focused and the interface in Chinese")
	}
	tester.Key(0, ui.KeyEscape)

	state := app.paletteContext()

	for filter, want := range map[string]string{"EN": "English", "zh": "中文", "中文": "中文"} {
		items := app.resolvePalette("locale "+filter, state).Items

		if len(items) != 1 || items[0].Label != want || items[0].Preview != nil || items[0].Run == nil {
			t.Errorf("locale %s: got %+v, want %s without preview", filter, items, want)
		}
	}
}

// TestPaletteClickKeepsTypingInQuery 验证点击面板空白处或命令后，键盘输入仍用于筛选。
func TestPaletteClickKeepsTypingInQuery(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("theme")
	panel, ok := tester.Find("Command palette")

	if !ok {
		t.Fatal("missing command palette")
	}
	// 分别点击命令说明和候选栏的右侧留白。
	for _, pointerY := range []float32{panel.Y + 5, panel.Y + panel.H - statusBarHeight - tabRowHeight/2} {
		tester.ClickAt(ui.Point{X: panel.X + panel.W - 8, Y: pointerY})

		if !tester.Focused("Command palette query") {
			t.Errorf("lost command input after clicking inside the palette at y=%g", pointerY)
		}
	}
	if err := tester.Click("theme"); err != nil {
		t.Fatal(err)
	}
	tester.Type("da")

	if !tester.HasExactText("Dark") || tester.HasExactText("Light") || app.session.activeDoc().Editor.Buffer.Len() != 0 {
		t.Fatal("typing after a click should filter theme candidates without editing the document")
	}
}

// TestPaletteReplacesEncodingPicker 验证同一快捷键可以从编码选择器切换到命令面板，再关闭面板。
func TestPaletteReplacesEncodingPicker(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)

	if err := tester.Click("UTF-8"); err != nil {
		t.Fatal(err)
	}
	if got := app.window.overlay.Peek(); got != overlayEncoding {
		t.Fatalf("clicking UTF-8 on Untitled: overlay = %v, want overlayEncoding", got)
	}
	for _, want := range []overlayKind{overlayPalette, overlayNone} {
		tester.Key(ui.Cmd|ui.Shift, ui.KeyP)

		if got := app.window.overlay.Peek(); got != want {
			t.Fatalf("Cmd+Shift+P: overlay = %v, want %v", got, want)
		}
	}
}

func TestPaletteLineEndingRefreshesTab(t *testing.T) {
	app, _ := newTestApp(t)
	file := filepath.Join(t.TempDir(), "line-endings.txt")

	if err := os.WriteFile(file, []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := app.session.open(file)

	if err != nil {
		t.Fatal(err)
	}

	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("line-ending CRLF")
	revision := app.window.revision.Peek()
	tester.Key(0, ui.KeyEnter)

	if got := doc.Editor.Buffer.LineEnding(); got != "\r\n" {
		t.Fatalf("line ending = %q, want CRLF", got)
	}
	if !doc.IsDirty() || app.window.revision.Peek() == revision {
		t.Error("line ending conversion must mark the buffer dirty and notify the tab view")
	}
	if !tester.HasExactText("CRLF") {
		t.Error("the status bar must show CRLF")
	}
}

// TestPaletteEncodingCommandsFindAliases 验证编码别名可以用于重开和保存。
func TestPaletteEncodingCommandsFindAliases(t *testing.T) {
	for _, command := range []string{"reopen-encoding", "save-encoding"} {
		t.Run(command, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			doc := app.session.activeDoc()
			doc.Editor.Buffer.Set("中文")
			dialogs.savePath = filepath.Join(t.TempDir(), "notes.txt")

			tester := ui.NewTester(app.View, 900, 600)
			t.Cleanup(tester.Close)
			tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
			tester.Type(command + " CP936")

			if !tester.HasExactText("GBK") {
				t.Fatal("CP936 should show the GBK encoding")
			}
			tester.Key(0, ui.KeyEnter)

			if doc.Encoding != "GBK" || app.window.overlay.Peek() != overlayNone {
				t.Fatalf("after Enter: encoding = %q, overlay = %v", doc.Encoding, app.window.overlay.Peek())
			}
			if command == "save-encoding" {
				data, err := os.ReadFile(dialogs.savePath)

				if err != nil || string(data) != "\xd6\xd0\xce\xc4" {
					t.Fatalf("saved GBK bytes = (%x, %v)", data, err)
				}
			}
		})
	}
}

func TestEncodingPalettePrefersDisplayNameMatches(t *testing.T) {
	app, _ := newTestApp(t)
	items := app.resolvePalette("save-encoding indows", app.paletteContext()).Items

	if len(items) == 0 || items[0].Label != "Windows-1250" {
		t.Fatal("display-name matches should appear before the windows-936 alias")
	}
}

// TestStatusPickerFollowsBuffer 验证切换标签或复用空白标签时，旧文档的选择器立即关闭。
func TestStatusPickerFollowsBuffer(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Type("draft")

	if err := tester.Click("LF"); err != nil {
		t.Fatal(err)
	}
	if app.window.overlay.Peek() != overlayEOL {
		t.Fatal("行尾选择器未打开")
	}
	item := app.menu().ItemByID("new-tab")
	item.Click(item, nil)
	tester.Frame()
	blank := app.session.activeDoc()

	if !blank.IsBlankUntitled() || app.window.overlay.Peek() != overlayNone {
		t.Fatal("新建标签后仍显示上一份文档的行尾选择器")
	}
	app.session.files.dispatch = func(func()) {}
	target := writeTestFile(t, t.TempDir(), "notes.txt")

	if err := app.openDocument(nil, target, "Open"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("UTF-8"); err != nil {
		t.Fatal(err)
	}
	if app.window.overlay.Peek() != overlayEncoding {
		t.Fatal("编码选择器未打开")
	}
	app.session.files.flush()
	tester.Frame()

	if app.session.activeDoc() != blank || blank.IsBlankUntitled() || app.window.overlay.Peek() != overlayNone {
		t.Fatal("复用空白标签后仍显示原来的编码选择器")
	}
	if err := tester.Click("LF"); err != nil {
		t.Fatal(err)
	}
	if app.window.overlay.Peek() != overlayEOL {
		t.Fatal("新文档的行尾选择器未打开")
	}
	app.applyDiskAccessFailure(blank, os.ErrPermission)
	tester.Frame()

	if !blank.Editor.ReadOnly || app.window.overlay.Peek() != overlayNone {
		t.Fatal("文档变为只读后仍显示可编辑的行尾选择器")
	}
}

// TestStatusPickerTab 键盘焦点离开选择器时应收起浮层，保留正文和选区。
func TestStatusPickerTab(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	tester.Type("draft")
	tester.Key(ui.Cmd, ui.KeyA)
	state := app.session.activeDoc().Editor
	selection := state.Selection()

	for _, label := range []string{"UTF-8", "LF", "Plain Text"} {
		for _, mods := range []ui.Modifiers{0, ui.Shift} {
			if err := tester.Click(label); err != nil {
				t.Fatal(err)
			}
			if state.Focused() || app.window.overlay.Peek() == overlayNone {
				t.Fatalf("%s 选择器未取得焦点", label)
			}
			tester.Key(mods, ui.KeyTab)

			if app.window.overlay.Peek() != overlayNone || !state.Focused() || state.Selection() != selection || state.Buffer.String() != "draft" {
				t.Fatalf("%s 按 Tab（修饰键 %v）后浮层=%v，正文焦点=%t，选区=%v", label, mods, app.window.overlay.Peek(), state.Focused(), state.Selection())
			}
		}
	}
}

// TestStatusPickerLeavesDocument 进入相邻的设置页后，已卸载的选择器不能拦截窗口快捷键。
func TestStatusPickerLeavesDocument(t *testing.T) {
	app, _ := newTestApp(t)
	layout := &app.session.layout
	document := layout.current()

	if err := app.openSettings(nil); err != nil {
		t.Fatal(err)
	}
	settings := layout.current()

	if !layout.split(settings, document, splitRight) {
		t.Fatal("设置与文档分屏失败")
	}
	app.session.focus(document)
	tester := ui.NewTester(app.View, 1280, 720)
	defer tester.Close()

	if err := tester.Click("Plain Text"); err != nil {
		t.Fatal(err)
	}
	tester.Key(ui.Shift, ui.KeyTab)

	if layout.current() != settings || app.window.overlay.Peek() != overlayNone {
		t.Fatalf("切换到设置页后焦点在 %q，浮层=%v", layout.current().content.title(), app.window.overlay.Peek())
	}
	tester.Key(ui.Cmd, ui.KeyW)

	if app.session.tabCount() != 1 || layout.current() != document {
		t.Fatal("关闭设置页后应只保留原文档")
	}
}

// TestEOLAndEncodingPickers 验证行尾和编码选择器的键盘与鼠标操作。
func TestEOLAndEncodingPickers(t *testing.T) {
	app, _ := newTestApp(t)
	file := filepath.Join(t.TempDir(), "sample.txt")
	const mixedText = "line1\nline2\r\nline3\rline4"
	const crlfText = "line1\r\nline2\r\nline3\r\nline4"

	if err := os.WriteFile(file, []byte(mixedText), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := app.session.open(file)

	if err != nil {
		t.Fatal(err)
	}

	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Frame()

	// 从混合行尾切换到 CRLF，并验证末行无换行的状态也被保留。
	tester.Click("Mixed")

	if app.window.overlay.Peek() != overlayEOL {
		t.Fatalf("overlay = %v, want overlayEOL", app.window.overlay.Peek())
	}
	tester.Click("CRLF")

	if app.window.overlay.Peek() != overlayNone {
		t.Errorf("overlay after choosing CRLF = %v, want overlayNone", app.window.overlay.Peek())
	}
	if actual := text.WithLineEndings(doc.Editor.Buffer); actual != crlfText {
		t.Fatalf("converted text = %q, want %q", actual, crlfText)
	}
	tester.Key(ui.Cmd, ui.KeyZ)

	if actual := text.WithLineEndings(doc.Editor.Buffer); actual != mixedText || doc.IsDirty() || !tester.HasExactText("Mixed") || doc.Editor.Buffer.CanUndo() {
		t.Fatalf("undo line ending conversion: text=%q dirty=%v canUndo=%v, want original clean Mixed text after one undo", actual, doc.IsDirty(), doc.Editor.Buffer.CanUndo())
	}
	tester.Key(ui.Cmd|ui.Shift, ui.KeyZ)

	if actual := text.WithLineEndings(doc.Editor.Buffer); actual != crlfText || !doc.IsDirty() || !tester.HasExactText("CRLF") {
		t.Fatalf("redo line ending conversion: text=%q dirty=%v, want CRLF text and dirty", actual, doc.IsDirty())
	}

	// 打开编码选择器，检查它是否与状态项的左边缘对齐。
	utf8Button, ok := tester.Find("UTF-8")

	if !ok {
		t.Fatal("UTF-8 status item not found")
	}
	tester.Click("UTF-8")

	if app.window.overlay.Peek() != overlayEncoding {
		t.Fatalf("overlay = %v, want overlayEncoding", app.window.overlay.Peek())
	}
	reopenDialog, ok := tester.Find("Reopen as")

	if !ok {
		t.Fatal("Reopen as dialog not found")
	}
	if reopenDialog.X != utf8Button.X {
		t.Errorf("Reopen as X = %v, want UTF-8 button X = %v", reopenDialog.X, utf8Button.X)
	}
	if reopenBottom := reopenDialog.Y + reopenDialog.H; reopenBottom != utf8Button.Y {
		t.Errorf("Reopen as bottom = %v, want UTF-8 button top = %v (1px border overlap at statusBar top)", reopenBottom, utf8Button.Y)
	}

	// 单击 CRLF 应直接切换到行尾选择器，并与状态项左对齐。
	crlfButton, ok := tester.Find("CRLF")

	if !ok {
		t.Fatal("CRLF status item not found")
	}
	tester.Click("CRLF")

	if app.window.overlay.Peek() != overlayEOL {
		t.Fatalf("single click on CRLF while encoding picker open: overlay = %v, want overlayEOL", app.window.overlay.Peek())
	}
	eolDialog, ok := tester.Find("Line endings")

	if !ok {
		t.Fatal("Line endings dialog not found")
	}
	if eolDialog.X != crlfButton.X {
		t.Errorf("Line endings X = %v, want CRLF button X = %v", eolDialog.X, crlfButton.X)
	}
	if eolBottom := eolDialog.Y + eolDialog.H; eolBottom != crlfButton.Y {
		t.Errorf("Line endings bottom = %v, want CRLF button top = %v", eolBottom, crlfButton.Y)
	}

	// 再单击 UTF-8 直接切回编码选择器，再次点击 UTF-8 应关闭它。
	tester.Click("UTF-8")

	if app.window.overlay.Peek() != overlayEncoding {
		t.Fatalf("single click on UTF-8 while EOL picker open: overlay = %v, want overlayEncoding", app.window.overlay.Peek())
	}
	tester.Click("UTF-8")

	if app.window.overlay.Peek() != overlayNone {
		t.Fatalf("second click on UTF-8 should close picker: overlay = %v, want overlayNone", app.window.overlay.Peek())
	}
	tester.Click("UTF-8")
	tester.Type("GBK")
	tester.Click("GBK")

	if doc.Encoding != "GBK" {
		t.Errorf("doc.Encoding = %q, want GBK", doc.Encoding)
	}
}

// TestPaletteExactLineEnding 验证回车采用完整名称，Tab 仍可选中同前缀的其他行尾。
func TestPaletteExactLineEnding(t *testing.T) {
	app, _ := newTestApp(t)
	buffer := app.session.activeDoc().Editor.Buffer
	buffer.Set("one\ntwo")
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)

	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("line-ending CR")
	tester.Key(0, ui.KeyEnter)

	if got := text.WithLineEndings(buffer); got != "one\rtwo" {
		t.Fatalf("line-ending CR: got %q, want CR", got)
	}

	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("line-ending cr")
	tester.Key(0, ui.KeyTab)
	tester.Key(0, ui.KeyTab)
	tester.Key(0, ui.KeyEnter)

	if got := text.WithLineEndings(buffer); got != "one\r\ntwo" {
		t.Fatalf("line-ending cr followed by two Tabs: got %q, want CRLF", got)
	}
}

// TestPaletteTargetsFocusedTab 验证聚焦非文本页时，保留关闭命令且不借用邻近文档。
func TestPaletteTargetsFocusedTab(t *testing.T) {
	app, _ := newTestApp(t)
	layout := &app.session.layout
	textTab := layout.current()
	textTab.document().Editor.Buffer.Set("untouched")
	pageTab := &tab{id: "page", content: splitTestPage{}}
	layout.add(pageTab)
	layout.split(pageTab, textTab, splitRight)
	state := app.paletteContext()

	if state.hasDocument || !state.hasTab {
		t.Fatalf("wrong palette context for a page beside a document: %+v", state)
	}
	for _, spec := range app.commandSpecs(state) {
		switch spec.Name {
		case "save", "save-as", "find", "replace", "language", "line-ending", "reopen-encoding", "save-encoding":
			if spec.IsEnabled {
				t.Errorf("unexpected document command %q for a page", spec.Name)
			}
		case "close-tab", "close-below", "close-others", "close-all":
			if !spec.IsEnabled {
				t.Errorf("missing tab command %q", spec.Name)
			}
		}
	}
	closeTab := app.resolvePalette("close-tab", state).Items[0]

	if err := closeTab.Run(nil); err != nil || layout.current() != textTab || textTab.document().Editor.Buffer.String() != "untouched" {
		t.Fatalf("closing the non-text page changed the neighboring document: %v", err)
	}
}
