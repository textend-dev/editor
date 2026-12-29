package fileio

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

const diskBytes = "\xef\xbb\xbffirst\r\nsecond\nlast\r"

// TestSaveKeepsLinksAndSaveAsReplaces 验证写回保留关联，另存即使选回原路径也只替换当前目录项。
func TestSaveKeepsLinksAndSaveAsReplaces(t *testing.T) {
	path, original := saveFixture(t)
	other := filepath.Join(t.TempDir(), "linked.txt")

	if err := os.Link(path, other); err != nil {
		t.Fatal(err)
	}
	info := original

	for _, draft := range []string{"short", "", "longer than the original document on disk"} {
		saved, err := Save(path, []byte(draft), false, info)

		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(original, saved) || saved.Size() != int64(len(draft)) || saved.Mode() != original.Mode() {
			t.Fatalf("in-place save: original %v, saved %v", original, saved)
		}
		checkContents(t, path, draft)
		checkContents(t, other, draft)
		info = saved
	}
	saved, err := Save(path, []byte("replacement"), true, info)

	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(original, saved) || saved.Mode() != original.Mode() {
		t.Fatalf("Save As: original %v, saved %v", original, saved)
	}
	checkContents(t, path, "replacement")
	checkContents(t, other, "longer than the original document on disk")
	checkNoTemps(t, path)
}

// TestSaveAsReadOnly 验证只读文件不能原地写入，另存后其他硬链接的只读属性保持不变。
func TestSaveAsReadOnly(t *testing.T) {
	path, _ := saveFixture(t)
	other := filepath.Join(t.TempDir(), "linked.txt")

	if err := os.Link(path, other); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(other, 0o600) })
	expected, err := CheckAccess(path)

	if err == nil {
		t.Skip("file permissions not enforced")
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Fatal(err)
	}
	if _, err := Save(path, []byte("draft"), false, expected); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("ordinary save did not reject a read-only file: %v", err)
	}
	saved, err := Save(path, []byte("draft"), true, expected)

	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(saved, expected) || saved.Mode().Perm()&0o200 == 0 {
		t.Fatalf("replacement is not a new writable file: %v", saved)
	}
	if info, err := StatRegular(other); err != nil || info.Mode() != expected.Mode() {
		t.Fatalf("remaining hard link changed: %v, %v", info, err)
	}
	checkContents(t, path, "draft")
	checkContents(t, other, diskBytes)
	checkNoTemps(t, path)
}

// TestSaveRejectsStaleTarget 验证目标出现、消失、被外部编辑或等长替换时不写盘。
func TestSaveRejectsStaleTarget(t *testing.T) {
	path, expected := saveFixture(t)

	checkChanged := func(info os.FileInfo) {
		t.Helper()

		for _, isSaveAs := range []bool{false, true} {
			if _, err := Save(path, []byte("draft"), isSaveAs, info); !errors.Is(err, ErrTargetChanged) {
				t.Fatalf("Save(isSaveAs=%t) = %v, want ErrTargetChanged", isSaveAs, err)
			}
		}
	}
	checkChanged(nil)
	checkContents(t, path, diskBytes)
	modified := expected.ModTime().Add(-time.Hour)

	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
	checkChanged(expected)
	checkContents(t, path, diskBytes)
	other := filepath.Join(t.TempDir(), "other")

	if err := os.Rename(path, other); err != nil {
		t.Fatal(err)
	}
	checkChanged(expected)

	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed path was recreated: %v", err)
	}
	replacement := strings.Repeat("a", len(diskBytes))

	if err := os.WriteFile(path, []byte(replacement), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, expected.ModTime(), expected.ModTime()); err != nil {
		t.Fatal(err)
	}
	checkChanged(expected)
	checkContents(t, path, replacement)
	checkNoTemps(t, path)
}

// TestSaveBackupFailure 验证即使文件本身可写，无法创建备份时也不进入写入阶段。
func TestSaveBackupFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix directory permissions")
	}
	path, expected := saveFixture(t)
	directory := filepath.Dir(path)

	if err := os.Chmod(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(directory, 0o700) })

	if probe, err := os.CreateTemp(directory, "probe"); err == nil {
		_ = probe.Close()
		t.Skip("directory permissions not enforced")
	}
	if _, err := CheckAccess(path); err != nil {
		t.Fatalf("expected the original file to remain writable: %v", err)
	}

	for _, isSaveAs := range []bool{false, true} {
		_, err := Save(path, []byte("draft"), isSaveAs, expected)

		if !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), "back up") {
			t.Fatalf("backup failure: %v", err)
		}
		checkContents(t, path, diskBytes)
		checkNoTemps(t, path)
	}
}

