package fileio

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// TestWriteBytesPreservesSpecialFiles 验证写入不会把管道或未解析的软链替换成普通文件。
func TestWriteBytesPreservesSpecialFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix named pipes")
	}
	directory := t.TempDir()
	pipe := filepath.Join(directory, "pipe")

	if err := exec.Command("mkfifo", pipe).Run(); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(directory, "link")

	if err := os.Symlink(link, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{pipe, link} {
		if err := WriteBytes(path, []byte("draft")); !errors.Is(err, ErrNotRegularFile) {
			t.Fatalf("writing %q: %v, want ErrNotRegularFile", path, err)
		}
		if _, err := Save(path, []byte("draft"), true, nil); !errors.Is(err, ErrNotRegularFile) {
			t.Fatalf("saving %q: %v, want ErrNotRegularFile", path, err)
		}
	}
}

// TestNewFileWritesUseSystemPermissions 验证新文件和不可读目标的另存都遵循进程 umask。
func TestNewFileWritesUseSystemPermissions(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("checks Unix file creation permissions")
	}
	const childVariable = "TEXTEND_TEST_NEW_FILE_PERMISSIONS"

	if os.Getenv(childVariable) != "1" {
		executable, err := os.Executable()

		if err != nil {
			t.Fatal(err)
		}
		pattern := "^" + t.Name() + "$"

		for _, mask := range []string{"077", "002"} {
			t.Run(mask, func(t *testing.T) {
				command := exec.Command("sh", "-c", `umask "$1" && exec "$2" -test.run "$3"`, "permissions-test", mask, executable, pattern)
				command.Env = append(os.Environ(), childVariable+"=1")

				if output, err := command.CombinedOutput(); err != nil {
					t.Fatalf("file creation under umask %s: %v\n%s", mask, err, output)
				}
			})
		}
		return
	}

	directory := t.TempDir()
	reference := filepath.Join(directory, "reference.txt")

	if err := os.WriteFile(reference, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	referenceInfo, err := os.Stat(reference)

	if err != nil {
		t.Fatal(err)
	}
	newPath := filepath.Join(directory, "new.txt")
	configPath := filepath.Join(directory, "settings.json")

	if err := WriteBytes(configPath, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(newPath, []byte("new"), true, nil); err != nil {
		t.Fatal(err)
	}
	paths := []string{newPath, configPath}
	replacementPath := filepath.Join(directory, "replacement.txt")

	if err := os.WriteFile(replacementPath, []byte("old"), 0o200); err != nil {
		t.Fatal(err)
	}
	expected, err := CheckAccess(replacementPath)

	// 特权账号可能仍能读取 0200 的文件，此时只验证新建权限。
	if errors.Is(err, os.ErrPermission) {
		if _, err := Save(replacementPath, []byte("replacement"), true, expected); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, replacementPath)
	} else if err != nil {
		t.Fatal(err)
	}

	for _, path := range paths {
		info, err := os.Stat(path)

		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != referenceInfo.Mode().Perm() {
			t.Errorf("%s permissions = %04o, want %04o from ordinary file creation", filepath.Base(path), info.Mode().Perm(), referenceInfo.Mode().Perm())
		}
	}
}

// TestWritePreservesTargetUntilCommit 验证应用数据写入失败不替换旧文件。
func TestWritePreservesTargetUntilCommit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.txt")

	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	writeErr := errors.New("interrupted write")
	err := Write(path, 0o644, func(writer io.Writer) error {
		if _, err := io.WriteString(writer, "partial"); err != nil {
			return err
		}
		return writeErr
	})
	if !errors.Is(err, writeErr) {
		t.Fatalf("Write error = %v, want %v", err, writeErr)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "old" {
		t.Fatalf("target after failed Write = %q, %v", data, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("directory after failed Write = %v, %v", entries, err)
	}

	if err := WriteBytes(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new" {
		t.Fatalf("target after WriteBytes = %q, %v", data, err)
	}
	info, err := os.Stat(path)

	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("target permissions = %o, want 600", info.Mode().Perm())
	}
}
