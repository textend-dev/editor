package extension

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MoeForge/moejs"
)

// extensionDir 创建实际的扩展目录。空版本号用于测试未发布的开发版。
func extensionDir(t *testing.T, id, version string) string {
	t.Helper()
	directory := t.TempDir()
	field := ""

	if version != "" {
		field = fmt.Sprintf(`,"version":%q`, version)
	}
	writeFile(t, directory, "package.json", fmt.Sprintf(`{"name":"textend-extension-%s","textend":{"id":%q,"name":%q},"exports":"./main.ts"%s}`, id, id, id, field))
	writeFile(t, directory, "main.ts", `export {}`)
	return directory
}

// writeFile 模拟修改开发目录或更新正式版中的文件。
func writeFile(t *testing.T, directory, file, text string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(directory, file), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

// addSource 关联扩展并确认入口执行成功。
func addSource(t *testing.T, loader *Loader, directory string, source Source) string {
	t.Helper()
	id, err := loader.Add(t.Context(), directory, source)

	if err != nil {

		t.Fatal(err)
	}
	return id
}

// checkStatus 同时核对来源、启用意愿、失败标记和实际运行状态。
func checkStatus(t *testing.T, loader *Loader, id string, source Source, isEnabled, hasLoadError bool) Status {
	t.Helper()
	status, ok := loader.Status(id)

	if !ok || status.Source != source || status.IsEnabled != isEnabled ||
		status.HasLoadError != hasLoadError || status.IsActive != (isEnabled && !hasLoadError) {
		t.Fatalf("Status(%q) = %+v, %v", id, status, ok)
	}
	return status
}

// TestStatuses 按扩展 ID 返回独立的状态副本，切换来源不修改此前展示的快照。
func TestStatuses(t *testing.T) {
	loader := openTestLoader(t, t.TempDir())
	addSource(t, loader, extensionDir(t, "notes", ""), Development)
	id := addSource(t, loader, releaseDir(t, loader.directory, "git"), Release)
	development := extensionDir(t, id, "")
	addSource(t, loader, development, Development)
	before := loader.Statuses()

	if len(before) != 2 || before[0].Selected().Directory != development || before[1].Selected().ID != "notes" {
		t.Fatalf("unexpected installed extensions: %+v", before)
	}
	if err := loader.Switch(t.Context(), id, Release); err != nil {
		t.Fatal(err)
	}
	after := loader.Statuses()

	if after[0] != checkStatus(t, loader, id, Release, true, false) || after[0].Selected() != before[0].Release ||
		before[0].Selected().Directory != development || after[1] != before[1] {
		t.Fatalf("switch changed an unrelated extension or an earlier snapshot: %+v → %+v", before, after)
	}
}

// TestEnableFailure 启用失败保持禁用，修复后必须重新启用。
func TestEnableFailure(t *testing.T) {
	extensions := t.TempDir()
	loader := openTestLoader(t, extensions)
	directory := releaseDir(t, extensions, "git")
	id := addSource(t, loader, directory, Release)

	if err := loader.Disable(id); err != nil {
		t.Fatal(err)
	}
	writeFile(t, directory, "main.ts", `throw new Error("enable failed")`)

	if err := loader.Enable(t.Context(), id); err == nil || !strings.Contains(err.Error(), "enable failed") {
		t.Fatalf("Enable = %v", err)
	}
	checkStatus(t, loader, id, Release, false, true)
	loader.Close()

	loader = openTestLoader(t, extensions)
	checkStatus(t, loader, id, Release, false, false)
	writeFile(t, directory, "main.ts", "export {}")

	if err := loader.Reload(t.Context(), id); err == nil {
		t.Fatal("Reload enabled a disabled extension")
	}
	checkStatus(t, loader, id, Release, false, false)

	if err := loader.Enable(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, id, Release, true, false)
}

// TestReleaseReload 确认单独安装的正式版可以重载，失败后没有旧实例，不影响其他扩展。
func TestReleaseReload(t *testing.T) {
	loader := openTestLoader(t, t.TempDir())
	directory := releaseDir(t, loader.directory, "git")
	id := addSource(t, loader, directory, Release)
	other := addSource(t, loader, extensionDir(t, "other", ""), Development)
	previousState := loader.entries[id].state
	otherState := loader.entries[other].state
	writeFile(t, directory, "main.ts", "const =")

	if err := loader.Reload(t.Context(), id); err == nil || !strings.Contains(err.Error(), "main.ts") {
		t.Fatalf("Reload = %v", err)
	}
	checkStatus(t, loader, id, Release, true, true)

	if previousState.(*background).loop.RunOnLoop(func(*moejs.Runtime) {}) || loader.entries[other].state != otherState {
		t.Fatal("failed reload did not close exactly the outgoing instance")
	}
	writeFile(t, directory, "main.ts", "export {}")
	writeFile(t, directory, "package.json", `{"name":"textend-extension-git","textend":{"id":"git","name":"Git"},"exports":"./main.ts","version":"1.1.0"}`)

	if err := loader.Reload(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if status := checkStatus(t, loader, id, Release, true, false); status.Release.Version != "1.1.0" {
		t.Fatalf("stale release: %+v", status)
	}
	loader.Close()

	if _, ok := loader.Status(other); ok || otherState.(*background).loop.RunOnLoop(func(*moejs.Runtime) {}) {
		t.Fatal("Close retained an extension")
	}
}

// TestSwitchFailure 已选目标即使无法打开也不回退，修复后仍从同一来源重载。
func TestSwitchFailure(t *testing.T) {
	for _, testCase := range []struct{ name, file, text, want string }{
		{"missing directory", "", "", "open extension"},
		{"invalid manifest", "package.json", "{", "package.json"},
		{"changed id", "package.json", `{"name":"textend-extension-other","textend":{"id":"other","name":"Other"},"exports":"./main.ts"}`, `expected id "git"`},
		{"failed entry", "main.ts", `throw new Error("switch failed")`, "switch failed"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			loader := openTestLoader(t, t.TempDir())
			ctx := t.Context()
			release := releaseDir(t, loader.directory, "git")
			development := extensionDir(t, "git", "")
			id := addSource(t, loader, development, Development)
			addSource(t, loader, release, Release)
			checkStatus(t, loader, id, Development, true, false)

			if err := loader.Switch(ctx, id, Release); err != nil {
				t.Fatal(err)
			}
			previousState := loader.entries[id].state
			moved := filepath.Join(t.TempDir(), "moved")

			if testCase.file == "" {
				if err := os.Rename(development, moved); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFile(t, development, "main.ts", `throw new Error("unexpected execution")`)
				writeFile(t, development, testCase.file, testCase.text)
			}
			if err := loader.Switch(ctx, id, Development); err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("Switch = %v, want %q", err, testCase.want)
			}
			status := checkStatus(t, loader, id, Development, true, true)

			if previousState.(*background).loop.RunOnLoop(func(*moejs.Runtime) {}) || status.Development.ID != id || status.Release.Version != "1.0.0" {
				t.Fatalf("wrong instance or metadata after failed switch: %+v", status)
			}
			if testCase.file == "" {
				if err := os.Rename(moved, development); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(t, development, "package.json", `{"name":"textend-extension-git","textend":{"id":"git","name":"Fixed"},"exports":"./main.ts"}`)
			writeFile(t, development, "main.ts", "export {}")

			if err := loader.Reload(ctx, id); err != nil {
				t.Fatal(err)
			}
			if status := checkStatus(t, loader, id, Development, true, false); status.Development.Name != "Fixed" {
				t.Fatalf("stale development metadata: %+v", status)
			}
		})
	}
}

// TestRestoreAfterFailure 重载失败后从索引恢复所选来源，用户可以切回或禁用。
func TestRestoreAfterFailure(t *testing.T) {
	ctx := t.Context()
	extensions := t.TempDir()
	loader := openTestLoader(t, extensions)
	id := addSource(t, loader, releaseDir(t, extensions, "git"), Release)
	development := extensionDir(t, "git", "")
	addSource(t, loader, development, Development)
	writeFile(t, development, "main.ts", `throw new Error("broken")`)

	if err := loader.Reload(ctx, id); err == nil {
		t.Fatal("expected a failed reload")
	}
	checkStatus(t, loader, id, Development, true, true)
	loader.Close()

	loader, err := Open(extensions)

	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(loader.Close)

	if err := loader.LoadEnabled(ctx); err == nil || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("LoadEnabled = %v, want failed development load", err)
	}
	checkStatus(t, loader, id, Development, true, true)

	if err := loader.Switch(ctx, id, Release); err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, id, Release, true, false)

	if err := loader.Switch(ctx, id, Development); err == nil {
		t.Fatal("expected a failed switch")
	}
	if err := loader.Disable(id); err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, id, Development, false, false)
	writeFile(t, development, "main.ts", "export {}")

	if err := loader.Enable(ctx, id); err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, id, Development, true, false)
	loader.Close()
	checkStatus(t, openTestLoader(t, extensions), id, Development, true, false)
}

