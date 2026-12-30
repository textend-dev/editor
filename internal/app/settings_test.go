package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/text"
	"github.com/textend-dev/editor/locales"
)

// openSettingsFile 让测试直接编辑配置文件，按用户通过 Open File 打开的流程操作。
func (app *App) openSettingsFile() error {
	path := app.settings.Path

	if app.session.byPath(path) == nil {
		if err := app.settings.EnsureFile(); err != nil {
			return app.showError(nil, locales.ErrorOpenSettings(), err)
		}
	}
	return app.openDocument(nil, path, locales.ErrorOpenSettings())
}

// TestEditorFontFamily 保存字体时更新已有和新建的编辑器，清空后恢复默认字体。
func TestEditorFontFamily(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Type("draft")
	draft := app.session.activeDoc()
	selection := draft.Editor.Selection()
	draft.Editor.Font.Size = 16

	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	config := app.session.activeDoc()
	initial := config.Editor.Buffer.String()
	modified := strings.Replace(initial, `"fontFamily": ""`, `"fontFamily": "Menlo"`, 1)
	config.Editor.Buffer.Set(modified)

	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	if err := app.newFile(nil); err != nil {
		t.Fatal(err)
	}
	fresh := app.session.activeDoc()
	tester.Frame()

	if draft.Editor.Font.Family != "Menlo" || config.Editor.Font.Family != "Menlo" || fresh.Editor.Font.Family != "Menlo" {
		t.Fatal("保存字体后，已有文档和新建文档应使用相同的字体")
	}
	config.Editor.Buffer.Set(initial)

	if err := app.saveDocument(nil, config, ""); err != nil {
		t.Fatal(err)
	}
	if draft.Editor.Font.Family != "" || fresh.Editor.Font.Family != "" || draft.Editor.Font.Size != 16 {
		t.Fatal("清空字体名应恢复默认字体并保留字号")
	}
	if draft.Editor.Selection() != selection || !draft.IsDirty() || !draft.Editor.Buffer.Undo() || draft.Editor.Buffer.Len() != 0 {
		t.Fatal("字体切换改变了选区、草稿或撤销历史")
	}
}

// TestUserDataLayout 验证首次写入时创建配置目录，根目录的同名文件不参与设置加载。
func TestUserDataLayout(t *testing.T) {
	dir := t.TempDir()

	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	app := New()
	app.setDataDir(dir)

	if err := app.settings.Load(); err != nil {
		t.Fatal(err)
	}
	if err := app.settings.EnsureFile(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "config", "settings.json")); err != nil {
		t.Fatal(err)
	}
	if app.sessionStore.Dir != filepath.Join(dir, "session") {
		t.Fatalf("unexpected session directory: %s", app.sessionStore.Dir)
	}
}

func TestInvalidSettingsAtStartup(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		button       int
	}{
		{"quit", `{"theme":"dark",`, 1},
		{"restore", `{"theme":"dark",`, 0},
		{"invalid field", `{"files":{"hotExit":"Off"},"tabs":{"width":240}}`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			path := app.settings.Path

			if err := os.WriteFile(path, []byte(tc.source), 0o600); err != nil {
				t.Fatal(err)
			}
			dialogs.confirmResult.Button = tc.button
			err := app.settings.Load()

			if err == nil || app.resolveSettingsError(err) != (tc.button == 0) {
				t.Fatalf("unexpected startup decision for button %d, err = %v", tc.button, err)
			}
			prompt := dialogs.confirmOptions

			if prompt.Message != locales.ErrorInvalidSettings() || !slices.Equal(prompt.Buttons, []string{locales.DialogRestoreDefaults(), locales.DialogQuit()}) ||
				prompt.CancelButton != 1 || !strings.Contains(prompt.Detail, err.Error()) {
				t.Fatalf("unexpected prompt: %+v", prompt)
			}
			want := app.settings.Defaults()

			if got := app.settings.Current(); got != want {
				t.Fatalf("settings = %+v, want %+v", got, want)
			}
			data, err := os.ReadFile(path)

			if err != nil || (tc.button == 1 && string(data) != tc.source) {
				t.Fatalf("unexpected contents: %q, %v", data, err)
			}
			if tc.button == 0 {
				restarted := New()
				restarted.settings.Path = path

				if err := restarted.settings.Load(); err != nil || restarted.settings.Current() != want || !restarted.settings.HasLastValid() {
					t.Fatalf("restored settings: %q, %v", data, err)
				}
			}
		})
	}
}

