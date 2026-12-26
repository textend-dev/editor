package settings

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/textend-dev/editor/internal/fileio"
)

// newTestService 为每个测试设置独立的配置路径。
func newTestService(t *testing.T) *Service {
	t.Helper()
	service := New("light")
	service.Path = filepath.Join(t.TempDir(), "settings.json")
	return service
}

func TestLoadUsesNestedSettingsAndNotifiesOnce(t *testing.T) {
	service := newTestService(t)
	data := []byte(`{"tabs":{"width":125,"position":"up"},"tabs.width":320,"Tabs":{"width":480},"editor":{"noScrollPastEnd":true,"lineNumbers":false},"files":{"hotExit":"off"},"theme":"evening"}`)

	if err := os.WriteFile(service.Path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	initial := service.Current()
	expected := initial
	expected.Theme = "evening"
	expected.Tabs.Width = 125
	expected.Editor.NoScrollPastEnd = true
	expected.Files.HotExit = "off"
	changes := 0
	service.OnChange = func(previous, current Config) {
		changes++

		if previous != initial || current != expected {
			t.Errorf("change = (%+v, %+v), want (%+v, %+v)", previous, current, initial, expected)
		}
	}
	if err := service.Load(); err != nil {
		t.Fatal(err)
	}
	if actual := service.Current(); actual != expected || changes != 1 {
		t.Fatalf("config = %+v, changes = %d, want %+v with one change", actual, changes, expected)
	}
	if err := service.Load(); err != nil || changes != 1 {
		t.Fatalf("Load unchanged: err = %v, changes = %d", err, changes)
	}
	for _, invalid := range []string{`{"tabs":`, `[]`, `null`} {
		if err := os.WriteFile(service.Path, []byte(invalid), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := service.Load(); err == nil || service.Current() != expected || changes != 1 {
			t.Errorf("Load %q: err = %v, config = %+v, changes = %d", invalid, err, service.Current(), changes)
		}
	}
}

// TestLoadFieldConstraints 验证同一份固定选项和宽度下限用于读取设置。
func TestLoadFieldConstraints(t *testing.T) {
	service := newTestService(t)
	load := func(source string) Config {
		t.Helper()

		if err := os.WriteFile(service.Path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := service.Load(); err != nil {
			t.Fatal(err)
		}
		return service.Current()
	}
	defaults := service.Defaults()
	accepted := load(`{"editor":{"lineNumbers":"relative","fontFamily":"Menlo"},"tabs":{"position":"right","width":1},"files":{"hotExit":"onExitAndWindowClose"}}`)

	if accepted.Editor.LineNumbers != "relative" || accepted.Editor.FontFamily != "Menlo" ||
		accepted.Tabs.Position != "right" || accepted.Tabs.Width != MinTabWidth || accepted.Files.HotExit != "onExitAndWindowClose" {
		t.Fatalf("有效配置未生效：%+v", accepted)
	}
	rejected := load(`{"editor":{"lineNumbers":"Relative","fontFamily":123},"tabs":{"position":"Right","width":0},"files":{"hotExit":"unknown"}}`)

	if rejected != defaults || service.Defaults() != defaults {
		t.Fatalf("无效设置应沿用各自的默认值：%+v", rejected)
	}
}

func TestSettingsRejectNonRegularFile(t *testing.T) {
	service := newTestService(t)
	initial := service.Current()

	if err := os.Mkdir(service.Path, 0o700); err != nil {
		t.Fatal(err)
	}
	if service.CanRestoreDefaults() {
		t.Fatal("a directory must not be eligible for restore")
	}
	for name, operation := range map[string]func() error{
		"Load":            service.Load,
		"EnsureFile":      service.EnsureFile,
		"Set":             func() error { return service.Set([]Change{{Path: []string{"theme"}, Value: "dark"}}) },
		"RestoreDefaults": service.RestoreDefaults,
	} {
		if err := operation(); !errors.Is(err, fileio.ErrNotRegularFile) {
			t.Errorf("%s: expected a non-regular-file error, got %v", name, err)
		}
	}
	if current := service.Current(); current != initial {
		t.Fatalf("settings changed after a failed read: %+v", current)
	}
}

// TestThemeEditBlankFile 验证空白文件保留 BOM 并一次写入当前设置和所选主题。
func TestThemeEditBlankFile(t *testing.T) {
	service := newTestService(t)
	const text = "\ufeff \r\n"
	edit, err := service.Edit(text, []Change{{Path: []string{"theme"}, Value: "dark"}})

	if err != nil {
		t.Fatal(err)
	}
	config := service.Current()
	config.Theme = "dark"
	want, err := canonical(config)

	if err != nil {
		t.Fatal(err)
	}
	if got := edit.apply(text); got != jsonUTF8BOM+string(want) {
		t.Errorf("unexpected settings after theme edit: %q", got)
	}
}

// TestSetThemePreservesDiskAndBufferBytes 验证更新主题时保留其他字段的原始字节。
func TestSetThemePreservesDiskAndBufferBytes(t *testing.T) {
	service := newTestService(t)
	disk := "\ufeff{\r\n\t\"unknown\":[1,{\"a\":\"x,y\"}],\r\n\t\"theme\" : \"light\"\r\n}\r\n"

	if err := os.WriteFile(service.Path, []byte(disk), 0o644); err != nil {
		t.Fatal(err)
	}
	var themes []string
	service.OnChange = func(_, current Config) { themes = append(themes, current.Theme) }
	expectedDisk := "\ufeff{\r\n\t\"unknown\":[1,{\"a\":\"x,y\"}],\r\n\t\"theme\" : \"dark\"\r\n}\r\n"

	if err := service.Set([]Change{{Path: []string{"theme"}, Value: "dark"}}); err != nil {
		t.Fatal(err)
	}
	modified := time.Unix(946684800, 0)

	if err := os.Chtimes(service.Path, modified, modified); err != nil {
		t.Fatal(err)
	}
	if err := service.Set([]Change{{Path: []string{"theme"}, Value: "dark"}}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(service.Path); err != nil || !info.ModTime().Equal(modified) {
		t.Errorf("settings file rewritten when theme was already selected: stat = (%v, %v)", info, err)
	}
	buffer := `{"theme":"dark","custom":true}`
	edit, err := service.Edit(buffer, []Change{{Path: []string{"theme"}, Value: "evening"}})

	if err != nil {
		t.Fatal(err)
	}
	buffer = edit.apply(buffer)

	if buffer != `{"theme":"evening","custom":true}` || service.Current().Theme != "dark" {
		t.Fatalf("editing the text should change only the theme key without applying the setting, got %q", buffer)
	}
	edit, err = service.Edit(buffer, []Change{{Path: []string{"theme"}, Value: "evening"}})

	if err != nil || edit.Changes(buffer) {
		t.Fatalf("setting the same theme again should not edit the buffer: %v", err)
	}
	if service.Current().Theme != "dark" || len(themes) != 1 || themes[0] != "dark" {
		t.Fatalf("theme = %q, events = %v", service.Current().Theme, themes)
	}
	actualDisk, err := os.ReadFile(service.Path)

	if err != nil || string(actualDisk) != expectedDisk {
		t.Fatalf("settings after editing buffer = (%q, %v), want %q", actualDisk, err, expectedDisk)
	}
}

func TestSettingsWritesPreserveDanglingSymlink(t *testing.T) {
	for _, operation := range []struct {
		name  string
		write func(*Service) error
	}{
		{name: "initialize", write: (*Service).EnsureFile},
		{name: "change theme", write: func(service *Service) error { return service.Set([]Change{{Path: []string{"theme"}, Value: "dark"}}) }},
		{name: "restore defaults", write: (*Service).RestoreDefaults},
	} {
		t.Run(operation.name, func(t *testing.T) {
			service := newTestService(t)
			link := service.Path
			target := filepath.Join(filepath.Dir(link), "missing.json")

			if err := os.Symlink(target, link); err != nil {
				if runtime.GOOS == "windows" {
					t.Skipf("cannot create a file symlink: %v", err)
				}
				t.Fatal(err)
			}
			if err := operation.write(service); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("writing settings through a dangling link = %v, want missing target error", err)
			}
			if actual, err := os.Readlink(link); err != nil || actual != target {
				t.Errorf("settings symlink = (%q, %v), want (%q, nil)", actual, err, target)
			}
			if service.Current().Theme != "light" {
				t.Error("a failed write must preserve the active theme")
			}
		})
	}
}

func TestThemeEditKeepsOriginalJSON(t *testing.T) {
	for _, testCase := range []struct{ name, input, expected string }{
		{"compact insertion", `{"list":[1,{"a":"x,y"}]}`, `{"list":[1,{"a":"x,y"}],"theme":"dark"}`},
		{"duplicate key", `{"theme":"light","th\u0065me": "evening"}`, `{"theme":"light","th\u0065me": "dark"}`},
		{"multiline insertion", "{\r\n\t\"tabs\":{\"width\":180}\r\n}\r\n", "{\r\n\t\"tabs\":{\"width\":180},\r\n\t\"theme\": \"dark\"\r\n}\r\n"},
		{"mixed insertion", "{\r\n\t\"tabs\":{\"width\":180}\n}\r\n", "{\r\n\t\"tabs\":{\"width\":180},\n\t\"theme\": \"dark\"\n}\r\n"},
		{"empty multiline", "{\r\n\t}\r\n", "{\r\n\t  \"theme\": \"dark\"\r\n\t}\r\n"},
		{"compact empty spaces", "{ }", "{\"theme\":\"dark\" }"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			edit, err := Edit(testCase.input, []Change{{Path: []string{"theme"}, Value: "dark"}})

			if err != nil {
				t.Fatal(err)
			}
			if actual := testCase.input[:edit.Start] + edit.Text + testCase.input[edit.End:]; actual != testCase.expected {
				t.Errorf("patched = %q, want %q", actual, testCase.expected)
			}
		})
	}
}

// TestSetGroup 验证未打开配置时只提交用户选择的修改，一次通知，不启用磁盘上其他未确认的值。
func TestSetGroup(t *testing.T) {
	service := newTestService(t)
	const source = `{"tabs":{"width":300},"theme":"pending","custom":1}`

	if err := os.WriteFile(service.Path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	want := service.Current()
	want.Tabs = TabConfig{Width: 180, Position: "right"}
	notified := 0
	service.OnChange = func(previous, current Config) {
		notified++

		if current != want || previous != service.Defaults() {
			t.Fatalf("本次修改应同时应用两个设置：%+v → %+v", previous, current)
		}
	}
	changes := []Change{
		{Path: []string{"tabs", "position"}, Value: "right"},
		{Path: []string{"tabs", "width"}, Value: 180},
	}

	if err := service.Set(changes); err != nil {
		t.Fatal(err)
	}
	if notified != 1 {
		t.Fatalf("整组修改应通知一次，实际为 %d 次", notified)
	}
	data, err := os.ReadFile(service.Path)

	if err != nil || string(data) != `{"tabs":{"width":180,"position":"right"},"theme":"pending","custom":1}` {
		t.Fatalf("无关的磁盘内容被修改：%q，%v", data, err)
	}
}