// TestDisabledSwitch 禁用时关联和切换都不执行入口，已关联的目录丢失也可以选中。
func TestDisabledSwitch(t *testing.T) {
	loader := openTestLoader(t, t.TempDir())
	ctx := t.Context()
	release := releaseDir(t, loader.directory, "git")
	id := addSource(t, loader, release, Release)

	if err := loader.Disable(id); err != nil {
		t.Fatal(err)
	}
	development := extensionDir(t, "git", "")
	writeFile(t, development, "main.ts", `throw new Error("not ready")`)
	addSource(t, loader, development, Development)
	checkStatus(t, loader, id, Development, false, false)

	if err := loader.Enable(ctx, id); err == nil {
		t.Fatal("expected failed enable")
	}
	if err := os.Rename(release, filepath.Join(t.TempDir(), "moved")); err != nil {
		t.Fatal(err)
	}
	if err := loader.Switch(ctx, id, Release); err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, id, Release, false, false)

	if err := loader.Enable(ctx, id); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Enable = %v", err)
	}
	checkStatus(t, loader, id, Release, false, true)
}

// TestUnavailableSource 未关联的来源和重复操作不破坏已运行的实例。
func TestUnavailableSource(t *testing.T) {
	loader := openTestLoader(t, t.TempDir())
	ctx := t.Context()
	id := addSource(t, loader, releaseDir(t, loader.directory, "git"), Release)
	previousState := loader.entries[id].state

	if err := loader.Switch(ctx, id, Release); err != nil {
		t.Fatal(err)
	}
	status := checkStatus(t, loader, id, Release, true, false)

	for _, err := range []error{
		loader.Switch(ctx, id, Development), loader.Switch(ctx, id, "unknown"),
		loader.Enable(ctx, id),
		loader.Enable(ctx, "other"), loader.Reload(ctx, "other"),
		loader.Disable("other"), loader.Switch(ctx, "other", Release),
		loader.Unlink(ctx, id), loader.Unlink(ctx, "other"), loader.Uninstall("other"),
	} {
		if err == nil {
			t.Fatal("invalid operation succeeded")
		}
	}
	if got := checkStatus(t, loader, id, Release, true, false); got != status || loader.entries[id].state != previousState {
		t.Fatal("unexpected change after invalid operation")
	}
}

