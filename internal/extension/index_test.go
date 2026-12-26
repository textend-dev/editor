package extension

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// openTestLoader 每次都从磁盘恢复，避免复用上一次加载器的内存记录。
func openTestLoader(t *testing.T, directory string) *Loader {
	t.Helper()
	loader, err := Open(directory)

	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(loader.Close)

	if err := loader.LoadEnabled(t.Context()); err != nil {
		t.Fatal(err)
	}
	return loader
}

// releaseDir 将测试用正式版放入安装目录下以 ID 命名的子目录。
func releaseDir(t *testing.T, directory, id string) string {
	t.Helper()
	path := filepath.Join(directory, id)

	if err := os.Rename(extensionDir(t, id, "1.0.0"), path); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestMissingDirectory 缺少安装或源码目录时，不得隐式使用当前工作目录。
func TestMissingDirectory(t *testing.T) {
	source := extensionDir(t, "git", "")
	t.Chdir(source)

	if _, err := Open(""); err == nil {
		t.Fatal("Open accepted an empty installation directory")
	}
	var unopened Loader

	if id, err := unopened.Add(t.Context(), source, Development); id != "" || err == nil {
		t.Fatalf("Add on unopened loader = %q, %v", id, err)
	}
	loader := openTestLoader(t, t.TempDir())

	if id, err := loader.Add(t.Context(), "", Development); id != "" || err == nil {
		t.Fatalf("Add with empty source directory = %q, %v", id, err)
	}
}

// TestMissingIndex 空用户不产生扩展文件，单独放入的正式版也不会自动执行。
func TestMissingIndex(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "extensions")
	openTestLoader(t, directory).Close()

	if _, err := os.Stat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty startup created the extensions directory: %v", err)
	}
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	release := releaseDir(t, directory, "git")
	writeFile(t, release, "main.ts", `throw new Error("unexpected execution")`)

	if err := os.Mkdir(filepath.Join(directory, "tmp"), 0700); err != nil {
		t.Fatal(err)
	}
	wrong := releaseDir(t, directory, "wrong")
	writeFile(t, wrong, "package.json", `{"name":"textend-extension-other","textend":{"id":"other","name":"Other"},"exports":"./main.ts","version":"1.0.0"}`)
	loader := openTestLoader(t, directory)

	if status := checkStatus(t, loader, "git", Release, false, false); status.Release.Version != "1.0.0" || len(loader.entries) != 1 {
		t.Fatalf("discovered %d entries, git = %+v", len(loader.entries), status)
	}
	loader.Close()

	if _, err := os.Stat(filepath.Join(directory, "index.gob")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("discovery created an index: %v", err)
	}
}

// TestCanceledStartup 取消启动不执行尚未加载的入口，保留可供调用方清理的安装记录。
func TestCanceledStartup(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	id := addSource(t, loader, extensionDir(t, "git", ""), Development)
	loader.Close()
	loader, err := Open(directory)

	if err != nil {
		t.Fatal(err)
	}
	defer loader.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := loader.LoadEnabled(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("LoadEnabled = %v", err)
	}
	if status, ok := loader.Status(id); !ok || !status.IsEnabled || status.IsActive || status.HasLoadError {
		t.Fatalf("canceled startup = %+v, %v", status, ok)
	}
}

// TestCorruptIndex 索引损坏时不以空记录继续启动或覆盖原文件。
func TestCorruptIndex(t *testing.T) {
	directory := t.TempDir()
	writeFile(t, directory, "index.gob", "broken")

	if loader, err := Open(directory); err == nil || loader != nil {
		t.Fatalf("Open = %v, %v", loader, err)
	}
	data, err := os.ReadFile(filepath.Join(directory, "index.gob"))

	if err != nil || string(data) != "broken" {
		t.Fatalf("index after failed startup = %q, %v", data, err)
	}
}

// TestDisabledSwitchRestart 禁用时切换仍需记住所选来源，启用失败标记只在当前会话保留。
func TestDisabledSwitchRestart(t *testing.T) {
	ctx := t.Context()
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	release := releaseDir(t, directory, "git")
	development := extensionDir(t, "git", "")
	id := addSource(t, loader, release, Release)

	if err := loader.Disable(id); err != nil {
		t.Fatal(err)
	}
	addSource(t, loader, development, Development)

	if err := loader.Switch(ctx, id, Release); err != nil {
		t.Fatal(err)
	}
	writeFile(t, release, "main.ts", `throw new Error("disabled")`)

	if err := loader.Enable(ctx, id); err == nil {
		t.Fatal("expected a failed enable")
	}
	checkStatus(t, loader, id, Release, false, true)
	loader.Close()

	writeFile(t, release, "package.json", `{"name":"textend-extension-git","textend":{"id":"git","name":"Git"},"exports":"./main.ts","version":"1.2.0"}`)
	writeFile(t, development, "package.json", `{"name":"textend-extension-git","textend":{"id":"git","name":"Local"},"exports":"./main.ts"}`)
	status := checkStatus(t, openTestLoader(t, directory), id, Release, false, false)

	if status.Release.Version != "1.2.0" || status.Development.Name != "Local" || status.Development.Directory != development {
		t.Fatalf("restored sources = %+v", status.Installation)
	}
}

