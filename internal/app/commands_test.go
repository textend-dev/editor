package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/text"
)

// TestPaletteThemeSwitchAndDirtySettingsSync 检查主题预览、确认和取消时的配置同步。
func TestPaletteThemeSwitchAndDirtySettingsSync(t *testing.T) {
	app, _ := newTestApp(t)

	if err := app.openSettings(nil); err != nil {
		t.Fatalf("openSettings: %v", err)
	}
	settingsDoc := app.session.activeDoc()
	// 模拟用户编辑后尚未保存的有效配置。
	settingsDoc.Editor.Buffer.Set("{\n  \"customKey\": 123,\n  \"theme\": \"ayu-light\"\n}\n")

	if !settingsDoc.IsDirty() {
		t.Fatal("settings.json should be dirty")
	}

	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Frame()
	commandText := func() string {
		t.Helper()

		for _, node := range tester.Access().Nodes {
			if node.Label == "Command palette query" {
				return node.Value
			}
		}
		t.Fatal("command palette input was not found")
		return ""
	}

	// 从命令列表末尾进入主题选择，再用鼠标提交。
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)

	if app.overlaySignal.Peek() != overlayPalette {
		t.Fatalf("after Cmd+Shift+P, overlay = %v, want overlayPalette", app.overlaySignal.Peek())
	}
	tester.Key(ui.Shift, ui.KeyTab)

	if commandText() != "theme" {
		t.Fatalf("after Shift+Tab to last command, paletteQuery = %q, want %q", commandText(), "theme")
	}
	tester.Key(0, ui.KeyEnter)

	if commandText() != "theme " {
		t.Fatalf("after Enter on theme, paletteQuery = %q, want %q", commandText(), "theme ")
	}
	tester.Click("ayu-mirage")

	if app.theme.ID != "ayu-mirage" {
		t.Errorf("theme = %q, want ayu-mirage", app.theme.ID)
	}
	if !settingsDoc.IsDirty() {
		t.Errorf("dirty settings.json should stay dirty after programmatic patch")
	}
	bufferText := settingsDoc.Editor.Buffer.String()

	if !strings.Contains(bufferText, `"customKey": 123`) || !strings.Contains(bufferText, `"theme": "ayu-mirage"`) {
		t.Errorf("settings buffer text = %s", bufferText)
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

	if got := commandText(); got != "theme " || !tester.HasExactText("ayu-light") {
		t.Fatalf("after typing space: input = %q, candidates = %v", got, tester.Texts())
	}
	tester.Key(0, ui.KeyTab)

	if app.theme.ID != "ayu-light" || app.committedThemeID() != "ayu-mirage" {
		t.Fatalf("1st Tab preview: theme=%q committed=%q, want ayu-light and ayu-mirage", app.theme.ID, app.committedThemeID())
	}
	tester.Key(0, ui.KeyTab)

	if app.theme.ID != "ayu-dark" || app.committedThemeID() != "ayu-mirage" {
		t.Fatalf("2nd Tab preview: theme=%q committed=%q, want ayu-dark and ayu-mirage", app.theme.ID, app.committedThemeID())
	}
	// 按 Esc 取消预览，恢复已提交的 ayu-mirage。
	tester.Key(0, ui.KeyEscape)

	if app.theme.ID != "ayu-mirage" || app.overlaySignal.Peek() != overlayNone {
		t.Fatalf("after Escape cancel: theme=%q overlay=%v, want ayu-mirage and overlayNone", app.theme.ID, app.overlaySignal.Peek())
	}

	// 再次打开，Tab 预览到 ayu-dark，按 Enter 正式提交应用。
	app.openPalette()
	tester.Frame()
	tester.Type("theme ")
	tester.Key(0, ui.KeyTab)
	tester.Key(0, ui.KeyTab)
	tester.Key(0, ui.KeyTab)
	tester.Key(ui.Shift, ui.KeyTab)

	if commandText() != "theme ayu-dark" || app.theme.ID != "ayu-dark" {
		t.Fatalf("after Tab/Shift+Tab in theme args: query=%q theme=%q", commandText(), app.theme.ID)
	}
	tester.Key(0, ui.KeyEnter)

	if app.theme.ID != "ayu-dark" || app.committedThemeID() != "ayu-dark" || app.overlaySignal.Peek() != overlayNone {
		t.Errorf("after Enter on 'theme ayu-dark': theme=%q committed=%q overlay=%v", app.theme.ID, app.committedThemeID(), app.overlaySignal.Peek())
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
	tester.Type("ayu-d")

	if !tester.HasExactText("ayu-dark") || tester.HasExactText("ayu-light") || app.session.activeDoc().Editor.Buffer.Len() != 0 {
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
	if got := app.overlaySignal.Peek(); got != overlayEncoding {
		t.Fatalf("clicking UTF-8 on Untitled: overlay = %v, want overlayEncoding", got)
	}
	for _, want := range []overlayKind{overlayPalette, overlayNone} {
		tester.Key(ui.Cmd|ui.Shift, ui.KeyP)

		if got := app.overlaySignal.Peek(); got != want {
			t.Fatalf("Cmd+Shift+P: overlay = %v, want %v", got, want)
		}
	}
}

// TestPaletteLineEndingRefreshesTab 检查命令面板转换行尾后标签和状态栏的更新。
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
	revision := app.documentRevision.Peek()
	tester.Key(0, ui.KeyEnter)

	if got := doc.Editor.Buffer.LineEnding(); got != "\r\n" {
		t.Fatalf("line ending = %q, want CRLF", got)
	}
	if !doc.IsDirty() || app.documentRevision.Peek() == revision {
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

			if doc.Encoding != "GBK" || app.overlaySignal.Peek() != overlayNone {
				t.Fatalf("after Enter: encoding = %q, overlay = %v", doc.Encoding, app.overlaySignal.Peek())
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

// TestEncodingPalettePrefersDisplayNameMatches 验证编码名称匹配优先于别名匹配。
func TestEncodingPalettePrefersDisplayNameMatches(t *testing.T) {
	app, _ := newTestApp(t)
	items := app.resolvePalette("save-encoding indows", app.paletteContext()).Items

	if len(items) == 0 || items[0].Label != "Windows-1250" {
		t.Fatal("display-name matches should appear before the windows-936 alias")
	}
}

// TestEOLAndEncodingPickers 检查行尾与编码选择器的切换、定位和行尾转换的撤销。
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

	if app.overlaySignal.Peek() != overlayEOL {
		t.Fatalf("overlay = %v, want overlayEOL", app.overlaySignal.Peek())
	}
	tester.Click("CRLF")

	if app.overlaySignal.Peek() != overlayNone {
		t.Errorf("overlay after choosing CRLF = %v, want overlayNone", app.overlaySignal.Peek())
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

	if app.overlaySignal.Peek() != overlayEncoding {
		t.Fatalf("overlay = %v, want overlayEncoding", app.overlaySignal.Peek())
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

	if app.overlaySignal.Peek() != overlayEOL {
		t.Fatalf("single click on CRLF while encoding picker open: overlay = %v, want overlayEOL", app.overlaySignal.Peek())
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

	if app.overlaySignal.Peek() != overlayEncoding {
		t.Fatalf("single click on UTF-8 while EOL picker open: overlay = %v, want overlayEncoding", app.overlaySignal.Peek())
	}
	tester.Click("UTF-8")

	if app.overlaySignal.Peek() != overlayNone {
		t.Fatalf("second click on UTF-8 should close picker: overlay = %v, want overlayNone", app.overlaySignal.Peek())
	}
	tester.Click("UTF-8")
	// 输入搜索词后选择 GBK。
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
		case "save", "save-as", "find", "replace", "line-ending", "reopen-encoding", "save-encoding":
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
