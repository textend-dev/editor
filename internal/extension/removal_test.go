package extension

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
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
			packageName := addSource(t, loader, release, Release)
			addSource(t, loader, extensionDir(t, "git", ""), Development)

			if err := loader.Switch(t.Context(), packageName, testCase.source); err != nil {
				t.Fatal(err)
			}
			if !testCase.isEnabled {
				if err := loader.Disable(packageName); err != nil {
					t.Fatal(err)
				}
			}
			if !testCase.isEnabled || testCase.hasLoadError {
				loader.run = failEntry
			}
			previousState := loader.entries[packageName].state

			if err := loader.Unlink(t.Context(), packageName); (err != nil) != testCase.hasLoadError {
				t.Fatalf("Unlink = %v", err)
			}
			status := checkStatus(t, loader, packageName, Release, testCase.isEnabled, testCase.hasLoadError)

			if status.Development != (Package{}) || status.Release.Directory != release {
				t.Fatalf("sources after unlink = %+v", status.Installation)
			}
			if testCase.source == Release && loader.entries[packageName].state != previousState {
				t.Fatal("unlink restarted the running release")
			}
			if testCase.source == Development && previousState != nil && !previousState.(*testInstance).closed {
				t.Fatal("unlink left the development instance running")
			}
			loader.Close()

			restored := checkStatus(t, openTestLoader(t, directory), packageName, Release, testCase.isEnabled, false)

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
	packageName := addSource(t, loader, source, Development)
	previousState := loader.entries[packageName].state

	if err := loader.Unlink(t.Context(), packageName); err != nil {
		t.Fatal(err)
	}
	if _, ok := loader.Status(packageName); ok || !previousState.(*testInstance).closed {
		t.Fatal("unlink retained the development extension")
	}
	loader.Close()

	if _, ok := openTestLoader(t, directory).Status(packageName); ok {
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
	packageName := addSource(t, loader, release, Release)
	addSource(t, loader, source, Development)
	previousState := loader.entries[packageName].state

	if err := loader.Uninstall(packageName); err != nil {
		t.Fatal(err)
	}
	if _, ok := loader.Status(packageName); ok || !previousState.(*testInstance).closed {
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

	if _, ok := restored.Status(packageName); ok {
		t.Fatal("uninstalled extension returned after restart")
	}
}

// TestUninstallRelease 卸载运行中的正式版后，可立即用相同包名重新安装。
func TestUninstallRelease(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	release := releaseDir(t, directory, "git")
	packageName := addSource(t, loader, release, Release)
	previousState := loader.entries[packageName].state

	if err := loader.Uninstall(packageName); err != nil {
		t.Fatal(err)
	}
	if _, ok := loader.Status(packageName); ok || !previousState.(*testInstance).closed {
		t.Fatal("uninstall retained the release")
	}
	index, err := readIndex(filepath.Join(directory, indexFile))

	if err != nil || len(index) != 0 {
		t.Fatalf("index after uninstall = %v, %v", index, err)
	}
	addSource(t, loader, releaseDir(t, directory, "git"), Release)
	checkStatus(t, loader, packageName, Release, true, false)
}

// TestUninstallProtectsSource 正式版目录里有已关联的源码时，卸载不能连带删除源码。
func TestUninstallProtectsSource(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	release := releaseDir(t, directory, "git")
	packageName := addSource(t, loader, release, Release)
	source := filepath.Join(release, "checkout")

	if err := os.Rename(extensionDir(t, "git", ""), source); err != nil {
		t.Fatal(err)
	}
	addSource(t, loader, source, Development)

	if err := loader.Uninstall(packageName); err == nil {
		t.Fatal("uninstall accepted a release containing the development folder")
	}
	loader.Close()
	checkStatus(t, openTestLoader(t, directory), packageName, Development, true, false)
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
			packageName := addSource(t, loader, release, Release)

			if source == Development {
				addSource(t, loader, extensionDir(t, "git", ""), Development)
			}
			previous := loader.entries[packageName].state

			if err := os.Chmod(release, 0500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(release, 0700) })

			if err := loader.Uninstall(packageName); !errors.Is(err, os.ErrPermission) {
				t.Fatalf("Uninstall = %v", err)
			}
			checkStatus(t, loader, packageName, source, true, false)

			if loader.entries[packageName].state != previous {
				t.Fatal("failed uninstall replaced the running instance")
			}
			loader.Close()
			restored := openTestLoader(t, directory)
			checkStatus(t, restored, packageName, source, true, false)

			if err := os.Chmod(release, 0700); err != nil {
				t.Fatal(err)
			}
			if err := restored.Uninstall(packageName); err != nil {
				t.Fatal(err)
			}
		})
	}
}
