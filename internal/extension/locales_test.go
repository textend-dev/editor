package extension

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/i18n"
)

// TestPrivateCatalogs 私有译文与同包的界面语言和其他扩展隔离，禁用后仍可读取。
func TestPrivateCatalogs(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	before := i18n.Languages()
	read := func(id, translation string) *i18n.Catalog {
		t.Helper()
		directory := extensionDir(t, id, "")
		writeLanguagePack(t, directory, registerChinese)

		if catalog, err := ReadPrivateCatalog(os.DirFS(directory)); catalog != nil || err != nil {
			t.Fatalf("没有 i18n 目录时应跳过，得到 %v, %v", catalog, err)
		}
		if err := os.Mkdir(filepath.Join(directory, "i18n"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, directory, "i18n/en.json", `{"title":"Title","width":"Width"}`)
		writeFile(t, directory, "i18n/zh.json", translation)
		name := addSource(t, loader, directory, Development)
		active := checkStatus(t, loader, name, Development, true, false)

		if data, err := fs.ReadFile(active.DisplayLanguages(), "zh.json"); err != nil || string(data) != `{"title":"中文"}` {
			t.Fatalf("界面译文被私有译文覆盖 %s, %v", data, err)
		}
		if err := loader.Disable(name); err != nil {
			t.Fatal(err)
		}
		disabled := checkStatus(t, loader, name, Development, false, false)
		catalog, err := ReadPrivateCatalog(os.DirFS(disabled.Selected().Directory))

		if err != nil || catalog == nil {
			t.Fatalf("读取 %s 私有译文失败 %v", id, err)
		}
		// MyGo 首次使用时才读取译文，已取得的快照不能随源文件变化。
		writeFile(t, directory, "i18n/zh.json", "{}")
		return catalog
	}
	git := read("git", `{"title":"提交记录"}`)
	minimap := read("minimap", `{"title":"缩略图"}`)

	if git.Format("zh", "title", nil) != "提交记录" || minimap.Format("zh", "title", nil) != "缩略图" {
		t.Fatal("同名私有译文未按扩展隔离或未保留原快照")
	}
	if git.Format("zh", "width", nil) != "Width" || git.Format("zh", "unknown", nil) != "unknown" {
		t.Fatal("缺少译文时应依次回退到英文和键名")
	}
	if !slices.Equal(before, i18n.Languages()) {
		t.Fatal("私有译文改变了应用的语言列表")
	}
}

const (
	localeImport    = `import { defineLocale } from "@textend/core";`
	registerChinese = `defineLocale({ id: "zh", src: import.meta.resolve("./locales/zh.json") });`
	registerFrench  = `defineLocale({ id: "fr", src: import.meta.resolve("./locales/fr.json") });`
)

// writeLanguagePack 在已有的扩展目录中写入译文及实际注册入口。
func writeLanguagePack(t *testing.T, directory, script string) {
	t.Helper()

	if err := os.Mkdir(filepath.Join(directory, "locales"), 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, directory, "locales/zh.json", `{"title":"中文"}`)
	writeFile(t, directory, "locales/fr.json", `{"title":"Français"}`)
	writeFile(t, directory, "main.ts", localeImport+script)
}

// checkLanguageIndex 核对重启前持久化的语言标识和包内路径，避免只验证内存里的注册。
func checkLanguageIndex(t *testing.T, loader *Loader, packageName string, want map[string]string) {
	t.Helper()
	index, err := readIndex(filepath.Join(loader.directory, indexFile))

	if err != nil {
		t.Fatal(err)
	}
	if record, ok := index[packageName]; !ok || !maps.Equal(record.LocalePaths, want) {
		t.Fatalf("index[%q] = %+v, want locales %v", packageName, record, want)
	}
}

// TestDisplayLanguageRestore 启动只恢复所选语言。重载可替换同名译文，注册顺序变化不改写索引。
func TestDisplayLanguageRestore(t *testing.T) {
	directory := t.TempDir()
	source := extensionDir(t, "translations", "")
	writeLanguagePack(t, source, registerChinese+registerFrench)
	writeFile(t, source, "locales/de.json", "{")
	loader := openPackages(t, directory)
	name := addSource(t, loader, source, Development)
	checkLanguageIndex(t, loader, name, map[string]string{"fr": "locales/fr.json", "zh": "locales/zh.json"})
	loader.Close()

	writeFile(t, source, "locales/fr.json", "{")
	loader = openPackages(t, directory)
	status, _ := loader.Status(name)

	if status.IsActive || status.DisplayLanguages() != nil {
		t.Fatal("startup treated saved registrations as an active instance")
	}
	if files, err := status.ReadDisplayLanguage("de"); err != nil || files != nil {
		t.Fatalf("unregistered language = %v, %v", files, err)
	}
	if files, err := status.ReadDisplayLanguage("fr"); err == nil || files != nil {
		t.Fatalf("broken translation = %v, %v", files, err)
	}
	restored, err := status.ReadDisplayLanguage("zh")

	if err != nil || restored == nil {
		t.Fatalf("restore zh = %v, %v", restored, err)
	}
	if files, err := fs.Glob(restored, "*"); err != nil || !slices.Equal(files, []string{"zh.json"}) {
		t.Fatalf("startup files = %v, %v", files, err)
	}
	index := filepath.Join(directory, indexFile)
	before, err := os.Stat(index)

	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, source, "locales/fr.json", "{}")

	if err := loader.LoadEnabled(t.Context()); err != nil {
		t.Fatal(err)
	}
	active := checkStatus(t, loader, name, Development, true, false).DisplayLanguages()
	writeFile(t, source, "main.ts", localeImport+registerFrench+registerChinese)
	writeFile(t, source, "locales/zh.json", `{"title":"新译文"}`)

	if err := loader.Reload(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(index); err != nil || !os.SameFile(before, after) {
		t.Fatalf("unchanged tags rewrote index: %v", err)
	}
	current := checkStatus(t, loader, name, Development, true, false).DisplayLanguages()
	writeFile(t, source, "main.ts", localeImport+registerFrench)

	if err := loader.Reload(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	checkLanguageIndex(t, loader, name, map[string]string{"fr": "locales/fr.json"})
	loader.Close()

	for _, snapshot := range []fs.FS{restored, active} {
		if data, err := fs.ReadFile(snapshot, "zh.json"); err != nil || string(data) != `{"title":"中文"}` {
			t.Fatalf("delayed read = %s, %v", data, err)
		}
	}
	if data, err := fs.ReadFile(current, "zh.json"); err != nil || string(data) != `{"title":"新译文"}` {
		t.Fatalf("updated translation = %s, %v", data, err)
	}
}

// TestDisplayLanguagePath 子模块按自己的位置解析资源。只改路径也应在下次启动时读到新译文。
func TestDisplayLanguagePath(t *testing.T) {
	directory := t.TempDir()
	source := extensionDir(t, "translations", "")
	writeLanguagePack(t, source, registerChinese)
	loader := openPackages(t, directory)
	name := addSource(t, loader, source, Development)

	if err := os.MkdirAll(filepath.Join(source, "src", "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	const translation = `{"title":"中文新版"}`
	writeFile(t, source, "src/中文 翻译.json", translation)
	writeFile(t, source, "main.ts", `import "./src/sub/register.ts"`)
	writeFile(t, source, "src/sub/register.ts", localeImport+`
		const src = import.meta.resolve("../中文 翻译.json")
		if (src !== import.meta.resolve("../中文%20翻译.json") || !src.includes("%20")) {
			throw new Error("invalid URL encoding")
		}
		defineLocale({ id: "zh", src })
	`)

	if err := loader.Reload(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	checkLanguageIndex(t, loader, name, map[string]string{"zh": "src/中文 翻译.json"})
	loader.Close()
	writeFile(t, source, "main.ts", `throw new Error("not yet activated")`)
	loader = openPackages(t, directory)
	status, _ := loader.Status(name)
	restored, err := status.ReadDisplayLanguage("zh")

	if err != nil || restored == nil {
		t.Fatalf("restore zh = %v, %v", restored, err)
	}
	if data, err := fs.ReadFile(restored, "zh.json"); err != nil || string(data) != translation {
		t.Fatalf("restored translation = %s, %v", data, err)
	}
}

// TestDisplayLanguageSymlink 开发目录中的译文被替换为包外链接后，首屏恢复与入口注册均应拒绝读取。
func TestDisplayLanguageSymlink(t *testing.T) {
	directory := t.TempDir()
	source := extensionDir(t, "translations", "")
	writeLanguagePack(t, source, registerChinese)
	loader := openPackages(t, directory)
	name := addSource(t, loader, source, Development)
	loader.Close()
	original := filepath.Join(source, "locales", "zh.json")
	outside := filepath.Join(t.TempDir(), "zh.json")

	if err := os.Rename(original, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, original); err != nil {
		t.Skip(err)
	}
	loader = openPackages(t, directory)
	status, _ := loader.Status(name)

	if files, err := status.ReadDisplayLanguage("zh"); err == nil || files != nil {
		t.Fatalf("restored external file: %v, %v", files, err)
	}
	if err := loader.LoadEnabled(t.Context()); err == nil {
		t.Fatal("registered an external file")
	}
	checkLanguageIndex(t, loader, name, nil)
}

// TestDisplayLanguageSource 切换版本、重载失败和禁用时撤销失效的注册记录。
func TestDisplayLanguageSource(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	release := releaseDir(t, loader.directory, "translations")
	development := extensionDir(t, "translations", "")
	writeLanguagePack(t, release, registerChinese)
	writeLanguagePack(t, development, registerFrench)
	name := addSource(t, loader, release, Release)
	addSource(t, loader, development, Development)
	checkLanguageIndex(t, loader, name, map[string]string{"fr": "locales/fr.json"})

	if err := loader.Switch(t.Context(), name, Release); err != nil {
		t.Fatal(err)
	}
	checkLanguageIndex(t, loader, name, map[string]string{"zh": "locales/zh.json"})
	writeFile(t, release, "main.ts", localeImport+registerChinese+`throw new Error("failed after registration")`)

	if err := loader.Reload(t.Context(), name); err == nil || !strings.Contains(err.Error(), "failed after registration") {
		t.Fatalf("reload = %v", err)
	}
	if status := checkStatus(t, loader, name, Release, true, true); status.DisplayLanguages() != nil {
		t.Fatal("failed entry published translations")
	}
	checkLanguageIndex(t, loader, name, nil)

	if err := loader.Switch(t.Context(), name, Development); err != nil {
		t.Fatal(err)
	}
	checkLanguageIndex(t, loader, name, map[string]string{"fr": "locales/fr.json"})

	if err := loader.Disable(name); err != nil {
		t.Fatal(err)
	}
	if status := checkStatus(t, loader, name, Development, false, false); status.DisplayLanguages() != nil {
		t.Fatal("disabled pack still supplies translations")
	}
	checkLanguageIndex(t, loader, name, nil)
}

// TestDisplayLanguageRegistration 无效注册不能留下部分结果，也不能覆盖另一个实例的译文。
func TestDisplayLanguageRegistration(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	owner := extensionDir(t, "owner", "")
	writeLanguagePack(t, owner, registerChinese)
	name := addSource(t, loader, owner, Development)

	for id, script := range map[string]string{
		"duplicate": registerFrench + registerFrench,
		"conflict":  registerFrench + registerChinese,
		"invalid":   `defineLocale({ id: "../zh", src: import.meta.resolve("./zh.json") })`,
		"missing":   `defineLocale({ id: "de", src: import.meta.resolve("./missing.json") })`,
		"english":   `defineLocale({ id: "en", src: import.meta.resolve("./locales/en.json") })`,
		"number":    `defineLocale({ id: 42, src: import.meta.resolve("./zh.json") })`,
		"no-src":    `defineLocale({ id: "fr" })`,
		"raw":       `defineLocale({ id: "fr", src: "./locales/fr.json" })`,
		"other":     `defineLocale({ id: "fr", src: "textend://owner/locales/fr.json" })`,
		"outside":   `import.meta.resolve("../zh.json")`,
		"encoded":   `import.meta.resolve("./%2e%2e/zh.json")`,
		"remote":    `import.meta.resolve("https://example.com/fr.json")`,
	} {
		source := extensionDir(t, id, "")
		writeLanguagePack(t, source, script)
		writeFile(t, source, "locales/en.json", "{}")
		writeFile(t, source, "zh.json", "{}")
		candidate, err := loader.Add(t.Context(), source, Development)

		if err != nil {
			t.Fatal(err)
		}
		if err := loader.Enable(t.Context(), candidate); err == nil {
			t.Fatalf("%s registration succeeded", id)
		}
		if status := checkStatus(t, loader, candidate, Development, false, true); status.DisplayLanguages() != nil {
			t.Fatalf("%s published translations", id)
		}
		checkLanguageIndex(t, loader, candidate, nil)
	}
	checkStatus(t, loader, name, Development, true, false)
	checkLanguageIndex(t, loader, name, map[string]string{"zh": "locales/zh.json"})
}

// TestStartupRechecksManifest 启动不重复读取索引，但执行入口时必须核对当前目录里的清单。
func TestStartupRechecksManifest(t *testing.T) {
	directory := t.TempDir()
	development := extensionDir(t, "git", "")
	loader := openPackages(t, directory)
	packageName := addSource(t, loader, development, Development)

	if err := os.Mkdir(filepath.Join(development, "i18n"), 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, development, "i18n/zh.json", `{"label":"扩展设置"}`)
	loader.Close()
	loader = openPackages(t, directory)
	status, ok := loader.Status(packageName)

	if !ok || status.IsActive || status.HasLoadError || !status.IsEnabled || status.Development.Name != "git" {
		t.Fatalf("static record: %+v, %v", status, ok)
	}
	if languages, err := status.ReadDisplayLanguage("zh"); languages != nil || err != nil {
		t.Fatalf("private translation exposed: %v, %v", languages, err)
	}
	writeFile(t, directory, indexFile, "broken")
	writeFile(t, development, "package.json", `{"name":"textend-extension-other","textend":{"id":"other","name":"Other"},"exports":"./main.ts"}`)

	if err := loader.LoadEnabled(t.Context()); err == nil || !strings.Contains(err.Error(), `expected name "textend-extension-git"`) {
		t.Fatalf("changed manifest: %v", err)
	}
	checkStatus(t, loader, packageName, Development, true, true)
}
