package extension

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testInstance 持有包目录句柄，记录加载器何时释放实例。
type testInstance struct {
	root   *os.Root
	closed bool
}

func (state *testInstance) Close() {
	state.root.Close()
	state.closed = true
}

// startEntry 模拟启动成功，取消时与入口失败一样释放目录。
func startEntry(ctx context.Context, root *os.Root, _ Manifest, _ registrations) (instance, error) {
	if err := ctx.Err(); err != nil {
		root.Close()
		return nil, err
	}
	return &testInstance{root: root}, nil
}

var errEntry = errors.New("entry failed")

// failEntry 在清单校验通过后模拟入口执行失败。
func failEntry(_ context.Context, root *os.Root, _ Manifest, _ registrations) (instance, error) {
	root.Close()
	return nil, errEntry
}

// extensionDir 创建实际的扩展目录。空版本号用于测试未发布的开发版。
func extensionDir(t *testing.T, id, version string) string {
	t.Helper()
	directory := t.TempDir()
	field := ""

	if version != "" {
		field = fmt.Sprintf(`,"version":%q`, version)
	}
	writeFile(t, directory, "package.json", fmt.Sprintf(`{"name":"textend-extension-%s","textend":{"id":%q,"name":%q},"exports":"./main.ts"%s}`, id, id, id, field))
	writeFile(t, directory, "main.ts", "export {}")
	return directory
}

// writeFile 模拟修改开发目录或更新正式版中的文件。
func writeFile(t *testing.T, directory, file, text string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(directory, file), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

// addSource 模拟宿主关联来源，首次安装后单独调用 Enable。
func addSource(t *testing.T, loader *Loader, directory string, source Source) string {
	t.Helper()
	installed := len(loader.entries)
	packageName, err := loader.Add(t.Context(), directory, source)

	if err != nil {
		t.Fatal(err)
	}
	if len(loader.entries) > installed {
		if err := loader.Enable(t.Context(), packageName); err != nil {
			t.Fatal(err)
		}
	}
	return packageName
}

// checkStatus 分别核对所选来源、启用状态、加载错误和实例是否运行。
func checkStatus(t *testing.T, loader *Loader, packageName string, source Source, isEnabled, hasLoadError bool) Status {
	t.Helper()
	status, ok := loader.Status(packageName)

	if !ok || status.Source != source || status.IsEnabled != isEnabled ||
		status.HasLoadError != hasLoadError || status.IsActive != (isEnabled && !hasLoadError) {
		t.Fatalf("Status(%q) = %+v, %v", packageName, status, ok)
	}
	return status
}

// TestStatuses 按包名返回独立的状态副本，切换来源不修改此前展示的快照。
func TestStatuses(t *testing.T) {
	loader := openTestLoader(t, t.TempDir())
	addSource(t, loader, extensionDir(t, "notes", ""), Development)
	packageName := addSource(t, loader, releaseDir(t, loader.directory, "git"), Release)
	development := extensionDir(t, "git", "")
	addSource(t, loader, development, Development)
	before := loader.Statuses()

	if len(before) != 2 || before[0].Selected().Directory != development || before[1].Selected().ID != "notes" {
		t.Fatalf("unexpected installed extensions: %+v", before)
	}
	if err := loader.Switch(t.Context(), packageName, Release); err != nil {
		t.Fatal(err)
	}
	after := loader.Statuses()

	if after[0] != checkStatus(t, loader, packageName, Release, true, false) || after[0].Selected() != before[0].Release ||
		before[0].Selected().Directory != development || after[1] != before[1] {
		t.Fatalf("switch changed an unrelated extension or an earlier snapshot: %+v → %+v", before, after)
	}
}

// TestEnableFailure 启用失败保持禁用，修复后必须重新启用。
func TestEnableFailure(t *testing.T) {
	extensions := t.TempDir()
	loader := openTestLoader(t, extensions)
	directory := releaseDir(t, extensions, "git")
	packageName, err := loader.Add(t.Context(), directory, Release)

	if err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, packageName, Release, false, false)
	loader.run = failEntry

	if err := loader.Enable(t.Context(), packageName); !errors.Is(err, errEntry) {
		t.Fatalf("Enable = %v", err)
	}
	checkStatus(t, loader, packageName, Release, false, true)
	loader.Close()

	loader = openTestLoader(t, extensions)
	checkStatus(t, loader, packageName, Release, false, false)

	if err := loader.Reload(t.Context(), packageName); err == nil {
		t.Fatal("Reload enabled a disabled extension")
	}
	checkStatus(t, loader, packageName, Release, false, false)

	if err := loader.Enable(t.Context(), packageName); err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, packageName, Release, true, false)
}

