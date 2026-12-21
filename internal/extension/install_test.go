package extension

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// archiveEntry 保留归档顺序，允许构造重名文件和 Git 的全局 PAX 头。
type archiveEntry struct {
	name, data string
	kind       byte
}

// extensionArchive 在内存中创建 tar.gz，无需依赖系统 tar 或 Git。
func extensionArchive(t *testing.T, entries ...archiveEntry) []byte {
	t.Helper()
	var data bytes.Buffer
	compressed := gzip.NewWriter(&data)
	archive := tar.NewWriter(compressed)

	for _, item := range entries {
		header := tar.Header{Name: item.name, Typeflag: item.kind, Size: int64(len(item.data))}

		if item.kind == tar.TypeXGlobalHeader {
			header.PAXRecords = map[string]string{"comment": strings.Repeat("a", 40)}
		}
		if err := archive.WriteHeader(&header); err != nil {
			t.Fatal(err)
		}
		if item.data != "" {
			if _, err := io.WriteString(archive, item.data); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := errors.Join(archive.Close(), compressed.Close()); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

const releaseJSON = `{"name":"textend-extension-git","textend":{"id":"git","name":"Git"},"exports":"./main.ts","version":"1.2.3"}`

// TestInstallArchive 市场响应和离线下载文件共用安装器，外层目录不决定扩展身份。
func TestInstallArchive(t *testing.T) {
	data := extensionArchive(t,
		archiveEntry{"pax_global_header", "", tar.TypeXGlobalHeader},
		archiveEntry{"owner-repo-abc123/", "", tar.TypeDir},
		archiveEntry{"owner-repo-abc123/package.json", releaseJSON, tar.TypeReg},
		archiveEntry{"owner-repo-abc123/main.ts", "export {}", tar.TypeReg},
	)
	path := filepath.Join(t.TempDir(), "source.tar.gz")

	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)

	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	for _, source := range []struct {
		name    string
		stream  io.Reader
		listing *Manifest
	}{
		{"local", file, nil},
		{"marketplace", bytes.NewBuffer(data), &Manifest{PackageName: "textend-extension-git", Version: "1.2.3"}},
	} {
		t.Run(source.name, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "extensions")
			loader := openTestLoader(t, directory)
			packageName, err := loader.Install(t.Context(), source.stream, source.listing)

			if err != nil {
				t.Fatal(err)
			}
			checkStatus(t, loader, packageName, Release, false, false)

			if err := loader.Enable(t.Context(), packageName); err != nil {
				t.Fatal(err)
			}
			status := checkStatus(t, loader, packageName, Release, true, false)

			if packageName != "textend-extension-git" || status.Release.Version != "1.2.3" || status.Release.Directory != filepath.Join(directory, packageName) {
				t.Fatalf("installed = %+v", status)
			}
			state := loader.entries[packageName].state

			if duplicate, err := loader.Install(t.Context(), bytes.NewReader(data), nil); err == nil || duplicate != "" || loader.entries[packageName].state != state {
				t.Fatalf("duplicate install = %q, %v", duplicate, err)
			}
			loader.Close()
			restored := checkStatus(t, openTestLoader(t, directory), packageName, Release, true, false)

			if restored != status {
				t.Fatalf("after restart = %+v, want %+v", restored, status)
			}
			if files, err := os.ReadDir(directory); err != nil || len(files) != 2 {
				t.Fatalf("expected only release and index, got %v, %v", files, err)
			}
		})
	}
}

// TestInstallAlongsideDevelopment 补装正式版不切换来源，不执行新入口。切换后才会遇到入口错误。
func TestInstallAlongsideDevelopment(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	packageName := addSource(t, loader, extensionDir(t, "git", ""), Development)
	state := loader.entries[packageName].state
	loader.run = failEntry
	data := extensionArchive(t,
		archiveEntry{"./", "", tar.TypeDir},
		archiveEntry{"./package.json", releaseJSON, tar.TypeReg},
		archiveEntry{"./main.ts", "export {}", tar.TypeReg},
	)
	installed, err := loader.Install(t.Context(), bytes.NewReader(data), nil)

	if err != nil || installed != packageName || loader.entries[packageName].state != state {
		t.Fatalf("install over development = %q, %v", installed, err)
	}
	status := checkStatus(t, loader, packageName, Development, true, false)
	loader.Close()
	restarted := openTestLoader(t, directory)

	if got := checkStatus(t, restarted, packageName, Development, true, false); got != status || got.Release.Version != "1.2.3" {
		t.Fatalf("after restart = %+v", got)
	}
	restarted.run = failEntry

	if err := restarted.Switch(t.Context(), packageName, Release); !errors.Is(err, errEntry) {
		t.Fatalf("switch = %v", err)
	}
	checkStatus(t, restarted, packageName, Release, true, true)
}

