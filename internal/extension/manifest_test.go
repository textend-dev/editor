package extension

import (
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// TestReleaseVersion 验证完整 SemVer，拒绝 Go 版本简写、标签前缀和非法后缀。
func TestReleaseVersion(t *testing.T) {
	for _, version := range []string{"0.0.0", "1.10.23", "1.2.3-alpha.0", "1.2.3+001", "1.2.3-01a+git.9"} {
		data := `{"name":"textend-extension-7zip","exports":"./index.ts","textend":{"id":"7zip","name":"7-Zip"},"version":"` + version + `"}`
		got, err := ParseManifest([]byte(data), Release)

		if err != nil || got.Version != version {
			t.Errorf("version %q = %q, %v", version, got.Version, err)
		}
	}
	for _, version := range []string{
		"", "1", "1.2", "1.2-rc.1", "v1.2.3", " 1.2.3", "1.2.3 ", "01.2.3", "1.02.3",
		"1.2.03", "1.2.3-01", "1.2.3-rc..1", "1.2.3+", "1.2.3+build_1", "1.2.3.4",
	} {
		data := `{"name":"textend-extension-test","exports":"./index.ts","textend":{"id":"git","name":"Git"},"version":"` + version + `"}`

		if _, err := ParseManifest([]byte(data), Release); err == nil || !strings.Contains(err.Error(), "version") {
			t.Errorf("version %q: expected version error, got %v", version, err)
		}
	}
}

// TestPackageManifest 市场只提供清单。验证包名、扩展 ID 和显示名称彼此独立。
func TestPackageManifest(t *testing.T) {
	data := []byte(`{
		"name": "@textend/extension-language-typescript",
		"textend": {"id":"ts", "name":"TypeScript 支持"},
		"version": "1.2.3-rc.1+build.007",
		"description": "TypeScript and TSX.",
		"repository": {"type":"git","url":"https://github.com/textend-dev/extension-language-typescript"},
		"exports": {".":"./src/index.ts", "./view":"./src/view.tsx"},
		"main": "./ignored.js",
		"keywords": ["textend-extension"]
	}`)
	want := Manifest{
		PackageName: "@textend/extension-language-typescript", ID: "ts", Name: "TypeScript 支持",
		Version: "1.2.3-rc.1+build.007", Description: "TypeScript and TSX.",
		Repository: "https://github.com/textend-dev/extension-language-typescript",
		Entry:      "src/index.ts",
	}

	if got, err := ParseManifest(data, Release); err != nil || got != want {
		t.Fatalf("ParseManifest = %+v, %v, want %+v", got, err, want)
	}
}

func TestManifestDuplicateKeys(t *testing.T) {
	data := []byte(`{
		"name":42,"name":"textend-extension-git",
		"version":"0.1.0","version":"0.2.0",
		"textend":{"id":"old","\u0069d":"git","name":"Git"},
		"exports":"./old.ts","exports":{".":"./unused.ts",".":"./src/index.ts"},
		"peerDependencies":{"textend-extension-old":"*"},"peerDependencies":{},
		"peerDependenciesMeta":{"textend-extension-old":{"optional":true}}
	}`)

	for _, source := range []Source{Release, Development} {
		got, err := ParseManifest(data, source)
		want := Manifest{PackageName: "textend-extension-git", ID: "git", Name: "Git", Entry: "src/index.ts"}

		if source == Release {
			want.Version = "0.2.0"
		}
		if err != nil || got != want {
			t.Errorf("%s: got %+v, %v, want %+v", source, got, err, want)
		}
	}
}

func TestRelatedExtensions(t *testing.T) {
	data := []byte(`{
		"name":"@textend/extension-emmet",
		"textend":{"id":"emmet","name":"Emmet"},
		"version":"0.1.0",
		"peerDependencies":{
			"textend-extension-language-html":"*",
			"@textend/extension-language-css":"^0.1.0",
			"@textend/extension-emmet":"*",
			"@textend/extension-invalid/path":"*",
			"textend-extension-empty":" ",
			"textend-extension-required":"*",
			"textend-extension-unmarked":"*",
			"typescript":"^7.0.0"
		},
		"peerDependenciesMeta":{
			"textend-extension-language-html":{"optional":true},
			"@textend/extension-language-css":{"optional":true},
			"@textend/extension-emmet":{"optional":true},
			"@textend/extension-invalid/path":{"optional":true},
			"textend-extension-empty":{"optional":true},
			"textend-extension-required":{"optional":false},
			"textend-extension-missing":{"optional":true},
			"typescript":{"optional":true}
		}
	}`)
	want := []string{"@textend/extension-language-css", "textend-extension-language-html"}

	for _, source := range []Source{Release, Development} {
		manifest, err := ParseManifest(data, source)

		if err != nil || !slices.Equal(manifest.Related(), want) {
			t.Errorf("%s: related = %v, %v, want %v", source, manifest.Related(), err, want)
		}
	}
}

// TestRepositoryURL 两个列表只使用可在浏览器打开的仓库地址，无效链接不影响加载。
func TestRepositoryURL(t *testing.T) {
	const base = `{"name":"textend-extension-git","textend":{"id":"git","name":"Git"},"repository":`

	for _, test := range []struct{ repository, want string }{
		{`{"type":"git","url":"git+https://github.com/textend-dev/editor.git","directory":"packages/core"}`, "https://github.com/textend-dev/editor"},
		{`"git+http://example.org:8080/org/repo"`, "http://example.org:8080/org/repo"},
		{`"git+https://example.org/a%2Fb.git?q=.git#readme"`, "https://example.org/a%2Fb?q=.git#readme"},
		{`"https://example.org/repo.git"`, "https://example.org/repo.git"},
		{`{"url":"http://example.org/repo"}`, "http://example.org/repo"},
		{`"git+ssh://git@example.org/org/repo.git"`, ""},
		{`"file:///tmp/repo"`, ""},
		{`"git+https:///repo.git"`, ""},
		{`"https://%zz"`, ""},
		{`{"url":42}`, ""},
		{`null`, ""},
	} {
		got, err := ParseManifest([]byte(base+test.repository+"}"), Development)

		if err != nil || got.Repository != test.want {
			t.Errorf("repository %s = %q, %v, want %q", test.repository, got.Repository, err, test.want)
		}
	}
}

// TestPackageSource 开发目录可省略版本或保留任意开发值，正式版必须有合法版本。
func TestPackageSource(t *testing.T) {
	const base = `{"name":"textend-extension-preview","textend":{"id":"markdown","name":"预览"},"repository":"https://example.org/preview","main":"./ignored.ts"`
	want := Manifest{PackageName: "textend-extension-preview", ID: "markdown", Name: "预览", Entry: "index.ts", Repository: "https://example.org/preview"}

	for _, version := range []string{"", `,"version":42`, `,"version":"1.2"`, `,"version":"v1.0.0"`, `,"version":"1.0.0"`} {
		data := []byte(base + version + "}")

		if got, err := ParseManifest(data, Development); err != nil || got != want {
			t.Errorf("development %s: %+v, %v", data, got, err)
		}
		got, err := ParseManifest(data, Release)

		if version == `,"version":"1.0.0"` {
			if err != nil || got.Version != "1.0.0" || got.Entry != want.Entry {
				t.Errorf("release %s: %+v, %v", data, got, err)
			}
		} else if err == nil || got != (Manifest{}) || !strings.Contains(err.Error(), "version") {
			t.Errorf("release %s: %+v, %v, want version error", data, got, err)
		}
	}

	if _, err := ParseManifest([]byte(base+"}"), ""); err == nil {
		t.Fatal("accepted unknown source")
	}
}

// TestInvalidPackageManifest 重复键只校验最后的值，不从前一个对象补齐字段。
func TestInvalidPackageManifest(t *testing.T) {
	const valid = `{"name":"@textend/extension-git","textend":{"id":"git","name":"Git"},"exports":"./index.ts"}`

	for _, edit := range []struct{ from, to string }{
		{"@textend/extension-git", ""},
		{"@textend/extension-git", "@textend/git"},
		{"@textend/extension-git", "textend-extension-"},
		{"@textend/extension-git", "textend-extension-../outside"},
		{"@textend/extension-git", "@textend/extension-Git"},
		{"@textend/extension-git", "textend-extension-" + strings.Repeat("x", 215-len("textend-extension-"))},
		{`"textend"`, `"other"`},
		{`"id"`, `"ID"`},
		{`"git"`, `"git_ui"`},
		{`"git"`, `"Git"`},
		{`"git"`, `"git.ui"`},
		{`"git"`, `"git "`},
		{`"git"`, `"中文"`},
		{`"git"`, `"../git"`},
		{`"git"`, `""`},
		{`"git"`, `42`},
		{`"git"`, `"git","id":42`},
		{valid, valid + "{}"},
		{valid, valid[:len(valid)-1] + ",}"},
		{valid, "null"},
		{`"Git"`, `"  "`},
		{`"Git"`, `false`},
		{`"textend":{"id":"git","name":"Git"}`, `"textend":{"id":"git"},"textend":{"name":"Git"}`},
		{`"./index.ts"`, `"./index.ts","exports":null`},
		{`"exports"`, `"description":[],"exports"`},
		{`"exports"`, `"peerDependencies":{"other":false},"exports"`},
		{`"exports"`, `"peerDependenciesMeta":{"other":{"optional":"true"}},"exports"`},
		{`"exports"`, `/* comment */"exports"`},
	} {
		data := strings.Replace(valid, edit.from, edit.to, 1)

		if got, err := ParseManifest([]byte(data), Development); err == nil || got != (Manifest{}) || !strings.Contains(err.Error(), "package.json") {
			t.Errorf("ParseManifest(%s) = %+v, %v, want package.json error", data, got, err)
		}
	}
}

// TestInvalidExports 市场解析没有本地文件可查，直接拒绝无效的导出声明。
func TestInvalidExports(t *testing.T) {
	const base = `{"name":"textend-extension-test","textend":{"id":"demo","name":"示例"},"version":"1.0.0","main":"./main.ts"`

	for _, field := range []string{
		`,"exports":null`, `,"exports":[]`, `,"exports":{"./util":"./util.ts"}`, `,"exports":{".":false}`,
		`,"exports":"./entry.tsx"`, `,"exports":{".":"./index.tsx"}`, `,"exports":"./view.ts%78"`,
		`,"exports":"src/index.ts"`, `,"exports":"/main.ts"`, `,"exports":"./src/../main.ts"`,
		`,"exports":"./%2e%2e/main.ts"`, `,"exports":"./src%2fmain.ts"`, `,"exports":"./src\\index.ts"`,
		`,"exports":"./node%5fmodules/pkg/index.ts"`, `,"exports":"./index.js"`, `,"exports":"./src/index"`,
	} {
		data := []byte(base + field + "}")

		if got, err := ParseManifest(data, Release); err == nil || got != (Manifest{}) || !strings.Contains(err.Error(), "exports") {
			t.Errorf("ParseManifest(%s) = %+v, %v, want exports error", data, got, err)
		}
	}
}

// TestPackageEntry 省略 exports 时只查根目录的 index.ts，声明后只检查指定文件。
func TestPackageEntry(t *testing.T) {
	const base = `{"name":"textend-extension-test","textend":{"id":"demo","name":"示例"},"main":"./main.ts"`
	files := fstest.MapFS{
		"main.ts":         {},
		"src/my entry.ts": {Data: []byte(`throw new Error("should not run")`)},
		"folder.ts":       {Mode: fs.ModeDir},
		"link.ts":         {Mode: fs.ModeSymlink, Data: []byte("main.ts")},
	}

	if _, err := ReadManifest(files, Development); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing package.json: %v", err)
	}
	files["package.json"] = &fstest.MapFile{Data: []byte(base + "}")}

	manifest, err := ReadManifest(files, Development)

	if err != nil || manifest.Entry != "index.ts" {
		t.Fatalf("default entry: %+v, %v", manifest, err)
	}
	if err := manifest.checkEntry(files); !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), "index.ts") {
		t.Fatalf("missing default entry: %v", err)
	}
	files["index.ts"] = &fstest.MapFile{}

	if err := manifest.checkEntry(files); err != nil {
		t.Fatal(err)
	}
	const explicit = base + `,"exports":`

	for _, exports := range []string{`"./src/my entry.ts"`, `{".":"./src/my%20entry.ts"}`} {
		files["package.json"] = &fstest.MapFile{Data: []byte(explicit + exports + "}")}

		if manifest, err := ReadManifest(files, Development); err != nil || manifest.Entry != "src/my entry.ts" {
			t.Errorf("exports %s: %+v, %v", exports, manifest, err)
		}
	}

	for _, exports := range []string{`null`, `"./view.tsx"`} {
		data := []byte(explicit + exports + "}")
		files["package.json"] = &fstest.MapFile{Data: data}

		if got, err := ReadManifest(files, Development); err == nil || got != (Manifest{}) || !strings.Contains(err.Error(), "package.json") {
			t.Errorf("exports %s: %+v, %v, want entry error", exports, got, err)
		}
	}
	for _, entry := range []string{"missing.ts", "folder.ts", "link.ts"} {
		manifest := Manifest{Entry: entry}

		if err := manifest.checkEntry(files); err == nil || !strings.Contains(err.Error(), entry) {
			t.Errorf("checkEntry(%q) = %v, want entry error", entry, err)
		}
	}
}