// TestSaveWriteFailure 将真实写入中断在原长度之前或之后，确认恢复字节、长度和硬链接。
func TestSaveWriteFailure(t *testing.T) {
	writeErr := errors.New("interrupted document write")

	for _, isSaveAs := range []bool{false, true} {
		for _, partial := range []string{"", "x", strings.Repeat("x", len(diskBytes)+1)} {
			path, expected := saveFixture(t)
			other := filepath.Join(t.TempDir(), "linked.txt")

			if err := os.Link(path, other); err != nil {
				t.Fatal(err)
			}
			source := io.MultiReader(strings.NewReader(partial), iotest.ErrReader(writeErr))

			if _, err := save(path, source, isSaveAs, expected); !errors.Is(err, writeErr) {
				t.Fatalf("partial write (%d): %v", len(partial), err)
			}
			info, err := StatRegular(path)

			if err != nil || !os.SameFile(info, expected) || info.Mode() != expected.Mode() {
				t.Fatalf("original changed: %v, %v", info, err)
			}
			checkContents(t, path, diskBytes)
			checkContents(t, other, diskBytes)
			checkNoTemps(t, path)
		}
	}
}

// TestSaveRecoveryFailure 模拟部分写入后原路径被占用，恢复不得改写新文件，须保留原始备份。
func TestSaveRecoveryFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires renaming an open file")
	}
	path, expected := saveFixture(t)
	moved := filepath.Join(t.TempDir(), "moved.txt")
	writeErr := errors.New("interrupted document write")
	source := io.MultiReader(strings.NewReader("partial"), failRead(func() error {
		if err := os.Rename(path, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("other"), 0o600); err != nil {
			t.Fatal(err)
		}
		return writeErr
	}))
	_, err := save(path, source, false, expected)

	recovery, ok := errors.AsType[*RecoveryError](err)

	if !ok || recovery.Path != path || !errors.Is(err, writeErr) || !errors.Is(err, ErrTargetChanged) {
		t.Fatalf("missing write or recovery error: %v", err)
	}
	checkContents(t, path, "other")
	backups, globErr := filepath.Glob(filepath.Join(filepath.Dir(path), ".textend-*"))

	if globErr != nil || len(backups) != 1 || recovery.BackupPath != backups[0] {
		t.Fatalf("backup location: files=%v, glob=%v, error=%v", backups, globErr, err)
	}
	checkContents(t, backups[0], diskBytes)
}

// TestSaveRechecksAfterWrite 原文件写入成功，但同名路径已被替换，不能将新文件登记为保存结果。
func TestSaveRechecksAfterWrite(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires replacing an open file")
	}
	path, expected := saveFixture(t)
	next := path + ".new"

	if err := os.WriteFile(next, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	source := io.MultiReader(strings.NewReader("draft"), failRead(func() error {
		if err := os.Rename(next, path); err != nil {
			t.Fatal(err)
		}
		return io.EOF
	}))
	info, err := save(path, source, false, expected)

	if info != nil || !errors.Is(err, ErrTargetChanged) {
		t.Fatalf("save returned (%v, %v), want (nil, ErrTargetChanged)", info, err)
	}
	checkContents(t, path, "other")
	checkNoTemps(t, path)
}

// TestSaveAsRechecksBeforeReplace 验证写新文件期间出现的外部修改不会被替换。
func TestSaveAsRechecksBeforeReplace(t *testing.T) {
	path, expected := saveFixture(t)
	source := io.MultiReader(strings.NewReader("draft"), failRead(func() error {
		if err := os.WriteFile(path, []byte("changed"), 0o600); err != nil {
			t.Fatal(err)
		}
		return io.EOF
	}))

	if _, err := save(path, source, true, expected); !errors.Is(err, ErrTargetChanged) {
		t.Fatalf("Save As after external edit: %v", err)
	}
	checkContents(t, path, "changed")
	checkNoTemps(t, path)
}

// failRead 在前一段字节真正写入后改变测试文件并结束输入。
type failRead func() error

func (fail failRead) Read([]byte) (int, error) {
	return 0, fail()
}

// saveFixture 创建包含 BOM 和混合行尾的磁盘原文。
func saveFixture(t *testing.T) (string, os.FileInfo) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "draft.txt")

	if err := os.WriteFile(path, []byte(diskBytes), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := StatRegular(path)

	if err != nil {
		t.Fatal(err)
	}
	return path, info
}

// checkContents 核对未经解码的文件内容及长度。
func checkContents(t *testing.T, path, expected string) {
	t.Helper()

	if data, err := os.ReadFile(path); err != nil || string(data) != expected {
		t.Fatalf("read %q = (%q, %v), want %q", path, data, err, expected)
	}
}

// checkNoTemps 核对成功或失败后目录内只剩原路径。
func checkNoTemps(t *testing.T, path string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))

	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(path) {
		t.Fatalf("unexpected files: %v, %v", entries, err)
	}
}
