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

const releaseJSON = `{"id":"git","name":"Git","version":"1.2.3"}`

// TestInstallGitHubArchive 市场响应和离线下载文件共用安装器，仓库名和标签不决定扩展身份。
func TestInstallGitHubArchive(t *testing.T) {
	data := extensionArchive(t,
		archiveEntry{"pax_global_header", "", tar.TypeXGlobalHeader},
		archiveEntry{"owner-repo-abc123/", "", tar.TypeDir},
		archiveEntry{"owner-repo-abc123/extension.json", releaseJSON, tar.TypeReg},
		archiveEntry{"owner-repo-abc123/icon.brand", `<svg viewBox="0 0 24 24"/>`, tar.TypeReg},
		archiveEntry{"owner-repo-abc123/main.lua", `assert(require("src.util") == 42)`, tar.TypeReg},
		archiveEntry{"owner-repo-abc123/src/util.lua", "return 42", tar.TypeReg},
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
		{"marketplace", bytes.NewBuffer(data), &Manifest{ID: "git", Version: "1.2.3"}},
	} {
		t.Run(source.name, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "extensions")
			loader := openTestLoader(t, directory)
			id, err := loader.Install(t.Context(), source.stream, source.listing)

			if err != nil {
				if strings.Contains(err.Error(), "mygo native build") {
					t.Skip(err)
				}
				t.Fatal(err)
			}
			status := checkStatus(t, loader, id, Release, true, false)

			if id != "git" || status.Release.Version != "1.2.3" || status.Release.Directory != filepath.Join(directory, id) || status.ReadIcon() == nil {
				t.Fatalf("installed = %+v", status)
			}
			state := loader.entries[id].state

			if duplicate, err := loader.Install(t.Context(), bytes.NewReader(data), nil); err == nil || duplicate != "" || loader.entries[id].state != state {
				t.Fatalf("duplicate install = %q, %v", duplicate, err)
			}
			loader.Close()
			restored := checkStatus(t, openTestLoader(t, directory), id, Release, true, false)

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
	id := addSource(t, loader, extensionDir(t, "git", ""), Development)
	state := loader.entries[id].state
	data := extensionArchive(t,
		archiveEntry{"./", "", tar.TypeDir},
		archiveEntry{"./extension.json", releaseJSON, tar.TypeReg},
		archiveEntry{"./main.lua", `error("broken release")`, tar.TypeReg},
	)
	installed, err := loader.Install(t.Context(), bytes.NewReader(data), nil)

	if err != nil || installed != id || loader.entries[id].state != state {
		t.Fatalf("install over development = %q, %v", installed, err)
	}
	status := checkStatus(t, loader, id, Development, true, false)
	loader.Close()
	restarted := openTestLoader(t, directory)

	if got := checkStatus(t, restarted, id, Development, true, false); got != status || got.Release.Version != "1.2.3" {
		t.Fatalf("after restart = %+v", got)
	}
	if err := restarted.Switch(t.Context(), id, Release); err == nil || !strings.Contains(err.Error(), "broken release") {
		t.Fatalf("switch = %v", err)
	}
	checkStatus(t, restarted, id, Release, true, true)
}

// TestInstallFailedEnable 首次启用失败保留安装结果，重启时不自动重试。
func TestInstallFailedEnable(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	data := extensionArchive(t,
		archiveEntry{"extension.json", releaseJSON, tar.TypeReg},
		archiveEntry{"main.lua", `error("entry failed")`, tar.TypeReg},
	)
	id, err := loader.Install(t.Context(), bytes.NewReader(data), nil)

	if err != nil && strings.Contains(err.Error(), "mygo native build") {
		t.Skip(err)
	}
	if id != "git" || err == nil || !strings.Contains(err.Error(), "entry failed") || strings.Contains(err.Error(), ".install-") {
		t.Fatalf("install = %q, %v", id, err)
	}
	checkStatus(t, loader, id, Release, false, true)
	loader.Close()
	checkStatus(t, openTestLoader(t, directory), id, Release, false, false)
}

// TestInstallRejectsArchive 结构、版本或归档校验失败均不执行入口，不留下目录和索引。
func TestInstallRejectsArchive(t *testing.T) {
	manifest := archiveEntry{"extension.json", releaseJSON, tar.TypeReg}
	main := archiveEntry{"main.lua", "return {}", tar.TypeReg}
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
		{"wrong id", valid, &Manifest{ID: "other", Version: "1.2.3"}},
		{"wrong version", valid, &Manifest{ID: "git", Version: "2.0.0"}},
		{"no manifest", extensionArchive(t, main), nil},
		{"no entry", extensionArchive(t, manifest), nil},
		{"invalid version", extensionArchive(t, archiveEntry{"extension.json", `{"id":"git","name":"Git"}`, tar.TypeReg}, main), nil},
		{"duplicate", extensionArchive(t, manifest, main, main), nil},
		{"multiple roots", extensionArchive(t, archiveEntry{"a/extension.json", releaseJSON, tar.TypeReg}, archiveEntry{"a/main.lua", "", tar.TypeReg}, archiveEntry{"b/file", "", tar.TypeReg}), nil},
		{"nested", extensionArchive(t, archiveEntry{"a/b/extension.json", releaseJSON, tar.TypeReg}, archiveEntry{"a/b/main.lua", "", tar.TypeReg}), nil},
		{"escape", extensionArchive(t, manifest, main, archiveEntry{"../outside", "", tar.TypeReg}), nil},
		{"windows path", extensionArchive(t, manifest, main, archiveEntry{`..\outside`, "", tar.TypeReg}), nil},
		{"symlink", extensionArchive(t, manifest, main, archiveEntry{"link", "", tar.TypeSymlink}), nil},
		{"hard link", extensionArchive(t, manifest, main, archiveEntry{"link", "", tar.TypeLink}), nil},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			directory := t.TempDir()
			loader := openTestLoader(t, directory)
			id, err := loader.Install(t.Context(), bytes.NewReader(testCase.data), testCase.listing)

			if id != "" || err == nil || len(loader.entries) != 0 {
				t.Fatalf("install = %q, %v, entries = %v", id, err, loader.entries)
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
		archiveEntry{"extension.json", releaseJSON, tar.TypeReg},
		archiveEntry{"main.lua", "return {}", tar.TypeReg},
	)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if id, err := loader.Install(ctx, bytes.NewReader(data), nil); id != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled install = %q, %v", id, err)
	}
	if err := os.Mkdir(filepath.Join(directory, indexFile), 0700); err != nil {
		t.Fatal(err)
	}
	if id, err := loader.Install(t.Context(), bytes.NewReader(data), nil); id != "" || err == nil || len(loader.entries) != 0 {
		t.Fatalf("install without writable index = %q, %v", id, err)
	}
	if files, err := os.ReadDir(directory); err != nil || len(files) != 1 || files[0].Name() != indexFile {
		t.Fatalf("after rollback = %v, %v", files, err)
	}
}
