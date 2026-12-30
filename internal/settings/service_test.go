package settings

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	if err := service.Load(); err == nil || !strings.Contains(err.Error(), "tabs.position") || !strings.Contains(err.Error(), "editor.lineNumbers") {
		t.Fatalf("expected both invalid fields, got %v", err)
	}
	if service.Current() != initial || changes != 0 || service.HasLastValid() {
		t.Fatal("无效配置不应生效或成为回退原文")
	}
	valid := strings.NewReplacer(`"up"`, `"left"`, `false`, `"on"`).Replace(string(data))

	if err := os.WriteFile(service.Path, []byte(valid), 0o644); err != nil {
		t.Fatal(err)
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

func TestLoadFieldConstraints(t *testing.T) {
	service := newTestService(t)
	load := func(source string, invalid ...string) Config {
		t.Helper()

		if err := os.WriteFile(service.Path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		err := service.Load()

		if len(invalid) == 0 {
			if err != nil {
				t.Fatal(err)
			}
		} else if problems, ok := errors.AsType[ValidationError](err); !ok || len(problems) != len(invalid) {
			t.Fatalf("expected errors for %v, got %v", invalid, err)
		}
		for _, key := range invalid {
			if !strings.Contains(err.Error(), key) {
				t.Fatalf("missing error for %q in %v", key, err)
			}
		}
		return service.Current()
	}
	const source = `{"theme":"evening","editor":{"lineNumbers":"relative","fontFamily":"Menlo","noScrollPastEnd":true},"tabs":{"position":"right","width":1},"files":{"hotExit":"off"}}`
	accepted := load(source)

	if accepted.Editor != (EditorConfig{"Menlo", "relative", true}) || accepted.Tabs != (TabConfig{"right", MinTabWidth}) ||
		accepted.Files.HotExit != "off" || accepted.Theme != "evening" {
		t.Fatalf("valid settings not applied: %+v", accepted)
	}
	rejected := load(`{"theme":"  ","editor":{"lineNumbers":"Relative","fontFamily":123,"noScrollPastEnd":null},"tabs":{"position":"Right","width":0},"files":{"hotExit":"Off"}}`,
		"theme", "editor.lineNumbers", "editor.fontFamily", "editor.noScrollPastEnd", "tabs.position", "tabs.width", "files.hotExit")

	if rejected != accepted {
		t.Fatalf("invalid values changed active settings: %+v", rejected)
	}
	if got := load(`{"theme":null,"tabs":[],"editor":false,"files":null}`, "theme", "tabs", "editor", "files"); got != accepted {
		t.Fatalf("invalid sections reset settings: %+v", got)
	}
	if got := load(`{"tabs":{"width":240},"files":{"hotExit":"Off"},"custom":true}`, "files.hotExit"); got != accepted {
		t.Fatalf("错误字段应阻止本次全部修改：%+v", got)
	}
	if got := load(`{}`); got != service.Defaults() {
		t.Fatalf("missing settings should reset to defaults: %+v", got)
	}
}

// TestRevertLatestSource 验证仅调整排版时也更新原文，回退时保留 BOM 和未知字段。
func TestRevertLatestSource(t *testing.T) {
	service := newTestService(t)
	const original = `{"files":{"hotExit":"off"},"custom":1}`
	const formatted = jsonUTF8BOM + "{\r\n\t\"files\":{\"hotExit\":\"off\"},\r\n\t\"custom\":1\r\n}\r\n"
	changes := 0
	service.OnChange = func(_, _ Config) { changes++ }

	for _, source := range []string{original, formatted} {
		if err := os.WriteFile(service.Path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := service.Load(); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(service.Path); err != nil {
		t.Fatal(err)
	}
	if err := service.Load(); err != nil || !service.HasLastValid() || service.Current().Files.HotExit != "off" {
		t.Fatalf("暂时缺失文件不应重置配置：%v", err)
	}
	if err := os.WriteFile(service.Path, []byte(`{"files":{"hotExit":"Off"},"tabs":{"width":300}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := service.Load(); err == nil || !service.HasLastValid() {
		t.Fatalf("应拒绝本次修改并保留原文：%v", err)
	}
	if err := service.Revert(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(service.Path); err != nil || string(data) != formatted {
		t.Fatalf("未恢复上一次有效原文：%q，%v", data, err)
	}
	if changes != 1 || service.Current().Files.HotExit != "off" || service.Current().Tabs != service.Defaults().Tabs {
		t.Fatalf("回退不应改变设置或重复通知：%+v，%d", service.Current(), changes)
	}
}

// TestRevertOnStartup 验证首次启动没有有效原文时，回退需用户确认且不能覆盖确认期间的修改。
func TestRevertOnStartup(t *testing.T) {
	service := newTestService(t)

	if err := os.WriteFile(service.Path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := service.Load(); err == nil || service.HasLastValid() {
		t.Fatalf("空文件应校验失败：%v", err)
	}
	const updated = `{"tabs":`

	if err := os.WriteFile(service.Path, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := service.Revert(); !errors.Is(err, fileio.ErrTargetChanged) {
		t.Fatalf("未识别磁盘版本变化：%v", err)
	}
	if data, err := os.ReadFile(service.Path); err != nil || string(data) != updated {
		t.Fatalf("覆盖了外部修改：%q，%v", data, err)
	}
	if err := service.Load(); err == nil {
		t.Fatal("未完成的 JSON 应校验失败")
	}
	if err := service.Revert(); err != nil {
		t.Fatal(err)
	}
	want, err := canonical(service.Defaults())

	if err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(service.Path); err != nil || string(data) != string(want) || !service.HasLastValid() {
		t.Fatalf("未恢复并记录默认配置：%q，%v", data, err)
	}
}

// TestSetRejectsInvalidDisk 验证设置页提交前已被外部改坏的文件仍按整份配置处理。
func TestSetRejectsInvalidDisk(t *testing.T) {
	service := newTestService(t)

	if err := service.EnsureFile(); err != nil || !service.HasLastValid() {
		t.Fatalf("未记录新建文件：%v", err)
	}
	if err := service.Set([]Change{{Path: []string{"theme"}, Value: "dark"}}); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(service.Path)

	if err != nil {
		t.Fatal(err)
	}
	const broken = `{"files":{"hotExit":"Off"}}`

	if err := os.WriteFile(service.Path, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	err = service.Set([]Change{{Path: []string{"tabs", "width"}, Value: 300}})

	if _, ok := errors.AsType[ValidationError](err); !ok || service.Current().Tabs != service.Defaults().Tabs {
		t.Fatalf("未拒绝本次修改：%+v，%v", service.Current(), err)
	}
	if data, err := os.ReadFile(service.Path); err != nil || string(data) != broken {
		t.Fatalf("未确认就修改了文件：%q，%v", data, err)
	}
	if err := service.Revert(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(service.Path); err != nil || string(data) != string(want) {
		t.Fatalf("未恢复上次写入的设置：%q，%v", data, err)
	}
}

func TestSettingsRejectNonRegularFile(t *testing.T) {
	service := newTestService(t)
	initial := service.Current()

	if err := os.Mkdir(service.Path, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, operation := range map[string]func() error{
		"Load":       service.Load,
		"EnsureFile": service.EnsureFile,
		"Set":        func() error { return service.Set([]Change{{Path: []string{"theme"}, Value: "dark"}}) },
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

// TestSetGroup 验证未打开配置时也整份应用文件，只通知一次。
func TestSetGroup(t *testing.T) {
	service := newTestService(t)
	const source = `{"tabs":{"width":300},"theme":"pending","custom":1}`

	if err := os.WriteFile(service.Path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	want := service.Current()
	want.Tabs = TabConfig{Width: 180, Position: "right"}
	want.Theme = "pending"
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
