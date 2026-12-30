package extension

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/textend-dev/editor/internal/language"
)

const (
	languageImport     = `import { defineLanguage } from "@textend/core";`
	serverImport       = `import { defineLanguageServer } from "@textend/core";`
	registerJavaScript = `defineLanguage({ id: "javascript", name: "JavaScript", src: import.meta.resolve("./languages/javascript.json"), files: ["*.js", "Jakefile"] });`
	registerJSX        = `defineLanguage({ id: "javascriptreact", name: "JSX", src: import.meta.resolve("./languages/javascript.json"), files: ["*.jsx"] });`
	registerLinter     = `defineLanguageServer({ languages: ["javascript"] });`
)

// writeModes 写入扩展入口和多个模式可共用的语法规则。
func writeModes(t *testing.T, directory, script string) {
	t.Helper()

	if err := os.Mkdir(filepath.Join(directory, "languages"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, directory, "languages/javascript.json", `{"lineComments":["//"]}`)
	writeFile(t, directory, "main.ts", languageImport+script)
}

// TestDuplicateLanguage 同包内重复使用模式 ID 时，之前注册的译文、主题和模式都不能生效。
func TestDuplicateLanguage(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	source := extensionDir(t, "typescript", "")
	writeLanguagePack(t, source, registerChinese)
	writeFile(t, source, "night.json", "{}")
	duplicate := strings.Replace(registerJSX, "javascriptreact", "javascript", 1)
	writeModes(t, source, localeImport+themeImport+registerChinese+mirage+registerJavaScript+duplicate)
	name, err := loader.Add(t.Context(), source, Development)

	if err != nil {
		t.Fatal(err)
	}
	if err := loader.Enable(t.Context(), name); err == nil || !strings.Contains(err.Error(), `language "javascript" is already registered`) {
		t.Fatalf("未报告重复的语言模式：%v", err)
	}
	failed := checkStatus(t, loader, name, Development, false, true)

	if failed.DisplayLanguages() != nil || len(failed.Themes()) != 0 || len(failed.Languages()) != 0 {
		t.Fatal("启用失败后仍有已发布的资源")
	}
}

// TestLanguageReload 共用规则的模式各自保留名称和文件匹配，重载只发布本次成功注册的模式。
func TestLanguageReload(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	source := extensionDir(t, "typescript", "")
	writeModes(t, source, registerJavaScript+registerJSX)
	name := addSource(t, loader, source, Development)
	original := checkStatus(t, loader, name, Development, true, false).Languages()

	if len(original) != 2 || original[0].ID != "javascript" || original[0].Language.Name != "JavaScript" ||
		original[1].ID != "javascriptreact" || original[1].Language.Name != "JSX" ||
		!slices.Equal(original[0].Files, []string{"*.js", "Jakefile"}) || !slices.Equal(original[1].Files, []string{"*.jsx"}) {
		t.Fatalf("共用规则的模式未独立注册：%+v", original)
	}
	writeFile(t, source, "main.ts", languageImport+registerJavaScript)
	writeFile(t, source, "languages/javascript.json", `{"lineComments":["#"]}`)

	if err := loader.Reload(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	current := checkStatus(t, loader, name, Development, true, false).Languages()

	if len(current) != 1 || current[0].ID != "javascript" || current[0].Language.LineComment != "#" || original[0].Language.LineComment != "//" {
		t.Fatalf("重载未移除 JSX、未刷新规则或改动了旧快照：%+v", current)
	}
	writeFile(t, source, "main.ts", languageImport+registerJavaScript+strings.Replace(registerJSX, "javascript.json", "jsx.json", 1))
	writeFile(t, source, "languages/jsx.json", "{")

	if err := loader.Reload(t.Context(), name); err == nil || !strings.Contains(err.Error(), "jsx.json") {
		t.Fatalf("第二次注册失败时未指出规则文件：%v", err)
	}
	if failed := checkStatus(t, loader, name, Development, true, true); len(failed.Languages()) != 0 {
		t.Fatal("重载失败后仍有旧模式或本次已注册的 JavaScript")
	}
	writeFile(t, source, "languages/jsx.json", `{"extends":"./javascript.json"}`)

	if err := loader.Reload(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	recovered := checkStatus(t, loader, name, Development, true, false).Languages()

	if len(recovered) != 2 || recovered[1].Language.LineComment != "#" {
		t.Fatalf("修复后未重新加载继承的规则：%+v", recovered)
	}
}

// TestLanguageStartup 启动后以新入口为准，语言模式与服务器变化不应改写启动索引。
func TestLanguageStartup(t *testing.T) {
	directory := t.TempDir()
	loader := openPackages(t, directory)
	source := extensionDir(t, "typescript", "")
	writeModes(t, source, serverImport+registerJavaScript+registerLinter)
	name := addSource(t, loader, source, Development)
	loader.Close()
	path := filepath.Join(directory, indexFile)
	before, err := os.Stat(path)

	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, source, "main.ts", languageImport+serverImport+registerJavaScript+registerJSX+registerLinter)
	loader = openPackages(t, directory)
	restored, ok := loader.Status(name)

	if !ok || !restored.IsEnabled || restored.IsActive || len(restored.Languages()) != 0 || restored.Server() != nil {
		t.Fatal("启动时只应恢复启用选择，模式和服务器须等入口执行")
	}
	if err := loader.LoadEnabled(t.Context()); err != nil {
		t.Fatal(err)
	}
	if active := checkStatus(t, loader, name, Development, true, false); len(active.Languages()) != 2 || active.Server() == nil {
		t.Fatal("启动后未重新注册语言模式和服务器")
	}
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Fatal("重新注册语言模式时改写了启动索引")
	}
	if err := loader.Disable(name); err != nil {
		t.Fatal(err)
	}
	if disabled := checkStatus(t, loader, name, Development, false, false); len(disabled.Languages()) != 0 || disabled.Server() != nil {
		t.Fatal("禁用后仍有语言模式或服务器")
	}
}

// TestLanguageServerRegistration 多个扩展可以服务同一模式，同一注册也能关联多个模式。
func TestLanguageServerRegistration(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	source := extensionDir(t, "typescript", "")
	const registerServer = `defineLanguageServer({
		languages: ["javascript", "javascriptreact"],
		rootMarkers: [["pnpm-lock.yaml", "bun.lock"], "package.json", ".git"],
	});`
	writeModes(t, source, serverImport+registerServer+registerJavaScript+registerJSX)
	name := addSource(t, loader, source, Development)
	server := checkStatus(t, loader, name, Development, true, false).Server()

	if server == nil || !slices.Equal(server.Languages, []string{"javascript", "javascriptreact"}) ||
		!slices.EqualFunc(server.RootMarkers, [][]string{{"pnpm-lock.yaml", "bun.lock"}, {"package.json"}, {".git"}}, slices.Equal[[]string]) {
		t.Fatalf("模式或根目录优先级错误：%+v", server)
	}
	other := extensionDir(t, "linter", "")
	writeFile(t, other, "main.ts", serverImport+registerLinter)
	otherName := addSource(t, loader, other, Development)
	linter := checkStatus(t, loader, otherName, Development, true, false).Server()

	if linter == nil || !slices.Equal(linter.Languages, []string{"javascript"}) || len(linter.RootMarkers) != 0 {
		t.Fatalf("独立注册的语言服务器参数错误：%+v", linter)
	}
	writeFile(t, source, "main.ts", serverImport+registerServer)

	if err := loader.Reload(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	active := checkStatus(t, loader, name, Development, true, false)

	if active.Server() == nil || active.Server() == server || len(active.Languages()) != 0 {
		t.Fatal("重载后应只保留新的服务器注册")
	}
	if checkStatus(t, loader, otherName, Development, true, false).Server() != linter {
		t.Fatal("重载时改变了另一扩展的服务器注册")
	}
}

// TestInvalidLanguageServer 注册参数有误时不能发布同一入口中已注册的资源。
func TestInvalidLanguageServer(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	source := extensionDir(t, "typescript", "")
	writeModes(t, source, registerJavaScript)
	name, err := loader.Add(t.Context(), source, Development)

	if err != nil {
		t.Fatal(err)
	}

	for _, properties := range []string{
		`languages: []`,
		`languages: "javascript"`,
		`languages: ["javascript", " "]`,
		`rootMarkers: ".git"`,
		`rootMarkers: [[]]`,
		`rootMarkers: [".git", "../package.json"]`,
		`rootMarkers: [[".git", 1]]`,
	} {
		script := languageImport + serverImport + registerJavaScript +
			`defineLanguageServer({ languages: ["javascript"], ...{ ` + properties + ` } });`
		writeFile(t, source, "main.ts", script)

		if err := loader.Enable(t.Context(), name); err == nil || !strings.Contains(err.Error(), "defineLanguageServer") {
			t.Fatalf("未报告无效的服务器参数 %s：%v", properties, err)
		}
		if failed := checkStatus(t, loader, name, Development, false, true); len(failed.Languages()) != 0 || failed.Server() != nil {
			t.Fatalf("注册失败后仍有语言资源：%s", properties)
		}
	}
	writeFile(t, source, "main.ts", languageImport+serverImport+registerJavaScript+registerLinter+
		`defineLanguageServer({ languages: ["javascriptreact"] });`)

	if err := loader.Enable(t.Context(), name); err == nil || !strings.Contains(err.Error(), "defineLanguageServer may only be called once") {
		t.Fatalf("未拒绝同一扩展的第二个服务器：%v", err)
	}
	if failed := checkStatus(t, loader, name, Development, false, true); len(failed.Languages()) != 0 || failed.Server() != nil {
		t.Fatal("重复注册服务器后仍有语言资源")
	}
}

// TestLanguageOwnership 不同扩展可以注册相同的模式，来源切换和卸载只清理所属实例。
func TestLanguageOwnership(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	other := extensionDir(t, "javascript", "")
	writeModes(t, other, registerJavaScript)
	otherName := addSource(t, loader, other, Development)
	before := checkStatus(t, loader, otherName, Development, true, false)
	release := releaseDir(t, loader.directory, "typescript")
	writeModes(t, release, registerJavaScript)
	name := addSource(t, loader, release, Release)
	development := extensionDir(t, "typescript", "")
	writeModes(t, development, registerJSX)
	addSource(t, loader, development, Development)
	selected := checkStatus(t, loader, name, Development, true, false).Languages()

	if len(selected) != 1 || selected[0].ID != "javascriptreact" {
		t.Fatalf("关联开发版后仍有正式版的模式：%+v", selected)
	}
	if err := loader.Unlink(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	selected = checkStatus(t, loader, name, Release, true, false).Languages()

	if len(selected) != 1 || selected[0].ID != "javascript" {
		t.Fatalf("解除关联后未恢复正式版的模式：%+v", selected)
	}
	if err := loader.Uninstall(name); err != nil {
		t.Fatal(err)
	}
	remaining := loader.Statuses()

	if len(remaining) != 1 || remaining[0] != before || len(remaining[0].Languages()) != 1 {
		t.Fatal("卸载后未保留另一扩展的同名模式")
	}
}

// TestJSONSchemaStore 用同一个文件名验证用户和目录中的重复关联都交给服务器处理。
func TestJSONSchemaStore(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	type update struct {
		server   *language.Server
		settings map[string]any
	}
	updates := make(chan update, 8)
	loader.OnServerConfig = func(server *language.Server, settings map[string]any) {
		updates <- update{server, settings}
	}
	settings := func(urls ...string) map[string]any {
		var schemas []any

		for _, url := range urls {
			schemas = append(schemas, map[string]any{"fileMatch": []any{"manifest.json"}, "url": url})
		}
		return map[string]any{"json": map[string]any{"schemas": schemas}, "http": map[string]any{"proxyStrictSSL": true}}
	}
	const name = "@textend/extension-json"
	save := func(value map[string]any) {
		loader.SetExtensionSettings(name, map[string]any{"enabled": true, "settings": value})
	}
	save(settings("a"))
	addSource(t, loader, "../../extensions/json", Development)
	status := checkStatus(t, loader, name, Development, true, false)

	if related := status.Selected().Related(); !slices.Equal(related, []string{"@textend/extension-language-json"}) {
		t.Fatalf("JSON 的配套扩展应只有语言模式，实际为 %v", related)
	}
	check := func(want map[string]any) {
		t.Helper()

		select {
		case got := <-updates:
			if got.server != status.Server() || !reflect.DeepEqual(got.settings, want) {
				t.Fatalf("服务器 %p 收到 %v，期望 %p 收到 %v", got.server, got.settings, status.Server(), want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("未收到 JSON 扩展的配置变更")
		}
	}
	dir := t.TempDir()
	writeFile(t, dir, "package.json", `{"name":"@textend/extension-schemastore","textend":{"id":"schemastore","name":"SchemaStore"}}`)
	writeFile(t, dir, "index.ts", `export const schemas = ["a", "b"].map(url => ({fileMatch: ["manifest.json"], url}));`)
	store := addSource(t, loader, dir, Development)
	check(settings("a", "a", "b"))
	save(settings("c"))
	check(settings("c", "a", "b"))
	writeFile(t, dir, "index.ts", `export const schemas = [{fileMatch: ["manifest.json"], url: "d"}];`)

	if err := loader.Reload(t.Context(), store); err != nil {
		t.Fatal(err)
	}
	check(settings("c", "d"))
	save(map[string]any{"json": map[string]any{"schemas": nil}})
	check(nil)
	save(settings("e"))
	check(settings("e", "d"))

	if err := loader.Disable(store); err != nil {
		t.Fatal(err)
	}
	check(nil)
}
