package extension

import (
	"archive/tar"
	"bytes"
	"encoding/gob"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// npmArchive 按 npm pack 的目录结构生成归档，使用默认的 TypeScript 入口。
func npmArchive(t *testing.T, name, id string) *bytes.Reader {
	t.Helper()
	manifest := fmt.Sprintf(`{"name":%q,"version":"1.2.3","textend":{"id":%q,"name":"Release"}}`, name, id)
	return bytes.NewReader(extensionArchive(t,
		archiveEntry{"package/package.json", manifest, tar.TypeReg},
		archiveEntry{"package/index.ts", `const ready: boolean = true`, tar.TypeReg},
	))
}

// openPackages 读取本地索引，已启用的扩展留给调用方启动。
func openPackages(t *testing.T, directory string) *Loader {
	t.Helper()
	loader, err := Open(directory)

	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(loader.Close)
	return loader
}

// TestPackageInstall 禁用和重启不释放扩展 ID，卸载后其他包才可使用该 ID。
func TestPackageInstall(t *testing.T) {
	base := t.TempDir()
	directory := filepath.Join(base, "extensions")
	config := filepath.Join(base, "config", "extensions")

	if err := os.MkdirAll(config, 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, config, "git.json", "{}")
	loader := openPackages(t, directory)
	const git = "@textend/extension-git"
	const theme = "@textend/extension-theme-ayu"
	const other = "textend-extension-git"

	for name, id := range map[string]string{git: "git", theme: "ayu"} {
		got, err := loader.Install(t.Context(), npmArchive(t, name, id), nil)

		if err != nil || got != name {
			t.Fatalf("install %s = %q, %v", name, got, err)
		}
		checkStatus(t, loader, name, Release, false, false)

		if err := loader.Enable(t.Context(), name); err != nil {
			t.Fatal(err)
		}
	}
	if err := loader.Disable(git); err != nil {
		t.Fatal(err)
	}
	loader.Close()
	loader = openPackages(t, directory)

	for _, name := range []string{git, theme} {
		status, ok := loader.Status(name)

		if !ok || status.Release.PackageName != name || status.Release.Directory != filepath.Join(directory, name) || status.IsEnabled != (name == theme) || status.IsActive || status.HasLoadError {
			t.Fatalf("restore %s = %+v, %v", name, status, ok)
		}
	}
	if name, err := loader.Install(t.Context(), npmArchive(t, other, "git"), nil); name != "" || err == nil {
		t.Fatalf("duplicate ID = %q, %v", name, err)
	}
	if _, err := os.Stat(filepath.Join(directory, other)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected package directory: %v", err)
	}
	loader.Close()
	loader = openPackages(t, directory)

	if _, ok := loader.Status(other); ok {
		t.Fatal("rejected package restored from the index")
	}
	if err := loader.LoadEnabled(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := loader.Uninstall(git); err != nil {
		t.Fatal(err)
	}
	if _, err := loader.Install(t.Context(), npmArchive(t, other, "git"), nil); err != nil {
		t.Fatal(err)
	}
	if err := loader.Enable(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, other, Release, true, false)
	loader.Close()
	loader = openPackages(t, directory)

	if _, err := os.Stat(filepath.Join(directory, git)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed directory: %v", err)
	}
	if _, ok := loader.Status(git); ok || len(loader.Statuses()) != 2 {
		t.Fatalf("after uninstall: %+v", loader.Statuses())
	}
	for _, path := range []string{filepath.Join(directory, theme, "package.json"), filepath.Join(directory, other, "package.json"), filepath.Join(config, "git.json")} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
}

// TestPackageUpdateConflict 更新包与已关联的开发版冲突时，保留旧目录和运行实例。
func TestPackageUpdateConflict(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	addSource(t, loader, extensionDir(t, "notes", ""), Development)
	name := addSource(t, loader, releaseDir(t, directory, "git"), Release)
	previous := loader.entries[name].state
	listing := Manifest{PackageName: name, Version: "1.2.3", ID: "notes"}

	if got, err := loader.Update(t.Context(), npmArchive(t, name, listing.ID), listing); got != "" || err == nil {
		t.Fatalf("conflicting update = %q, %v", got, err)
	}
	if loader.entries[name].state != previous {
		t.Fatal("conflicting update replaced the running extension")
	}
	loader.Close()
	status := checkStatus(t, openTestLoader(t, directory), name, Release, true, false)

	if status.Release.ID != "git" || status.Release.Version != "1.0.0" {
		t.Fatalf("release after failed update = %+v", status.Release)
	}
}

// TestPackageIndex 同名的正式版和开发版共用一条索引。禁用时也从所选清单读取扩展 ID。
func TestPackageIndex(t *testing.T) {
	const name = "@textend/extension-language-typescript"
	directory := t.TempDir()
	loader := openPackages(t, directory)

	if _, err := loader.Install(t.Context(), npmArchive(t, name, "ts"), nil); err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, name, Release, false, false)
	source := t.TempDir()
	writeFile(t, source, "package.json", `{"name":"@textend/extension-language-typescript","textend":{"id":"ts","name":"Local"},"exports":"./dev.ts"}`)
	writeFile(t, source, "dev.ts", `throw new Error("unexpected execution")`)
	t.Chdir(filepath.Dir(source))

	if got, err := loader.Add(t.Context(), filepath.Base(source), Development); err != nil || got != name {
		t.Fatalf("link = %q, %v", got, err)
	}
	loader.Close()
	data, err := os.ReadFile(filepath.Join(directory, indexFile))

	if err != nil {
		t.Fatal(err)
	}
	var index map[string]indexEntry

	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&index); err != nil {
		t.Fatal(err)
	}
	want := indexEntry{Source: Development, DevelopmentDirectory: source}

	if len(index) != 1 || !reflect.DeepEqual(index[name], want) {
		t.Fatalf("index = %+v", index)
	}
	loader = openPackages(t, directory)
	status, ok := loader.Status(name)

	if !ok || status.Source != Development || status.IsEnabled || status.IsActive || status.HasLoadError ||
		status.Selected().ID != "ts" || status.Selected().Name != "Local" || status.Release.Version != "1.2.3" {
		t.Fatalf("restored package = %+v, %v", status, ok)
	}
	if err := loader.Unlink(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	loader.Close()
	status, ok = openPackages(t, directory).Status(name)

	if !ok || status.Source != Release || status.IsEnabled || status.Development.Directory != "" || status.Selected().Name != "Release" {
		t.Fatalf("unlinked package = %+v, %v", status, ok)
	}
	if _, err := os.Stat(filepath.Join(source, "dev.ts")); err != nil {
		t.Fatal(err)
	}
}

// TestPackageScopeLink 作用域目录被换成外部链接后，不能把链接指向的包当作本机正式版删除。
func TestPackageScopeLink(t *testing.T) {
	const name = "@textend/extension-git"
	directory := t.TempDir()
	loader := openPackages(t, directory)

	if _, err := loader.Install(t.Context(), npmArchive(t, name, "git"), nil); err != nil {
		t.Fatal(err)
	}
	loader.Close()
	scope := filepath.Join(directory, "@textend")
	outside := filepath.Join(t.TempDir(), "unrelated")

	if err := os.Rename(scope, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, scope); err != nil {
		t.Skip(err)
	}
	loader = openPackages(t, directory)
	status, _ := loader.Status(name)
	err := loader.Uninstall(name)

	if _, statErr := os.Stat(filepath.Join(outside, "extension-git", "package.json")); err == nil || statErr != nil || status.Release.ID != "" {
		t.Fatalf("scope link followed: release = %+v, uninstall = %v, external manifest = %v", status.Release, err, statErr)
	}
}

// TestPackageDevelopmentFirst 先关联未发布的目录再补装正式版。源码暂时不可用时仍保留选择。
func TestPackageDevelopmentFirst(t *testing.T) {
	const name = "textend-extension-preview"
	source := t.TempDir()
	directory := t.TempDir()
	loader := openPackages(t, directory)
	writeFile(t, source, "package.json", `{"name":"textend-extension-preview","textend":{"id":"md","name":"Preview"},"exports":"./main.ts"}`)
	writeFile(t, source, "main.ts", "")

	if got, err := loader.Add(t.Context(), source, Development); err != nil || got != name {
		t.Fatalf("add = %q, %v", got, err)
	}
	if err := loader.Enable(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	if _, err := loader.Add(t.Context(), source, Development); err == nil {
		t.Fatal("second development folder accepted")
	}
	listing := &Manifest{PackageName: name, Version: "1.2.3"}

	if got, err := loader.Install(t.Context(), npmArchive(t, name, "md"), listing); err != nil || got != name {
		t.Fatalf("install = %q, %v", got, err)
	}
	loader.Close()

	if err := os.Remove(filepath.Join(source, "package.json")); err != nil {
		t.Fatal(err)
	}
	loader = openPackages(t, directory)
	status, ok := loader.Status(name)

	if !ok || status.Source != Development || status.Selected().PackageName != name || status.Selected().ID != "" || status.Release.ID != "md" {
		t.Fatalf("missing development manifest = %+v, %v", status, ok)
	}
	if err := loader.Switch(t.Context(), name, Release); err != nil {
		t.Fatal(err)
	}
	loader.Close()
	status, ok = openPackages(t, directory).Status(name)

	if !ok || status.Source != Release || status.Selected().ID != "md" || status.Development.Directory != source {
		t.Fatalf("restored selection = %+v, %v", status, ok)
	}
}

// TestPackageListingRejectsMismatch 只允许安装面板指定的完整包名和版本。
func TestPackageListingRejectsMismatch(t *testing.T) {
	const name = "@textend/extension-git"
	directory := t.TempDir()
	loader := openPackages(t, directory)

	for _, listing := range []Manifest{
		{PackageName: "textend-extension-git", ID: "git", Version: "1.2.3"},
		{PackageName: name, ID: "git", Version: "1.2.4"},
	} {
		if got, err := loader.Install(t.Context(), npmArchive(t, name, "git"), &listing); err == nil || got != "" {
			t.Fatalf("unexpected install = %q, %v", got, err)
		}
	}
	if files, err := os.ReadDir(directory); err != nil || len(files) != 0 {
		t.Fatalf("rejected package left files: %v, %v", files, err)
	}
}

// TestPackageRollback 写入索引失败时清理新包和本次创建的作用域，保留原有文件。
func TestPackageRollback(t *testing.T) {
	directory := t.TempDir()
	loader := openPackages(t, directory)

	if err := os.Mkdir(filepath.Join(directory, indexFile), 0700); err != nil {
		t.Fatal(err)
	}
	if name, err := loader.Install(t.Context(), npmArchive(t, "@textend/extension-git", "git"), nil); err == nil || name != "" || len(loader.Statuses()) != 0 {
		t.Fatalf("failed install = %q, %v, %+v", name, err, loader.Statuses())
	}
	if files, err := os.ReadDir(directory); err != nil || len(files) != 1 || files[0].Name() != indexFile {
		t.Fatalf("after rollback = %v, %v", files, err)
	}
}

// TestPackageDiscovery 没有索引的正式版默认禁用。清单中的完整包名必须与目录相符。
func TestPackageDiscovery(t *testing.T) {
	const name = "@textend/extension-git"
	directory := t.TempDir()
	loader := openPackages(t, directory)

	if _, err := loader.Install(t.Context(), npmArchive(t, name, "git"), nil); err != nil {
		t.Fatal(err)
	}
	loader.Close()
	index := filepath.Join(directory, indexFile)

	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	loader = openPackages(t, directory)
	status, ok := loader.Status(name)

	if !ok || status.IsEnabled || status.Selected().ID != "git" {
		t.Fatalf("discovered release = %+v, %v", status, ok)
	}
	loader.Close()

	if err := os.Rename(filepath.Join(directory, name), filepath.Join(directory, "textend-extension-git")); err != nil {
		t.Fatal(err)
	}
	if got := openPackages(t, directory).Statuses(); len(got) != 0 {
		t.Fatalf("mismatched directory: %+v", got)
	}
	if _, err := os.Stat(index); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("discovery wrote the index: %v", err)
	}
}