// TestInstallFailedEnable 首次启用失败保留安装结果，重启时不自动重试。
func TestInstallFailedEnable(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	data := extensionArchive(t,
		archiveEntry{"package.json", releaseJSON, tar.TypeReg},
		archiveEntry{"main.ts", "export {}", tar.TypeReg},
	)
	loader.run = failEntry
	packageName, err := loader.Install(t.Context(), bytes.NewReader(data), nil)

	if packageName != "textend-extension-git" || err != nil {
		t.Fatalf("install = %q, %v", packageName, err)
	}
	checkStatus(t, loader, packageName, Release, false, false)

	if err := loader.Enable(t.Context(), packageName); !errors.Is(err, errEntry) || strings.Contains(err.Error(), ".install-") {
		t.Fatalf("enable = %v", err)
	}
	checkStatus(t, loader, packageName, Release, false, true)
	loader.Close()
	checkStatus(t, openTestLoader(t, directory), packageName, Release, false, false)
}

// TestInstallRejectsArchive 结构、版本或归档校验失败均不执行入口，不留下目录和索引。
func TestInstallRejectsArchive(t *testing.T) {
	manifest := archiveEntry{"package.json", releaseJSON, tar.TypeReg}
	main := archiveEntry{"main.ts", "export {}", tar.TypeReg}
	valid := extensionArchive(t, manifest, main)
	damaged := bytes.Clone(valid)
	damaged[len(damaged)-8] ^= 1

	for _, testCase := range []struct {
		name    string
		data    []byte
		listing *Manifest
	}{
		{"invalid gzip", []byte("invalid"), nil},
		{"interrupted", valid[:len(valid)-4], nil},
		{"checksum", damaged, nil},
		{"wrong package", valid, &Manifest{PackageName: "textend-extension-other", Version: "1.2.3"}},
		{"wrong version", valid, &Manifest{PackageName: "textend-extension-git", Version: "2.0.0"}},
		{"no manifest", extensionArchive(t, main), nil},
		{"no entry", extensionArchive(t, manifest), nil},
		{"invalid version", extensionArchive(t, archiveEntry{"package.json", `{"name":"textend-extension-git","textend":{"id":"git","name":"Git"},"exports":"./main.ts"}`, tar.TypeReg}, main), nil},
		{"duplicate", extensionArchive(t, manifest, main, main), nil},
		{"multiple roots", extensionArchive(t, archiveEntry{"a/package.json", releaseJSON, tar.TypeReg},
			archiveEntry{"a/main.ts", "", tar.TypeReg}, archiveEntry{"b/file", "", tar.TypeReg}), nil},
		{"nested", extensionArchive(t, archiveEntry{"a/b/package.json", releaseJSON, tar.TypeReg},
			archiveEntry{"a/b/main.ts", "", tar.TypeReg}), nil},
		{"escape", extensionArchive(t, manifest, main, archiveEntry{"../outside", "", tar.TypeReg}), nil},
		{"windows path", extensionArchive(t, manifest, main, archiveEntry{`..\outside`, "", tar.TypeReg}), nil},
		{"symlink", extensionArchive(t, manifest, main, archiveEntry{"link", "", tar.TypeSymlink}), nil},
		{"hard link", extensionArchive(t, manifest, main, archiveEntry{"link", "", tar.TypeLink}), nil},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			directory := t.TempDir()
			loader := openTestLoader(t, directory)
			packageName, err := loader.Install(t.Context(), bytes.NewReader(testCase.data), testCase.listing)

			if packageName != "" || err == nil || len(loader.entries) != 0 {
				t.Fatalf("install = %q, %v, entries = %v", packageName, err, loader.entries)
			}
			if files, err := os.ReadDir(directory); err != nil || len(files) != 0 {
				t.Fatalf("after rejection = %v, %v", files, err)
			}
		})
	}
}