func TestStartupSettingsReadError(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.settings.Path = t.TempDir()
	err := app.settings.Load()

	if err == nil || app.resolveSettingsError(err) || !slices.Equal(dialogs.confirmOptions.Buttons, []string{locales.DialogQuit()}) {
		t.Fatalf("cannot continue without reading settings: %v, %+v", err, dialogs.confirmOptions)
	}
}

func TestSaveInvalidSettings(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.window.hasFocus = func() bool { return true }
	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	const valid = `{"files":{"hotExit":"off"}, "tabs":{"width":240}, "custom":true}`
	doc.Editor.Buffer.Set(valid)

	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	before := app.settings.Current()

	for _, source := range []string{
		`{"files":{"hotExit":"Off"},"editor":{"lineNumbers":false},"tabs":{"width":300}}`,
		`{"theme":"dark",`,
	} {
		doc.Editor.Buffer.Set(source)
		prompts := 0
		dialogs.beforeConfirm = func() {
			prompts++
			data, err := os.ReadFile(doc.Path)

			if err != nil || string(data) != source || doc.IsDirty() || app.settings.Current() != before {
				t.Fatalf("before deciding: file = %q, current = %+v, dirty = %v, err = %v", data, app.settings.Current(), doc.IsDirty(), err)
			}
		}
		if err := app.saveActive(nil); err != nil {
			t.Fatal(err)
		}
		prompt := dialogs.confirmOptions

		if prompts != 1 || prompt.Message != locales.ErrorInvalidSettings() || !slices.Equal(prompt.Buttons, []string{locales.DialogRevert(), locales.DialogQuit()}) ||
			(strings.Contains(source, "Off") && (!strings.Contains(prompt.Detail, "files.hotExit") || !strings.Contains(prompt.Detail, "editor.lineNumbers"))) {
			t.Fatalf("expected one validation prompt, got %d: %+v", prompts, prompt)
		}
		if data, err := os.ReadFile(doc.Path); err != nil || string(data) != valid || doc.Editor.Buffer.String() != valid || doc.IsDirty() || app.settings.Current() != before {
			t.Fatalf("reverted file = %q, current = %+v, dirty = %v, err = %v", data, app.settings.Current(), doc.IsDirty(), err)
		}
	}
	dialogs.beforeConfirm = nil
	doc.Editor.Buffer.Set(`{"files":{"hotExit":"onExitAndWindowClose"}}`)

	if err := app.saveActive(nil); err != nil || app.hotExit() != "onExitAndWindowClose" || app.settings.Current().Tabs != app.settings.Defaults().Tabs {
		t.Fatalf("corrected settings = %+v, err = %v", app.settings.Current(), err)
	}
}