// TestInvalidInstallation 清单无效或正式版不在受管目录中时不能占用 ID。
func TestInvalidInstallation(t *testing.T) {
	loader := openTestLoader(t, t.TempDir())
	release := releaseDir(t, loader.directory, "git")
	writeFile(t, release, "package.json", `{"name":"textend-extension-git","textend":{"id":"git","name":"git"},"exports":"./main.ts"}`)

	for _, directory := range []string{release, extensionDir(t, "git", "1.0.0")} {
		if _, err := loader.Add(t.Context(), directory, Release); err == nil || len(loader.entries) != 0 {
			t.Fatalf("Add(%q) = %v, entries = %v", directory, err, loader.entries)
		}
	}
}

// TestDuplicateSource 重复安装不会执行新入口，也不会替换正在运行的实例。
func TestDuplicateSource(t *testing.T) {
	loader := openTestLoader(t, t.TempDir())
	release := releaseDir(t, loader.directory, "git")

	for _, testCase := range []struct {
		source               Source
		directory, duplicate string
	}{
		{Release, release, release},
		{Development, extensionDir(t, "git", ""), extensionDir(t, "git", "")},
	} {
		id := addSource(t, loader, testCase.directory, testCase.source)
		checkStatus(t, loader, id, testCase.source, true, false)
		previousState := loader.entries[id].state
		writeFile(t, testCase.duplicate, "main.ts", `throw new Error("unexpected execution")`)

		if _, err := loader.Add(t.Context(), testCase.duplicate, testCase.source); err == nil || !strings.Contains(err.Error(), "already") {
			t.Fatalf("duplicate Add = %v", err)
		}
		if len(loader.entries) != 1 || loader.entries[id].state != previousState {
			t.Fatal("duplicate changed the running instance")
		}
	}
}

// TestCancelledLoad 已取消的加载不留下实例，错误仍可由调用者识别。
func TestCancelledLoad(t *testing.T) {
	loader := openTestLoader(t, t.TempDir())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	id, err := loader.Add(ctx, extensionDir(t, "git", ""), Development)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Add = %v", err)
	}
	checkStatus(t, loader, id, Development, false, true)
}
