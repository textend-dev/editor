package app

import (
	"os"
	"runtime"
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/locales"
)

// TestPreferencesMenu 验证偏好设置仅在平台指定的菜单中出现，菜单和命令面板的主题选项一致。
func TestPreferencesMenu(t *testing.T) {
	app, _ := newTestApp(t)
	want := []string{"open-settings", "locale", "theme"}

	for _, isMac := range []bool{false, true} {
		if isMac && runtime.GOOS != "darwin" {
			// MyGo 在其他平台会移除 macOS 专用菜单角色。
			continue
		}
		menu := app.platformMenu(isMac)
		var ids []string

		for _, item := range menu.Items() {
			for _, action := range item.Submenu {
				if slices.Contains(want, action.ID) {
					if (isMac && item.Role != mygo.RoleAppMenu) || (!isMac && item.Label != locales.MenuPreferences()) {
						t.Fatalf("unexpected parent menu %q for %q", item.Label, action.ID)
					}
					ids = append(ids, action.ID)
				} else if isMac && item.Role == mygo.RoleAppMenu {
					if action.ID == "check-updates" && len(ids) != 0 || action.Role == mygo.RoleServices && len(ids) != len(want) {
						t.Fatal("preferences should be between updates and services")
					}
				}
			}
		}

		if !slices.Equal(ids, want) || menu.ItemByID("open-settings").Badge != ui.ShortcutText(ui.Cmd, ui.KeyComma) {
			t.Fatalf("unexpected preferences order or shortcut: %v", ids)
		}
		choices := menu.ItemByID("theme").Submenu
		candidates := app.resolvePalette("theme ", app.paletteContext()).Items

		if len(choices) != 2 || len(choices) != len(candidates) {
			t.Fatalf("theme choices = %v, candidates = %v", choices, candidates)
		}
		for index, choice := range choices {
			if choice.Type != mygo.MenuItemRadio || choice.Label != candidates[index].Label || choice.IsChecked() != candidates[index].IsActive {
				t.Fatalf("menu and palette differ on theme %q", choice.Label)
			}
		}
	}
}

// TestThemeSelectionRetainsUnavailableID 验证回退及预览不会覆盖原选择，只有主动选择才写盘。
func TestThemeSelectionRetainsUnavailableID(t *testing.T) {
	app, _ := newTestApp(t)
	path := app.settings.Path
	const source = `{"theme":"evening","other":1}`

	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := app.settings.Load(); err != nil {
		t.Fatal(err)
	}
	if app.committedThemeID() != "evening" || app.window.theme.ID != "light" || !app.menu().ItemByID("theme-light").IsChecked() {
		t.Fatal("a missing variant should display Light and retain the configured ID")
	}
	app.openPalette()
	app.applyThemeVariant("dark")

	if !app.menu().ItemByID("theme-light").IsChecked() || app.window.theme.ID != "dark" {
		t.Fatal("the preview should not move the menu checkmark")
	}
	app.closeOverlay()

	if actual, err := os.ReadFile(path); err != nil || string(actual) != source || app.window.theme.ID != "light" || app.committedThemeID() != "evening" {
		t.Fatalf("canceling preview changed settings: %q, %v", actual, err)
	}
	dark := app.menu().ItemByID("theme-dark")
	dark.Click(dark, nil)

	if actual, err := os.ReadFile(path); err != nil || string(actual) != `{"theme":"dark","other":1}` || app.window.theme.ID != "dark" || !app.menu().ItemByID("theme-dark").IsChecked() {
		t.Fatalf("theme menu did not save the selection: %q, %v", actual, err)
	}
}

// TestThemeMenuTracksSavedSelection 验证 MyGo 提前勾选的菜单项会在保存失败时复原。
func TestThemeMenuTracksSavedSelection(t *testing.T) {
	app, dialogs := newTestApp(t)
	previous := mygo.App.Menu()
	menu := app.menu()
	mygo.App.SetMenu(menu)
	t.Cleanup(func() { mygo.App.SetMenu(previous) })

	if err := app.openSettingsFile(); err != nil {
		t.Fatal(err)
	}
	doc := app.session.activeDoc()
	doc.Editor.Buffer.Set(`{"theme":"light"}`)
	doc.SetAccessLocked(true)
	dark := menu.ItemByID("theme-dark")
	light := menu.ItemByID("theme-light")
	dark.SetChecked(true)
	dark.Click(dark, nil)

	if !light.IsChecked() || dark.IsChecked() || len(dialogs.errors) != 1 || !doc.IsDirty() || app.committedThemeID() != "light" {
		t.Fatal("a failed save must preserve the draft and restore the menu checkmark")
	}
	doc.SetAccessLocked(false)
	doc.Editor.Buffer.Set(`{"theme":"dark","tabs":{"width":188}}`)
	dark.SetChecked(true)
	dark.Click(dark, nil)

	if !dark.IsChecked() || light.IsChecked() || doc.IsDirty() || app.settings.Current().Tabs.Width != 188 {
		t.Fatal("selecting the same value as the draft must still save the other pending edits")
	}
	if err := app.setTheme(nil, "light"); err != nil || !light.IsChecked() || dark.IsChecked() {
		t.Fatalf("a theme change outside the menu must update the existing radio group: %v", err)
	}
}