func TestWatchSettingsWithoutTab(t *testing.T) {
	app, dialogs := newTestApp(t)
	watcher := newFakeWatcherHub()
	app.session.watcher.watchFile = watcher.watch
	app.watchSettings()
	defer app.session.watcher.stopSettings()
	path := app.session.watcher.settings.path
	write := func(source string) {
		t.Helper()

		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const valid = `{"tabs":{"width":240},"other":1}`
	const invalid = `{"tabs":{"width":300},"files":{"hotExit":"Off"}}`
	write(valid)
	watcher.notify(t, path)

	if app.settings.Current().Tabs.Width != 240 || app.session.byPath(path) != nil {
		t.Fatal("external update must take effect without opening a tab")
	}
	write(invalid)
	watcher.notify(t, path)

	if app.settings.Current().Tabs.Width != 240 || dialogs.confirmOptions.Message != "" || !app.hasPendingSettingsError {
		t.Fatal("invalid settings in the background should wait for focus")
	}
	write(`{"tabs":{"width":260}}`)
	app.window.hasFocus = func() bool { return true }
	app.checkActiveFile()

	if app.settings.Current().Tabs.Width != 260 || dialogs.confirmOptions.Message != "" || app.hasPendingSettingsError {
		t.Fatal("a correction before focus must supersede the obsolete warning")
	}
	write(invalid)
	dialogs.beforeConfirm = func() { write(valid) }
	watcher.notify(t, path)

	if data, err := os.ReadFile(path); err != nil || string(data) != valid || app.settings.Current().Tabs.Width != 240 {
		t.Fatalf("revert overwrote a newer file: %q, %v", data, err)
	}
	prompts := 0
	dialogs.beforeConfirm = func() { prompts++ }
	write(invalid)
	watcher.notify(t, path)
	watcher.notify(t, path)

	if data, err := os.ReadFile(path); err != nil || string(data) != valid || prompts != 1 || app.settings.Current().Tabs.Width != 240 {
		t.Fatalf("external revert: file = %q, prompts = %d, err = %v", data, prompts, err)
	}
}

func TestSettingsOpenedBeforeNotification(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.window.hasFocus = func() bool { return true }
	hub := newFakeWatcherHub()
	app.session.watcher.watchFile = hub.watch
	app.watchSettings()
	defer app.session.watcher.stopSettings()
	path := app.session.watcher.settings.path
	write := func(source string) {
		t.Helper()

		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"tabs":{"width":256}}`)

	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	hub.notify(t, path)

	if app.settings.Current().Tabs.Width != 256 {
		t.Errorf("document loaded before the watcher notified, got width %d", app.settings.Current().Tabs.Width)
	}

	const draft = `{"tabs":{"width":300}}`
	doc.Editor.Buffer.Set(draft)
	dialogs.diskChangeChoices = []diskChangeChoice{diskChangeKeepChanges, diskChangeReload}
	write(`{"tabs":{"width":280}}`)
	hub.notify(t, path)

	if dialogs.diskChangePrompts != 1 || doc.Editor.Buffer.String() != draft || !doc.IsDirty() || app.settings.Current().Tabs.Width != 256 {
		t.Errorf("Keep Changes: draft=%q, width=%d, prompts=%d", doc.Editor.Buffer.String(), app.settings.Current().Tabs.Width, dialogs.diskChangePrompts)
	}
	write(`{"tabs":{"width":290}}`)
	hub.notify(t, path)

	if dialogs.diskChangePrompts != 2 || doc.IsDirty() || app.settings.Current().Tabs.Width != 290 {
		t.Fatalf("Reload: width=%d, prompts=%d", app.settings.Current().Tabs.Width, dialogs.diskChangePrompts)
	}
	if err := app.closeActiveTab(nil); err != nil {
		t.Fatal(err)
	}
	write(draft)
	hub.notify(t, path)

	if app.settings.Current().Tabs.Width != 300 || app.session.byPath(path) != nil {
		t.Fatal("closing the tab stopped the settings subscription")
	}
}

func TestSettingsRevertRestoresEncoding(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.window.hasFocus = func() bool { return true }
	app.watchSettings()
	defer app.session.watcher.stopSettings()
	const source = `{"theme":"light","custom":"中文"}` + "\r\n"
	if err := os.WriteFile(app.settings.Path, []byte(testUTF8BOM+source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("save-encoding utf16le")
	tester.Key(0, ui.KeyEnter)

	doc := app.session.activeDoc()
	if dialogs.confirmOptions.Message != locales.ErrorInvalidSettings() || !tester.HasExactText("UTF-8 BOM") {
		t.Fatalf("prompt = %q, encoding = %q", dialogs.confirmOptions.Message, text.EncodingLabel(doc))
	}
	assertUTF8BOMDiskText(t, doc.Path, testUTF8BOM+source)
	if got := text.WithLineEndings(doc.Editor.Buffer); got != source || doc.IsDirty() {
		t.Fatalf("reverted text = %q, dirty = %v", got, doc.IsDirty())
	}
}

func TestSettingsRevertPreservesLaterInput(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.window.hasFocus = func() bool { return true }
	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	original := doc.Editor.Buffer.String()
	app.session.files.dispatch = func(func()) {}
	doc.Editor.Buffer.Set(`{"theme":`)

	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	const draft = `{"theme":"dark"}`
	doc.Editor.Buffer.Set(draft)
	app.session.files.flush()

	if disk, err := os.ReadFile(doc.Path); err != nil || string(disk) != original || !doc.IsDirty() || doc.Editor.Buffer.String() != draft || app.committedThemeID() != "light" {
		t.Fatalf("revert changed later input: file=%q, draft=%q, dirty=%v, err=%v", disk, doc.Editor.Buffer.String(), doc.IsDirty(), err)
	}
	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	app.session.files.flush()

	if doc.IsDirty() || app.committedThemeID() != "dark" || dialogs.diskChangePrompts != 0 {
		t.Fatal("saving the new draft after revert must not cause a conflict")
	}
}

func TestThemeCommandRespectsUnopenedFileWritePermission(t *testing.T) {
	app, dialogs := newTestApp(t)
	path := app.settings.Path
	const source = `{"theme":"light"}`

	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	removeWritePermission(t, path)

	if err := app.setTheme(nil, "dark"); !errors.Is(err, os.ErrPermission) || len(dialogs.errors) != 1 {
		t.Fatalf("expected one permission error, got %v and %v", err, dialogs.errors)
	}
	data, err := os.ReadFile(path)

	if err != nil || string(data) != source || app.committedThemeID() != "light" {
		t.Fatalf("failed write changed the file or theme, file = (%q, %v), theme = %q", data, err, app.committedThemeID())
	}
}

func TestThemeCommandEditsMissingSettingsTabBeforeSaving(t *testing.T) {
	for _, shouldSave := range []bool{false, true} {
		name := "cancel Save As"

		if shouldSave {
			name = "save at the original path"
		}
		t.Run(name, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			app.window.hasFocus = func() bool { return true }
			path := app.settings.Path
			const source = `{"tabs":{"width":220},"customKey":42,"theme":"light"}`
			want := strings.Replace(source, "light", "dark", 1)

			if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := app.settings.Load(); err != nil {
				t.Fatal(err)
			}
			if err := app.openSettingsFile(); err != nil {
				t.Fatal(err)
			}
			doc := app.session.activeDoc()

			if err := app.newFile(nil); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if shouldSave {
				dialogs.savePath = path
			}
			dialogs.beforeSave = func() {
				if app.session.activeDoc() != doc || doc.Editor.Buffer.String() != want || !doc.IsDirty() {
					t.Fatal("Save As should see the edited settings tab with its other settings intact")
				}
			}
			if err := app.setTheme(nil, "dark"); err != nil {
				t.Fatal(err)
			}
			if dialogs.saveDefaultPath != doc.Path || doc.Editor.Buffer.String() != want || doc.IsDirty() == shouldSave {
				t.Fatalf("settings tab = %q, dirty = %v, Save As starts at %q", doc.Editor.Buffer.String(), doc.IsDirty(), dialogs.saveDefaultPath)
			}
			data, err := os.ReadFile(path)

			if shouldSave {
				if err != nil || string(data) != want || app.committedThemeID() != "dark" {
					t.Fatalf("saved settings = (%q, %v), theme = %q", data, err, app.committedThemeID())
				}
			} else if !errors.Is(err, os.ErrNotExist) || app.committedThemeID() != "light" {
				t.Fatalf("cancel should preserve the edited tab and original theme, disk = (%q, %v)", data, err)
			}
			if app.settings.Current().Tabs.Width != 220 || !doc.Editor.Buffer.Undo() || doc.Editor.Buffer.String() != source {
				t.Fatal("the command must preserve the width and be one undoable edit")
			}
		})
	}
}

func TestOpenSettingsReusesMissingOpenTab(t *testing.T) {
	app, _ := newTestApp(t)

	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	settingsDoc := app.session.activeDoc()
	source := settingsDoc.Editor.Buffer.String()

	if err := os.Remove(settingsDoc.Path); err != nil {
		t.Fatal(err)
	}
	if err := app.newFile(nil); err != nil {
		t.Fatal(err)
	}
	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	if app.session.activeDoc() != settingsDoc || settingsDoc.Editor.Buffer.String() != source {
		t.Fatal("opening settings should focus the existing tab and keep its contents")
	}
	if _, err := os.Stat(settingsDoc.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("focusing the open tab should leave the disk file missing: %v", err)
	}
}

func TestThemeCommandUsesOrdinarySaveConflict(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.window.hasFocus = func() bool { return true }
	path := app.settings.Path
	const source = `{"tabs":{"width":220},"theme":"light"}`

	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	external := strings.Replace(source, "220", "260", 1)

	if err := os.WriteFile(path, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	dialogs.diskChangeChoices = []diskChangeChoice{diskChangeKeepChanges}

	if err := app.setTheme(nil, "dark"); err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(source, "light", "dark", 1)

	if dialogs.diskChangePrompts != 1 || doc.Editor.Buffer.String() != want || !doc.IsDirty() {
		t.Fatalf("Keep Changes should retain the edited settings tab, got %q, prompts = %d", doc.Editor.Buffer.String(), dialogs.diskChangePrompts)
	}
	if disk, err := os.ReadFile(path); err != nil || string(disk) != external {
		t.Fatalf("the external version must survive the conflict, got (%q, %v)", disk, err)
	}
}

func TestSettingsSymlinkSurvivesEditingAndThemeCommand(t *testing.T) {
	app, dialogs := newTestApp(t)
	link := app.settings.Path
	relativeTarget := filepath.Join("shared", "preferences.json")
	target := filepath.Join(filepath.Dir(link), relativeTarget)

	if err := os.Mkdir(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	const source = "{\n  \"customKey\": 12,\n  \"theme\": \"light\",\n  \"editor\": {\"lineNumbers\": \"on\"}\n}\n"

	if err := os.WriteFile(target, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(relativeTarget, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create a file symlink: %v", err)
		}
		t.Fatal(err)
	}
	assertSaved := func(expected string) {
		t.Helper()

		if actual, err := os.Readlink(link); err != nil || actual != relativeTarget {
			t.Errorf("settings symlink = (%q, %v), want (%q, nil)", actual, err, relativeTarget)
		}
		if actual, err := os.ReadFile(target); err != nil || string(actual) != expected {
			t.Errorf("settings target = (%q, %v), want (%q, nil)", actual, err, expected)
		}
	}

	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Frame()

	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	doc := app.session.activeDoc()

	if doc == nil || doc != app.session.byPath(target) || doc.Editor.Buffer.String() != source {
		t.Fatal("Open File did not open the linked settings file")
	}
	edited := strings.Replace(source, `"on"`, `"off"`, 1)
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type(edited)
	tester.Key(ui.Cmd, ui.KeyS)
	assertSaved(edited)

	if app.settings.Current().Editor.LineNumbers != "off" || doc.Editor.LineNumbers != editor.LineNumbersOff || doc.IsDirty() {
		t.Fatal("Cmd+S did not apply the saved setting")
	}

	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("theme dark")
	tester.Key(0, ui.KeyEnter)
	expected := strings.Replace(edited, "light", "dark", 1)
	assertSaved(expected)

	if app.committedThemeID() != "dark" || app.window.theme.ID != "dark" || doc.Editor.Buffer.String() != expected || doc.IsDirty() || len(dialogs.errors) != 0 {
		t.Fatalf("theme command did not update the active theme and saved tab, dialogs = %v", dialogs.errors)
	}
}

// TestSaveSettingsResolvesLinkAfterOpening 验证打开设置后软链接变化时重新确认配置目标。
func TestSaveSettingsResolvesLinkAfterOpening(t *testing.T) {
	app, _ := newTestApp(t)

	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	link := app.settings.Path
	target := filepath.Join(filepath.Dir(link), "preferences.json")

	if err := os.Rename(link, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create a file symlink: %v", err)
		}
		t.Fatal(err)
	}
	const edited = `{"tabs":{"width":240}}`
	app.session.activeDoc().Editor.Buffer.Set(edited)

	if err := app.saveActive(nil); err != nil {
		t.Fatal(err)
	}
	if actual, err := os.Readlink(link); err != nil || actual != target {
		t.Errorf("settings symlink = (%q, %v), want (%q, nil)", actual, err, target)
	}
	if actual, err := os.ReadFile(target); err != nil || string(actual) != edited || app.settings.Current().Tabs.Width != 240 {
		t.Errorf("settings target = (%q, %v), active width = %d, want %q and width 240", actual, err, app.settings.Current().Tabs.Width, edited)
	}
}

// TestExternalSettingsMatchingDraftTakesEffect 验证磁盘内容与设置草稿一致时立即应用。
func TestExternalSettingsMatchingDraftTakesEffect(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.window.hasFocus = func() bool { return true }
	watcher := newFakeWatcherHub()
	app.session.watcher.watchFile = watcher.watch
	path := app.settings.Path
	const original = `{"editor":{"lineNumbers":"on"}}`
	const draft = `{"editor":{"lineNumbers":"off"}}`

	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)

	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	doc := app.session.byPath(path)

	if doc == nil || app.session.activeDoc() != doc {
		t.Fatal("Open File did not open settings.json")
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type(draft)
	buffer := doc.Editor.Buffer

	if !doc.IsDirty() || buffer.String() != draft || doc.Editor.LineNumbers != editor.LineNumbersOn {
		t.Fatal("editing settings without saving should leave line numbers enabled")
	}

	if err := os.WriteFile(path, []byte(draft), 0o600); err != nil {
		t.Fatal(err)
	}
	watcher.notify(t, doc.Path)
	tester.Frame()

	if doc.IsDirty() || doc.Editor.Buffer != buffer || buffer.String() != draft || !buffer.CanUndo() {
		t.Error("an external save matching the draft should make the tab clean and preserve its undo history")
	}
	if dialogs.diskChangePrompts != 0 || len(dialogs.errors) != 0 {
		t.Errorf("external save of the same settings opened dialogs: conflicts = %d, errors = %v", dialogs.diskChangePrompts, dialogs.errors)
	}
	if actual := app.settings.Current().Editor.LineNumbers; actual != "off" || doc.Editor.LineNumbers != editor.LineNumbersOff {
		t.Errorf("after external save, setting is %q and editor is %v, want line numbers off", actual, doc.Editor.LineNumbers)
	}

	if err := os.WriteFile(path, []byte(`{"editor":{"lineNumbers":false},"tabs":{"width":224}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	watcher.notify(t, doc.Path)
	tester.Frame()

	if current := app.settings.Current(); current.Editor.LineNumbers != "off" || current.Tabs.Width != 160 || len(dialogs.errors) != 0 || buffer.String() != draft || dialogs.confirmOptions.Message != locales.ErrorInvalidSettings() {
		t.Fatalf("external change: settings = %+v, errors = %v", current, dialogs.errors)
	}
}

func TestThemeCommandSavesIncompleteSettings(t *testing.T) {
	for _, tc := range []struct{ draft, saved string }{
		{`{"theme":"light","tabs":{"width":`, `{"theme":"dark","tabs":{"width":`},
		{`{"theme":`, `{"theme":`},
	} {
		app, dialogs := newTestApp(t)
		app.window.hasFocus = func() bool { return true }
		if err := app.openSettingsFile(); err != nil {
			t.Fatal(err)
		}
		doc := app.session.activeDoc()
		original := doc.Editor.Buffer.String()
		tester := ui.NewTester(app.View, 900, 600)
		t.Cleanup(tester.Close)
		tester.Frame()
		doc.Editor.Buffer.Set(tc.draft)
		prompts := 0
		dialogs.beforeConfirm = func() {
			prompts++

			if data, err := os.ReadFile(doc.Path); err != nil || string(data) != tc.saved || app.committedThemeID() != "light" {
				t.Fatalf("before revert: file = %q, theme = %q, err = %v", data, app.committedThemeID(), err)
			}
		}
		tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
		tester.Type("theme dark")
		tester.Key(0, ui.KeyEnter)
		tester.Frame()

		if prompts != 1 || len(dialogs.errors) != 0 || app.window.overlay.Peek() != overlayNone || app.window.theme.ID != "light" || app.committedThemeID() != "light" || doc.Editor.Buffer.String() != original || doc.IsDirty() {
			t.Fatalf("after revert: prompts=%d, draft=%q, theme=%s, errors=%v", prompts, doc.Editor.Buffer.String(), app.window.theme.ID, dialogs.errors)
		}
	}
}

func TestThemeCommandPreservesSavedSettingsUndoHistory(t *testing.T) {
	app, _ := newTestApp(t)
	path := app.settings.Path
	const original = "{\r\n  \"clés\": 12,\r  \"theme\": \"light\"\n}\r\n"

	if err := os.WriteFile(path, []byte("\ufeff"+original), 0o600); err != nil {
		t.Fatal(err)
	}

	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)

	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	doc := app.session.byPath(path)

	if doc == nil || app.session.activeDoc() != doc {
		t.Fatal("Open File did not open settings.json")
	}
	assertBuffer := func(want string, wantDirty bool) {
		t.Helper()

		if actual := text.WithLineEndings(doc.Editor.Buffer); actual != want || doc.IsDirty() != wantDirty {
			t.Fatalf("settings buffer = %q, dirty = %v, want %q, dirty = %v", actual, doc.IsDirty(), want, wantDirty)
		}
	}
	assertDisk := func(want string) {
		t.Helper()

		if data, err := os.ReadFile(path); err != nil || string(data) != "\ufeff"+want {
			t.Fatalf("settings file = (%q, %v), want %q", data, err, want)
		}
	}

	tester.Type(" ")
	tester.Key(ui.Cmd, ui.KeyS)
	edited := " " + original
	assertBuffer(edited, false)
	assertDisk(edited)

	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("theme dark")
	tester.Key(0, ui.KeyEnter)
	updated := strings.Replace(edited, "light", "dark", 1)
	assertBuffer(updated, false)
	assertDisk(updated)

	if app.committedThemeID() != "dark" {
		t.Fatal("the saved settings with a UTF-8 BOM should take effect")
	}

	tester.Key(ui.Cmd, ui.KeyZ)
	assertBuffer(edited, true)
	tester.Key(ui.Cmd, ui.KeyZ)
	assertBuffer(original, true)
	assertDisk(updated)

	tester.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	assertBuffer(edited, true)
	tester.Key(ui.Cmd|ui.Shift, ui.KeyZ)
	assertBuffer(updated, false)
	assertDisk(updated)
}

func TestSetThemePreservesDirtySettingsSelectionAndLineEndings(t *testing.T) {
	app, _ := newTestApp(t)
	source := "{\r\n  \"clés\": 12,\r  \"theme\": \"light\"\n}\r\n"

	if err := os.WriteFile(app.settings.Path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	buffer := doc.Editor.Buffer
	position := strings.Index(buffer.String(), "12") + len("12")
	buffer.Edit(editor.Edit{Start: position, End: position, Text: "3"})
	precedingEdit := strings.Replace(source, "12", "123", 1)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	selection := editor.Selection{Anchor: position - 2, Head: position}
	doc.Editor.SetSelections(selection)
	tester.Frame()

	if err := app.setTheme(nil, "dark"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()

	if actual := doc.Editor.Selection(); actual != selection {
		t.Errorf("selection after theme patch = %+v, want %+v", actual, selection)
	}
	readText := func() string {
		t.Helper()
		var actual bytes.Buffer

		if _, err := buffer.WriteTo(&actual); err != nil {
			t.Fatal(err)
		}
		return actual.String()
	}
	expected := strings.Replace(precedingEdit, "light", "dark", 1)

	if actual := readText(); actual != expected || doc.IsDirty() || app.committedThemeID() != "dark" {
		t.Errorf("patched buffer = %q, dirty = %v, want %q saved", actual, doc.IsDirty(), expected)
	}
	if !buffer.Undo() || readText() != precedingEdit {
		t.Fatalf("undo of theme patch should preserve previous edit and its line endings")
	}
	if !buffer.Undo() || readText() != source {
		t.Fatalf("second undo should restore original buffer exactly")
	}
	disk, err := os.ReadFile(app.settings.Path)

	if err != nil || string(disk) != expected {
		t.Errorf("disk = (%q, %v), want the whole edited buffer %q", disk, err, expected)
	}
}

// TestSameThemeIDReplacesColors 验证主题 ID 不变时，窗口和已有编辑器仍接收新配色。
func TestSameThemeIDReplacesColors(t *testing.T) {
	app, _ := newTestApp(t)
	doc := app.session.activeDoc()
	doc.Editor.Buffer.Set("unsaved draft")
	original := app.window.theme
	reloaded := original
	reloaded.UI = ui.LightTheme()
	reloaded.UI.Accent = reloaded.UI.Danger
	reloaded.Editor = editor.DefaultTheme(reloaded.UI)
	app.applyEditorSettings(app.settings.Current().Editor, reloaded)

	if app.window.theme != reloaded || doc.Editor.Theme != reloaded.Editor || doc.Editor.Buffer.String() != "unsaved draft" || !doc.Editor.Buffer.CanUndo() {
		t.Fatal("same-ID reload should update both palettes without replacing the document")
	}
	app.applyThemeVariant(original.ID)

	if app.window.theme != original || doc.Editor.Theme != original.Editor {
		t.Fatal("restoring a theme with the same ID did not refresh colors")
	}
}

// TestThemeCommandInsertsMissingKey 验证缺少主题键时使用原缩进和插入处行尾，保存后可单步撤销。
func TestThemeCommandInsertsMissingKey(t *testing.T) {
	app, _ := newTestApp(t)

	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	const draft = "{\r\n\t\"custom\": {\"theme\": \"local\"},\r\n\t\"tabs\": {\"width\": 242}\n}\r\n"
	const expected = "{\r\n\t\"custom\": {\"theme\": \"local\"},\r\n\t\"tabs\": {\"width\": 242},\n\t\"theme\": \"dark\"\n}\r\n"
	doc := app.session.activeDoc()
	buffer := doc.Editor.Buffer
	buffer.EditWithLineEndings(editor.Edit{End: buffer.Len(), Text: draft})

	if err := app.setTheme(nil, "dark"); err != nil {
		t.Fatal(err)
	}
	if actual, err := os.ReadFile(doc.Path); err != nil || string(actual) != expected || doc.IsDirty() {
		t.Fatalf("saved settings = %q, err = %v, want %q", actual, err, expected)
	}
	if !buffer.Undo() || text.WithLineEndings(buffer) != draft || !doc.IsDirty() {
		t.Fatal("undo must remove only the inserted top-level theme key")
	}
}

// TestThemeCommandQueuedSave 验证手改与主题修改共用一次完整保存，写盘期间撤销也不丢历史。
func TestThemeCommandQueuedSave(t *testing.T) {
	for _, timing := range []string{"undo after save", "undo while saving"} {
		t.Run(timing, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			path := app.settings.Path
			const original = "{\r\n\t\"theme\"  :  \"light\",\r\n\t\"custom\": {\"theme\":\"light\"}\n}\r\n"
			const manual = "{\r\n\t\"theme\"  :  \"light\",\r\n\t\"custom\": {\"theme\":\"light\"},\n\t\"tabs\": {\"width\": 248}\n}\r\n"
			saved := strings.Replace(manual, `"light"`, `"dark"`, 1)

			if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := app.openSettingsFile(); err != nil {
				t.Fatal(err)
			}
			doc := app.session.activeDoc()
			buffer := doc.Editor.Buffer
			buffer.EditWithLineEndings(editor.Edit{End: buffer.Len(), Text: manual})
			queue := &app.session.files
			callbacks := make(chan func(), 1)
			queue.dispatch = func(complete func()) { callbacks <- complete }
			tester := ui.NewTester(app.View, 900, 600)
			t.Cleanup(tester.Close)
			tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
			tester.Type("theme dark")
			tester.Key(0, ui.KeyEnter)

			if queue.result == nil || text.WithLineEndings(buffer) != saved || !doc.IsDirty() {
				t.Fatal("the command must edit just the top-level value before submitting the full draft")
			}
			if timing == "undo while saving" {
				tester.Key(ui.Cmd, ui.KeyZ)
			}

			// 按事件循环的交付顺序处理读盘核对及随后的写入结果。
			for queue.result != nil {
				complete := <-callbacks
				complete()
			}
			if disk, err := os.ReadFile(path); err != nil || string(disk) != saved || len(dialogs.errors) != 0 {
				t.Fatalf("saved settings = %q, err = %v, dialogs = %v", disk, err, dialogs.errors)
			}
			if app.committedThemeID() != "dark" || app.window.theme.ID != "dark" || app.settings.Current().Tabs.Width != 248 {
				t.Fatal("both the selected theme and the manual changes must take effect")
			}
			if timing == "undo after save" {
				if doc.IsDirty() {
					t.Fatal("the saved document should be clean before undo")
				}
				tester.Key(ui.Cmd, ui.KeyZ)
			}

			if text.WithLineEndings(buffer) != manual || !doc.IsDirty() {
				t.Fatalf("undo lost manual edits: %q", text.WithLineEndings(buffer))
			}
			tester.Key(ui.Cmd|ui.Shift, ui.KeyZ)

			if text.WithLineEndings(buffer) != saved || doc.IsDirty() {
				t.Fatalf("redo failed to restore the saved theme and hand edits: %q", text.WithLineEndings(buffer))
			}
			tester.Key(ui.Cmd, ui.KeyZ)
			tester.Key(ui.Cmd, ui.KeyZ)

			if text.WithLineEndings(buffer) != original {
				t.Fatal("the earlier manual edit must remain a separate undo step")
			}
		})
	}
}
