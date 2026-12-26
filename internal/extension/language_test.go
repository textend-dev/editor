package extension

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	languageImport     = `import { defineLanguage } from "@textend/core";`
	serverImport       = `import { defineLanguageServer } from "@textend/core";`
	registerJavaScript = `defineLanguage({ id: "javascript", name: "JavaScript", src: import.meta.resolve("./languages/javascript.json"), files: ["*.js", "Jakefile"] });`
	registerJSX        = `defineLanguage({ id: "javascriptreact", name: "JSX", src: import.meta.resolve("./languages/javascript.json"), files: ["*.jsx"] });`
	registerLinter     = `defineLanguageServer({ languages: ["javascript"], section: "linter" });`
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

	if !ok || !restored.IsEnabled || restored.IsActive || len(restored.Languages()) != 0 || len(restored.Servers()) != 0 {
		t.Fatal("启动时只应恢复启用选择，模式和服务器须等入口执行")
	}
	if err := loader.LoadEnabled(t.Context()); err != nil {
		t.Fatal(err)
	}
	if active := checkStatus(t, loader, name, Development, true, false); len(active.Languages()) != 2 || len(active.Servers()) != 1 {
		t.Fatal("启动后未重新注册语言模式和服务器")
	}
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Fatal("重新注册语言模式时改写了启动索引")
	}
	if err := loader.Disable(name); err != nil {
		t.Fatal(err)
	}
	if disabled := checkStatus(t, loader, name, Development, false, false); len(disabled.Languages()) != 0 || len(disabled.Servers()) != 0 {
		t.Fatal("禁用后仍有语言模式或服务器")
	}
}

// TestLanguageServerRegistration 多个服务器可以服务同一模式，同一注册也能关联多个模式。
func TestLanguageServerRegistration(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	source := extensionDir(t, "typescript", "")
	const registerServer = `defineLanguageServer({
		languages: ["javascript", "javascriptreact"],
		section: "languageServer",
		rootMarkers: [["pnpm-lock.yaml", "bun.lock"], "package.json", ".git"],
		excludeFeatures: ["hover", "foldingRange"],
	});`
	writeModes(t, source, serverImport+registerServer+registerJavaScript+registerJSX+registerLinter)
	name := addSource(t, loader, source, Development)
	servers := checkStatus(t, loader, name, Development, true, false).Servers()

	if len(servers) != 2 || servers[0].Section != "languageServer" || servers[1].Section != "linter" {
		t.Fatalf("服务器注册顺序错误：%v", servers)
	}
	if !slices.Equal(servers[0].Languages, []string{"javascript", "javascriptreact"}) ||
		!slices.EqualFunc(servers[0].RootMarkers, [][]string{{"pnpm-lock.yaml", "bun.lock"}, {"package.json"}, {".git"}}, slices.Equal[[]string]) {
		t.Fatalf("模式或根目录优先级错误：%+v", servers[0])
	}
	if servers[0].Supports("hover") || servers[0].Supports("foldingRange") || !servers[0].Supports("diagnostics") ||
		!servers[1].Supports("hover") || len(servers[1].RootMarkers) != 0 {
		t.Fatalf("注册之间的功能排除或项目标记相互影响：%+v、%+v", servers[0], servers[1])
	}
	if !slices.Equal(checkStatus(t, loader, name, Development, true, false).Servers(), servers) {
		t.Fatal("同一实例的服务器引用发生变化")
	}
	if err := loader.Reload(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	current := checkStatus(t, loader, name, Development, true, false).Servers()

	if len(current) != 2 || servers[0] == current[0] || servers[1] == current[1] {
		t.Fatal("重载应创建新的服务器注册")
	}
	writeFile(t, source, "main.ts", languageImport+serverImport+registerJavaScript+registerLinter+registerServer)

	if err := loader.Reload(t.Context(), name); err == nil || !strings.Contains(err.Error(), "javascriptreact") {
		t.Fatalf("未报告本次入口缺失的模式：%v", err)
	}
	if failed := checkStatus(t, loader, name, Development, true, true); len(failed.Servers()) != 0 || len(failed.Languages()) != 0 {
		t.Fatal("重载失败后仍有语言模式或服务器")
	}
}

// TestInvalidLanguageServer 注册参数有误时不能发布同一入口中已注册的资源。
func TestInvalidLanguageServer(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	other := extensionDir(t, "javascript", "")
	writeModes(t, other, registerJSX)
	addSource(t, loader, other, Development)
	source := extensionDir(t, "typescript", "")
	writeModes(t, source, registerJavaScript)
	name, err := loader.Add(t.Context(), source, Development)

	if err != nil {
		t.Fatal(err)
	}

	for _, properties := range []string{
		`languages: []`,
		`languages: "javascript"`,
		`languages: ["javascriptreact"]`,
		`section: " "`,
		`section: 1`,
		`rootMarkers: ".git"`,
		`rootMarkers: [[]]`,
		`rootMarkers: [".git", "../package.json"]`,
		`rootMarkers: [[".git", 1]]`,
		`excludeFeatures: "hover"`,
		`excludeFeatures: ["unknown"]`,
	} {
		script := languageImport + serverImport + registerJavaScript + registerLinter +
			`defineLanguageServer({ languages: ["javascript"], section: "server", ...{ ` + properties + ` } });`
		writeFile(t, source, "main.ts", script)

		if err := loader.Enable(t.Context(), name); err == nil || !strings.Contains(err.Error(), "defineLanguageServer") {
			t.Fatalf("未报告无效的服务器参数 %s：%v", properties, err)
		}
		if failed := checkStatus(t, loader, name, Development, false, true); len(failed.Languages()) != 0 || len(failed.Servers()) != 0 {
			t.Fatalf("注册失败后仍有语言资源：%s", properties)
		}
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