// TestEnableRestart 成功启用时立即保存选择，重载、退出和启动不会再改写索引。
func TestEnableRestart(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	release := releaseDir(t, directory, "git")
	id := addSource(t, loader, release, Release)

	if err := loader.Disable(id); err != nil {
		t.Fatal(err)
	}
	if err := loader.Enable(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "index.gob")
	before, err := os.Stat(path)

	if err != nil {
		t.Fatal(err)
	}
	if err := loader.Reload(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	loader.Close()
	checkStatus(t, openTestLoader(t, directory), id, Release, true, false)
	after, err := os.Stat(path)

	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("index replaced during reload or restart: %v", err)
	}
}

// TestFailedSwitchRestart 切换失败后重启仍加载目标来源，其他扩展独立恢复。
func TestFailedSwitchRestart(t *testing.T) {
	ctx := t.Context()
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	development := extensionDir(t, "git", "")
	id := addSource(t, loader, development, Development)
	addSource(t, loader, releaseDir(t, directory, id), Release)
	other := addSource(t, loader, extensionDir(t, "other", ""), Development)

	if err := loader.Switch(ctx, id, Release); err != nil {
		t.Fatal(err)
	}
	writeFile(t, development, "main.ts", `throw new Error("broken development")`)

	if err := loader.Switch(ctx, id, Development); err == nil {
		t.Fatal("expected a failed switch")
	}
	loader.Close()

	restored, err := Open(directory)

	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()

	if err := restored.LoadEnabled(ctx); err == nil || !strings.Contains(err.Error(), "broken development") {
		t.Fatalf("LoadEnabled = %v", err)
	}
	status := checkStatus(t, restored, id, Development, true, true)

	if status.Release.Version != "1.0.0" {
		t.Fatalf("missing release after failed switch: %+v", status)
	}
	if status := checkStatus(t, restored, other, Development, true, false); status.Release.Directory != "" {
		t.Fatalf("unexpected release: %+v", status.Release)
	}
}

// TestInvalidIndex 拒绝不能还原的记录，避免执行错误目录的入口或覆盖原索引。
func TestInvalidIndex(t *testing.T) {
	for _, testCase := range []struct {
		id, directory string
		source        Source
	}{
		{"../git", "", Release},
		{"git", "", "unknown"},
		{"git", "", Development},
		{"git", "relative", Development},
	} {
		directory := t.TempDir()
		records := map[string]indexEntry{
			testCase.id: {Source: testCase.source, DevelopmentDirectory: testCase.directory, IsEnabled: true},
		}
		var data bytes.Buffer

		if err := gob.NewEncoder(&data).Encode(records); err != nil {
			t.Fatal(err)
		}
		writeFile(t, directory, "index.gob", data.String())

		if loader, err := Open(directory); loader != nil || err == nil {
			t.Fatalf("Open(%+v) = %v, %v", testCase, loader, err)
		}
	}
}

// TestIndexWriteFailure 用同名目录阻止索引替换，检查保存失败时用户仍可重试。
func TestIndexWriteFailure(t *testing.T) {
	ctx := t.Context()
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	source := extensionDir(t, "git", "")
	id := addSource(t, loader, source, Development)
	addSource(t, loader, releaseDir(t, directory, id), Release)
	disabledID := addSource(t, loader, extensionDir(t, "disabled", ""), Development)

	if err := loader.Disable(disabledID); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(directory, "index.gob")

	if err := os.Rename(index, filepath.Join(directory, "original.gob")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(index, 0700); err != nil {
		t.Fatal(err)
	}
	if err := loader.Disable(id); err == nil {
		t.Fatal("Disable succeeded without saving")
	}
	if err := loader.Switch(ctx, id, Release); err == nil {
		t.Fatal("Switch succeeded without saving")
	}
	if err := loader.Unlink(ctx, id); err == nil {
		t.Fatal("Unlink succeeded without saving")
	}
	if err := loader.Uninstall(id); err == nil {
		t.Fatal("Uninstall succeeded without saving")
	}
	status := checkStatus(t, loader, id, Development, true, false)

	if _, err := os.Stat(filepath.Join(status.Release.Directory, "main.ts")); err != nil {
		t.Fatal(err)
	}

	if err := loader.Enable(ctx, disabledID); err == nil {
		t.Fatal("Enable succeeded without saving")
	}
	checkStatus(t, loader, disabledID, Development, false, false)

	if _, err := loader.Add(ctx, extensionDir(t, "other", ""), Development); err == nil {
		t.Fatal("Add succeeded without saving")
	}
	if _, ok := loader.Status("other"); ok {
		t.Fatal("unsaved extension was left running")
	}
}