// TestInstallRollback 取消或无法写入索引时不留下可在下次启动被发现的正式版。
func TestInstallRollback(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	data := extensionArchive(t,
		archiveEntry{"package.json", releaseJSON, tar.TypeReg},
		archiveEntry{"main.ts", "export {}", tar.TypeReg},
	)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if packageName, err := loader.Install(ctx, bytes.NewReader(data), nil); packageName != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled install = %q, %v", packageName, err)
	}
	if err := os.Mkdir(filepath.Join(directory, indexFile), 0700); err != nil {
		t.Fatal(err)
	}
	if packageName, err := loader.Install(t.Context(), bytes.NewReader(data), nil); packageName != "" || err == nil || len(loader.entries) != 0 {
		t.Fatalf("install without writable index = %q, %v", packageName, err)
	}
	if files, err := os.ReadDir(directory); err != nil || len(files) != 1 || files[0].Name() != indexFile {
		t.Fatalf("after rollback = %v, %v", files, err)
	}
}

// TestReleaseUpdate 重复安装不覆盖旧版，显式更新替换目录并保留开发关联、配置和启用选择。
func TestReleaseUpdate(t *testing.T) {
	const name = "textend-extension-git"
	base := t.TempDir()
	directory := filepath.Join(base, "extensions")
	config := filepath.Join(base, "config", "extensions")

	if err := os.MkdirAll(config, 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, config, "git.json", "{}")
	loader := openTestLoader(t, directory)
	development := extensionDir(t, "git", "")
	addSource(t, loader, development, Development)
	install := func(version string) *bytes.Reader {
		manifest := strings.Replace(releaseJSON, "1.2.3", version, 1)
		return bytes.NewReader(extensionArchive(t,
			archiveEntry{"package/package.json", manifest, tar.TypeReg},
			archiveEntry{"package/main.ts", version, tar.TypeReg},
		))
	}
	if _, err := loader.Install(t.Context(), install("1.2.3"), nil); err != nil {
		t.Fatal(err)
	}
	listing := Manifest{PackageName: name, Version: "1.3.0"}

	if _, err := loader.Update(t.Context(), install("1.3.0"), listing); err == nil {
		t.Fatal("updated selected development version")
	}
	if err := loader.Switch(t.Context(), name, Release); err != nil {
		t.Fatal(err)
	}
	current := checkStatus(t, loader, name, Release, true, false)
	writeFile(t, current.Release.Directory, "removed.ts", "obsolete")
	previous := loader.entries[name].state.(*testInstance)

	if _, err := loader.Install(t.Context(), install("1.3.0"), &listing); err == nil {
		t.Fatal("duplicate accepted")
	}
	if _, err := loader.Update(t.Context(), install("1.4.0"), listing); err == nil {
		t.Fatal("wrong release accepted")
	}
	if _, err := loader.Update(t.Context(), bytes.NewReader([]byte("incomplete")), listing); err == nil {
		t.Fatal("incomplete archive accepted")
	}
	if previous.closed || checkStatus(t, loader, name, Release, true, false) != current {
		t.Fatal("changed release before validation")
	}
	if got, err := loader.Update(t.Context(), install("1.3.0"), listing); err != nil || got != name {
		t.Fatalf("update = %q, %v", got, err)
	}
	updated := checkStatus(t, loader, name, Release, true, false)

	if !previous.closed || updated.Release.Version != "1.3.0" || updated.Development != current.Development {
		t.Fatal(updated)
	}
	if _, err := os.Stat(filepath.Join(current.Release.Directory, "removed.ts")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("obsolete file: %v", err)
	}
	if _, err := loader.Update(t.Context(), install("1.3.0"), listing); err == nil {
		t.Fatal("reapplied same release")
	}
	if err := loader.Disable(name); err != nil {
		t.Fatal(err)
	}
	listing.Version = "1.4.0"

	if _, err := loader.Update(t.Context(), install("1.4.0"), listing); err != nil {
		t.Fatal(err)
	}
	loader.Close()
	restored := checkStatus(t, openTestLoader(t, directory), name, Release, false, false)

	if restored.Release.Version != "1.4.0" || restored.Development != current.Development {
		t.Fatal(restored)
	}
	if contents, err := os.ReadFile(filepath.Join(config, "git.json")); err != nil || string(contents) != "{}" {
		t.Fatalf("settings %q, %v", contents, err)
	}
	if files, err := os.ReadDir(directory); err != nil || len(files) != 2 {
		t.Fatalf("unexpected files %v, %v", files, err)
	}
}
