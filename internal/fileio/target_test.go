package fileio

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestSameTargetAliasesAndHardLinks 按当前文件系统的实际行为区分别名和独立目录项。
func TestSameTargetAliasesAndHardLinks(t *testing.T) {
	for _, names := range [][2]string{
		{"Café.txt", "café.txt"},
		{"Café.txt", "Cafe\u0301.txt"},
		{"Straße.go", "STRASSE.go"},
		{"Café.txt", "other.txt"},
	} {
		t.Run(names[1], func(t *testing.T) {
			directory := t.TempDir()
			original := filepath.Join(directory, names[0])
			candidate := filepath.Join(directory, names[1])

			if err := os.WriteFile(original, nil, 0o600); err != nil {
				t.Fatal(err)
			}

			// 若可创建硬链接，两条路径就能被独立替换，即便指向相同的文件。
			err := os.Link(original, candidate)
			isAlias := errors.Is(err, os.ErrExist)

			if err != nil && !isAlias {
				t.Fatal(err)
			}
			first := resolveForTest(t, original)
			second := resolveForTest(t, candidate)

			if got := SameTarget(first, second); got != isAlias {
				t.Errorf("SameTarget(%q, %q) = %t, want %t", first, second, got, isAlias)
			}
			if isAlias && !EqualFold(original, candidate) {
				t.Errorf("watcher missed alias %q and %q", original, candidate)
			}
		})
	}
}

// TestResolveTargetKeepsSymlinkDestination 验证软链改指不改变已有标签保存的路径。
func TestResolveTargetKeepsSymlinkDestination(t *testing.T) {
	directory := t.TempDir()
	link := filepath.Join(directory, "link")
	first := filepath.Join(directory, "one")
	second := filepath.Join(directory, "two")

	for _, destination := range []string{first, second} {
		if err := os.WriteFile(destination, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Symlink(first, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create symbolic link: %v", err)
		}
		t.Fatal(err)
	}
	opened := resolveForTest(t, link)
	expected, err := StatRegular(opened)

	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(second, link); err != nil {
		t.Fatal(err)
	}
	if !SameTarget(opened, resolveForTest(t, first)) || SameTarget(opened, resolveForTest(t, link)) {
		t.Fatal("retargeting a symlink changed the identity of the open path")
	}
	for _, isSaveAs := range []bool{false, true} {
		if _, err := Save(link, []byte("draft"), isSaveAs, expected); !errors.Is(err, ErrTargetChanged) {
			t.Fatalf("write after retargeting: %v", err)
		}
	}
	if _, err := Save(opened, []byte("draft"), false, expected); err != nil {
		t.Fatal(err)
	}
	checkContents(t, first, "draft")
	checkContents(t, second, "")
}

// TestResolveParentAfterSymlink 覆盖已经存在的文件和即将创建的路径。
func TestResolveParentAfterSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("checks Unix path resolution")
	}
	root := t.TempDir()
	parent := filepath.Join(root, "real")
	child := filepath.Join(parent, "sub")

	if err := os.MkdirAll(child, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(child, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{root, parent} {
		if err := os.WriteFile(filepath.Join(directory, "existing"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)

	// Join 会直接消除 alias/..，保留用户传入的拼写才能验证解析顺序。
	for _, name := range []string{"existing", "new"} {
		expected := resolveForTest(t, filepath.Join(parent, name))

		for _, path := range []string{"alias/../" + name, root + "/alias/../" + name} {
			if got := resolveForTest(t, path); got != expected {
				t.Fatalf("ResolveTarget(%q) = %q, want %q", path, got, expected)
			}
		}
	}
}

// resolveForTest 按打开或另存时的规则取得可比较的路径。
func resolveForTest(t *testing.T, path string) string {
	t.Helper()
	resolved, err := ResolveTarget(path)

	if err != nil {
		t.Fatal(err)
	}
	return resolved
}
