package extension

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

// TestReleaseManifest 读取正式版清单，保留版本原文和展示信息。
func TestReleaseManifest(t *testing.T) {
	files := manifestFiles(`{
		"id": "markdown-preview2",
		"name": "Markdown 预览",
		"version": "1.2.3-rc.1+build.007",
		"description": "Preview Markdown files.",
		"repository": "https://github.com/example/markdown-preview"
	}`)
	want := Manifest{
		ID: "markdown-preview2", Name: "Markdown 预览", Version: "1.2.3-rc.1+build.007",
		Description: "Preview Markdown files.", Repository: "https://github.com/example/markdown-preview",
	}

	if got, err := ReadManifest(files, Release); err != nil || got != want {
		t.Fatalf("ReadManifest = %+v, %v, want %+v", got, err, want)
	}
}

// TestDevelopmentManifest 验证未发布的扩展可直接读取，开发版始终忽略 version。
func TestDevelopmentManifest(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())

	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	want := Manifest{ID: "zh", Name: "中文"}

	for _, field := range []string{"", `,"version":"1.0.0"`, `,"version":"local"`, `,"version":42`} {
		data := []byte(`{"id":"zh","name":"中文"` + field + `}`)

		if err := root.WriteFile("extension.json", data, 0600); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadManifest(root.FS(), Development); err != nil || got != want {
			t.Errorf("ReadManifest(%s) = %+v, %v, want %+v", data, got, err, want)
		}
	}
}

// TestManifestSource 防止调用方遗漏来源时跳过版本校验。
func TestManifestSource(t *testing.T) {
	files := manifestFiles(`{"id":"git","name":"Git","version":"1.0.0"}`)

	if _, err := ReadManifest(files, ""); err == nil {
		t.Fatal("accepted an unspecified source")
	}
}

// TestReleaseVersion 验证完整 SemVer，拒绝 Go 版本简写、标签前缀和非法后缀。
func TestReleaseVersion(t *testing.T) {
	for _, version := range []string{"0.0.0", "1.10.23", "1.2.3-alpha.0", "1.2.3+001", "1.2.3-01a+git.9"} {
		data := `{"id":"7zip","name":"7-Zip","version":"` + version + `"}`
		got, err := ReadManifest(manifestFiles(data), Release)

		if err != nil || got.Version != version {
			t.Errorf("version %q = %q, %v", version, got.Version, err)
		}
	}
	for _, version := range []string{
		"", "1", "1.2", "1.2-rc.1", "v1.2.3", " 1.2.3", "1.2.3 ", "01.2.3", "1.02.3",
		"1.2.03", "1.2.3-01", "1.2.3-rc..1", "1.2.3+", "1.2.3+build_1", "1.2.3.4",
	} {
		data := `{"id":"git","name":"Git","version":"` + version + `"}`

		if _, err := ReadManifest(manifestFiles(data), Release); err == nil || !strings.Contains(err.Error(), "version") {
			t.Errorf("version %q: expected version error, got %v", version, err)
		}
	}
}

// TestInvalidManifest 检查无效清单不会返回部分可用的扩展信息。
func TestInvalidManifest(t *testing.T) {
	for _, testCase := range []struct{ data, field string }{
		{`null`, ""}, {`[]`, ""}, {`{}`, "id"},
		{`{"ID":"git","name":"Git"}`, "id"},
		{`{"id":"","name":"Git"}`, "id"},
		{`{"id":42,"name":"Git"}`, "id"},
		{`{"id":"Git","name":"Git"}`, "id"},
		{`{"id":"git_ui","name":"Git"}`, "id"},
		{`{"id":"git.ui","name":"Git"}`, "id"},
		{`{"id":"git ","name":"Git"}`, "id"},
		{`{"id":"中文","name":"中文"}`, "id"},
		{`{"id":"../git","name":"Git"}`, "id"},
		{`{"id":"git"}`, "name"},
		{`{"id":"git","name":"  "}`, "name"},
		{`{"id":"git","name":false}`, "name"},
		{`{"id":"git","name":"Git"}`, "version"},
		{`{"id":"git","name":"Git","version":42}`, "version"},
		{`{"id":"git","name":"Git","version":"1.0.0","description":[]}`, "description"},
		{`{"id":"git","name":"Git","version":"1.0.0","repository":42}`, "repository"},
		{`{"id":"a","id":"b","name":"Git","version":"1.0.0"}`, "id"},
		{`{"id":"git","name":"Git","version":"1.0.0",}`, ""},
		{`{"id":"git","name":"Git","version":"1.0.0"/*comment*/}`, ""},
		{`{"id":"git","name":"Git","version":"1.0.0"}{}`, ""},
	} {
		got, err := ReadManifest(manifestFiles(testCase.data), Release)

		if got != (Manifest{}) || err == nil || !strings.Contains(err.Error(), "extension.json") || !strings.Contains(err.Error(), testCase.field) {
			t.Errorf("ReadManifest(%s) = %+v, %v, want error for %q", testCase.data, got, err, testCase.field)
		}
	}
}

// TestMissingManifest 不向子目录搜索清单，保留底层文件错误。
func TestMissingManifest(t *testing.T) {
	files := fstest.MapFS{"src/extension.json": {Data: []byte(`{"id":"git","name":"Git"}`)}}

	if _, err := ReadManifest(files, Development); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("ReadManifest = %v, want missing extension.json", err)
	}
}

// manifestFiles 创建只有根目录清单的扩展，不依赖 Lua 或入口脚本。
func manifestFiles(data string) fstest.MapFS {
	return fstest.MapFS{"extension.json": {Data: []byte(data)}}
}