// TestReleaseReload 确认单独安装的正式版可以重载，失败后没有旧实例，不影响其他扩展。
func TestReleaseReload(t *testing.T) {
	loader := openTestLoader(t, t.TempDir())
	directory := releaseDir(t, loader.directory, "git")
	packageName := addSource(t, loader, directory, Release)
	other := addSource(t, loader, extensionDir(t, "other", ""), Development)
	previousState := loader.entries[packageName].state
	otherState := loader.entries[other].state
	loader.run = failEntry

	if err := loader.Reload(t.Context(), packageName); !errors.Is(err, errEntry) {
		t.Fatalf("Reload = %v", err)
	}
	checkStatus(t, loader, packageName, Release, true, true)

	if !previousState.(*testInstance).closed || loader.entries[other].state != otherState {
		t.Fatal("failed reload did not close exactly the outgoing instance")
	}
	loader.run = startEntry
	writeFile(t, directory, "package.json", `{"name":"textend-extension-git","textend":{"id":"git","name":"Git"},"exports":"./main.ts","version":"1.1.0"}`)

	if err := loader.Reload(t.Context(), packageName); err != nil {
		t.Fatal(err)
	}
	if status := checkStatus(t, loader, packageName, Release, true, false); status.Release.Version != "1.1.0" {
		t.Fatalf("stale release: %+v", status)
	}
	loader.Close()

	if _, ok := loader.Status(other); ok || !otherState.(*testInstance).closed {
		t.Fatal("Close retained an extension")
	}
}

// TestSwitchFailure 已选目标即使无法打开也不回退，修复后仍从同一来源重载。
func TestSwitchFailure(t *testing.T) {
	for _, testCase := range []struct {
		name             string
		missingDirectory bool
		manifest         string
		want             string
	}{
		{name: "missing directory", missingDirectory: true, want: "open extension"},
		{name: "invalid manifest", manifest: "{", want: "package.json"},
		{name: "changed name", manifest: `{"name":"textend-extension-other","textend":{"id":"other","name":"Other"},"exports":"./main.ts"}`, want: `expected name "textend-extension-git"`},
		{name: "failed entry", want: errEntry.Error()},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			loader := openTestLoader(t, t.TempDir())
			ctx := t.Context()
			release := releaseDir(t, loader.directory, "git")
			development := extensionDir(t, "git", "")
			packageName := addSource(t, loader, development, Development)
			addSource(t, loader, release, Release)
			checkStatus(t, loader, packageName, Development, true, false)

			if err := loader.Switch(ctx, packageName, Release); err != nil {
				t.Fatal(err)
			}
			previousState := loader.entries[packageName].state
			moved := filepath.Join(t.TempDir(), "moved")

			if testCase.missingDirectory {
				if err := os.Rename(development, moved); err != nil {
					t.Fatal(err)
				}
			} else if testCase.manifest != "" {
				writeFile(t, development, "package.json", testCase.manifest)
			}
			loader.run = failEntry

			if err := loader.Switch(ctx, packageName, Development); err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("Switch = %v, want %q", err, testCase.want)
			}
			status := checkStatus(t, loader, packageName, Development, true, true)

			if !previousState.(*testInstance).closed || status.Development.PackageName != packageName || status.Release.Version != "1.0.0" {
				t.Fatalf("wrong instance or metadata after failed switch: %+v", status)
			}
			if testCase.missingDirectory {
				if err := os.Rename(moved, development); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(t, development, "package.json", `{"name":"textend-extension-git","textend":{"id":"git","name":"Fixed"},"exports":"./main.ts"}`)
			loader.run = startEntry

			if err := loader.Reload(ctx, packageName); err != nil {
				t.Fatal(err)
			}
			if status := checkStatus(t, loader, packageName, Development, true, false); status.Development.Name != "Fixed" {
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
	packageName := addSource(t, loader, releaseDir(t, extensions, "git"), Release)
	development := extensionDir(t, "git", "")
	addSource(t, loader, development, Development)

	if err := os.Remove(filepath.Join(development, "main.ts")); err != nil {
		t.Fatal(err)
	}

	if err := loader.Reload(ctx, packageName); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Reload = %v", err)
	}
	checkStatus(t, loader, packageName, Development, true, true)
	loader.Close()

	loader = openPackages(t, extensions)
	loader.run = startEntry

	if err := loader.LoadEnabled(ctx); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("LoadEnabled = %v, want failed development load", err)
	}
	checkStatus(t, loader, packageName, Development, true, true)

	if err := loader.Switch(ctx, packageName, Release); err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, packageName, Release, true, false)

	if err := loader.Switch(ctx, packageName, Development); err == nil {
		t.Fatal("expected a failed switch")
	}
	if err := loader.Disable(packageName); err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, packageName, Development, false, false)
	writeFile(t, development, "main.ts", "export {}")

	if err := loader.Enable(ctx, packageName); err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, packageName, Development, true, false)
	loader.Close()
	checkStatus(t, openTestLoader(t, extensions), packageName, Development, true, false)
}

