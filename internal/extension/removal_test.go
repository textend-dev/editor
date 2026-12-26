package extension

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/MoeForge/moejs"
)

// TestUnlinkWithRelease 解除关联只在开发版已启用时加载正式版，加载失败也不恢复关联。
func TestUnlinkWithRelease(t *testing.T) {
	for _, testCase := range []struct {
		name         string
		source       Source
		isEnabled    bool
		hasLoadError bool
	}{
		{"switch to release", Development, true, false},
		{"keep running release", Release, true, false},
		{"stay disabled", Development, false, false},
		{"broken release", Development, true, true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			directory := t.TempDir()
			loader := openTestLoader(t, directory)
			release := releaseDir(t, directory, "git")
			id := addSource(t, loader, release, Release)
			addSource(t, loader, extensionDir(t, id, ""), Development)

			if err := loader.Switch(t.Context(), id, testCase.source); err != nil {
				t.Fatal(err)
			}
			if !testCase.isEnabled {
				if err := loader.Disable(id); err != nil {
					t.Fatal(err)
				}
			}
			if !testCase.isEnabled || testCase.hasLoadError {
				writeFile(t, release, "main.ts", `throw new Error("broken release")`)
			}
			previousState := loader.entries[id].state

			if err := loader.Unlink(t.Context(), id); (err != nil) != testCase.hasLoadError {
				t.Fatalf("Unlink = %v", err)
			}
			status := checkStatus(t, loader, id, Release, testCase.isEnabled, testCase.hasLoadError)

			if status.Development != (Package{}) || status.Release.Directory != release {
				t.Fatalf("sources after unlink = %+v", status.Installation)
			}
			if testCase.source == Release && loader.entries[id].state != previousState {
				t.Fatal("unlink restarted the running release")
			}
			if testCase.source == Development && previousState != nil && previousState.(*background).loop.RunOnLoop(func(*moejs.Runtime) {}) {
				t.Fatal("unlink left the development instance running")
			}
			loader.Close()

			if testCase.hasLoadError {
				writeFile(t, release, "main.ts", "export {}")
			}
			restored := checkStatus(t, openTestLoader(t, directory), id, Release, testCase.isEnabled, false)

			if restored.Installation != status.Installation {
				t.Fatalf("restored sources = %+v", restored.Installation)
			}
		})
	}
}

// TestUnlinkDevelopmentOnly 只有开发版时解除关联，删除安装记录并保留源码。
func TestUnlinkDevelopmentOnly(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	source := extensionDir(t, "git", "")
	id := addSource(t, loader, source, Development)
	previousState := loader.entries[id].state

	if err := loader.Unlink(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if _, ok := loader.Status(id); ok || previousState.(*background).loop.RunOnLoop(func(*moejs.Runtime) {}) {
		t.Fatal("unlink retained the development extension")
	}
	loader.Close()

	if _, ok := openTestLoader(t, directory).Status(id); ok {
		t.Fatal("unlinked extension returned after restart")
	}
	if _, err := os.Stat(filepath.Join(source, "main.ts")); err != nil {
		t.Fatal(err)
	}
}

// TestUninstallBothSources 卸载清除两个来源的关联，只删除正式版目录。
func TestUninstallBothSources(t *testing.T) {
	dataDir := t.TempDir()
	directory := filepath.Join(dataDir, "extensions")
	config := filepath.Join(dataDir, "config", "extensions")

	if err := os.MkdirAll(config, 0700); err != nil {
		t.Fatal(err)
	}
	const settings = `{"path":"/usr/local/bin/git"}`
	writeFile(t, config, "git.json", settings)
	loader := openTestLoader(t, directory)
	other := addSource(t, loader, extensionDir(t, "other", ""), Development)
	release := releaseDir(t, directory, "git")
	source := extensionDir(t, "git", "")
	id := addSource(t, loader, release, Release)
	addSource(t, loader, source, Development)
	previousState := loader.entries[id].state

	if err := loader.Uninstall(id); err != nil {
		t.Fatal(err)
	}
	if _, ok := loader.Status(id); ok || previousState.(*background).loop.RunOnLoop(func(*moejs.Runtime) {}) {
		t.Fatal("uninstall retained the extension")
	}
	if _, err := os.Stat(release); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("release directory after uninstall: %v", err)
	}
	if _, err := os.Stat(filepath.Join(source, "main.ts")); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(config, "git.json")); err != nil || string(data) != settings {
		t.Fatalf("settings after uninstall = %q, %v", data, err)
	}
	loader.Close()
	restored := openTestLoader(t, directory)
	checkStatus(t, restored, other, Development, true, false)

	if _, ok := restored.Status(id); ok {
		t.Fatal("uninstalled extension returned after restart")
	}
}

// TestUninstallRelease 卸载运行中的正式版后，可立即用相同 ID 重新安装。
func TestUninstallRelease(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	release := releaseDir(t, directory, "git")
	id := addSource(t, loader, release, Release)
	previousState := loader.entries[id].state

	if err := loader.Uninstall(id); err != nil {
		t.Fatal(err)
	}
	if _, ok := loader.Status(id); ok || previousState.(*background).loop.RunOnLoop(func(*moejs.Runtime) {}) {
		t.Fatal("uninstall retained the release")
	}
	index, err := readIndex(filepath.Join(directory, indexFile))

	if err != nil || len(index) != 0 {
		t.Fatalf("index after uninstall = %v, %v", index, err)
	}
	addSource(t, loader, releaseDir(t, directory, id), Release)
	checkStatus(t, loader, id, Release, true, false)
}

// TestUninstallProtectsSource 正式版目录里有已关联的源码时，卸载不能连带删除源码。
func TestUninstallProtectsSource(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	release := releaseDir(t, directory, "git")
	id := addSource(t, loader, release, Release)
	source := filepath.Join(release, "checkout")

	if err := os.Rename(extensionDir(t, id, ""), source); err != nil {
		t.Fatal(err)
	}
	addSource(t, loader, source, Development)

	if err := loader.Uninstall(id); err == nil {
		t.Fatal("uninstall accepted a release containing the development folder")
	}
	loader.Close()
	checkStatus(t, openTestLoader(t, directory), id, Development, true, false)
}

// TestUninstallPermissionFailure 正式版无法删除时保留当前实例和索引，可在恢复权限后重试。
func TestUninstallPermissionFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix directory permissions")
	}
	for _, source := range []Source{Release, Development} {
		t.Run(string(source), func(t *testing.T) {
			directory := t.TempDir()
			loader := openTestLoader(t, directory)
			release := releaseDir(t, directory, "git")
			id := addSource(t, loader, release, Release)

			if source == Development {
				addSource(t, loader, extensionDir(t, id, ""), Development)
			}
			previous := loader.entries[id].state

			if err := os.Chmod(release, 0500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(release, 0700) })

			if err := loader.Uninstall(id); !errors.Is(err, os.ErrPermission) {
				t.Fatalf("Uninstall = %v", err)
			}
			checkStatus(t, loader, id, source, true, false)

			if loader.entries[id].state != previous {
				t.Fatal("failed uninstall replaced the running instance")
			}
			loader.Close()
			restored := openTestLoader(t, directory)
			checkStatus(t, restored, id, source, true, false)

			if err := os.Chmod(release, 0700); err != nil {
				t.Fatal(err)
			}
			if err := restored.Uninstall(id); err != nil {
				t.Fatal(err)
			}
		})
	}
}