// TestDisabledSwitch 禁用时关联和切换都不执行入口，已关联的目录丢失也可以选中。
func TestDisabledSwitch(t *testing.T) {
	loader := openTestLoader(t, t.TempDir())
	ctx := t.Context()
	release := releaseDir(t, loader.directory, "git")
	packageName := addSource(t, loader, release, Release)

	if err := loader.Disable(packageName); err != nil {
		t.Fatal(err)
	}
	development := extensionDir(t, "git", "")
	loader.run = failEntry
	addSource(t, loader, development, Development)
	checkStatus(t, loader, packageName, Development, false, false)

	if err := loader.Enable(ctx, packageName); err == nil {
		t.Fatal("expected failed enable")
	}
	if err := os.Rename(release, filepath.Join(t.TempDir(), "moved")); err != nil {
		t.Fatal(err)
	}
	if err := loader.Switch(ctx, packageName, Release); err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, packageName, Release, false, false)

	if err := loader.Enable(ctx, packageName); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Enable = %v", err)
	}
	checkStatus(t, loader, packageName, Release, false, true)
}

// TestUnavailableSource 未关联的来源和重复操作不破坏已运行的实例。
func TestUnavailableSource(t *testing.T) {
	loader := openTestLoader(t, t.TempDir())
	ctx := t.Context()
	packageName := addSource(t, loader, releaseDir(t, loader.directory, "git"), Release)
	previousState := loader.entries[packageName].state

	if err := loader.Switch(ctx, packageName, Release); err != nil {
		t.Fatal(err)
	}
	status := checkStatus(t, loader, packageName, Release, true, false)

	for _, err := range []error{
		loader.Switch(ctx, packageName, Development), loader.Switch(ctx, packageName, "unknown"),
		loader.DisableAt(packageName, Development), loader.DisableAt(packageName, "unknown"),
		loader.Enable(ctx, packageName),
		loader.Enable(ctx, "other"), loader.Reload(ctx, "other"),
		loader.Disable("other"), loader.Switch(ctx, "other", Release),
		loader.Unlink(ctx, packageName), loader.Unlink(ctx, "other"), loader.Uninstall("other"),
	} {
		if err == nil {
			t.Fatal("invalid operation succeeded")
		}
	}
	if got := checkStatus(t, loader, packageName, Release, true, false); got != status || loader.entries[packageName].state != previousState {
		t.Fatal("unexpected change after invalid operation")
	}
}

// TestInvalidInstallation 清单无效或正式版不在受管目录中时不能占用包名。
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
		packageName := addSource(t, loader, testCase.directory, testCase.source)
		checkStatus(t, loader, packageName, testCase.source, true, false)
		previousState := loader.entries[packageName].state
		loader.run = failEntry

		if _, err := loader.Add(t.Context(), testCase.duplicate, testCase.source); err == nil || !strings.Contains(err.Error(), "already") {
			t.Fatalf("duplicate Add = %v", err)
		}
		if len(loader.entries) != 1 || loader.entries[packageName].state != previousState {
			t.Fatal("duplicate changed the running instance")
		}
		loader.run = startEntry
	}
}

// TestCancelEnable 关联开发目录不执行入口，取消启用后保留关联，重启也不会自动启用。
func TestCancelEnable(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	packageName, err := loader.Add(t.Context(), extensionDir(t, "git", ""), Development)

	if err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, packageName, Development, false, false)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := loader.Enable(ctx, packageName); !errors.Is(err, context.Canceled) {
		t.Fatalf("Enable = %v", err)
	}
	checkStatus(t, loader, packageName, Development, false, false)

	// 模拟入口已经创建实例，用户在启用选择写入索引前取消。
	retry, cancelRetry := context.WithCancel(t.Context())
	defer cancelRetry()
	var created *testInstance
	loader.run = func(_ context.Context, root *os.Root, _ Manifest, _ registrations) (instance, error) {
		created = &testInstance{root: root}
		cancelRetry()
		return created, nil
	}

	if err := loader.Enable(retry, packageName); !errors.Is(err, context.Canceled) || created == nil || !created.closed {
		t.Fatalf("Enable = %v, instance = %+v", err, created)
	}
	checkStatus(t, loader, packageName, Development, false, false)
	loader.Close()
	checkStatus(t, openTestLoader(t, directory), packageName, Development, false, false)
}

// TestCancelReload 中断重载时释放旧实例，保留启用选择，后续操作无需清除失败标志。
func TestCancelReload(t *testing.T) {
	loader := openTestLoader(t, t.TempDir())
	name := addSource(t, loader, extensionDir(t, "git", ""), Development)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := loader.Reload(ctx, name); !errors.Is(err, context.Canceled) {
		t.Fatalf("Reload = %v", err)
	}
	status, ok := loader.Status(name)

	if !ok || !status.IsEnabled || status.IsActive || status.HasLoadError {
		t.Fatalf("中断重载后的状态错误：%+v", status)
	}
}
