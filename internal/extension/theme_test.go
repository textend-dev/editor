package extension

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/textend-dev/editor/internal/theme"
)

const (
	themeImport = `import { defineTheme } from "@textend/core";`
	mirage      = `defineTheme({id:"ayu-mirage", name:"Ayu Mirage", appearance:"dark", src:import.meta.resolve("./night.json")});`
	morning     = `defineTheme({id:"ayu-light", name:"Ayu Light", appearance:"light", src:import.meta.resolve("./day.json")});`
)

// TestThemeRestore 只读取选中的首屏资源，后台执行成功前不发布候选或占用 ID。
func TestThemeRestore(t *testing.T) {
	directory := t.TempDir()
	source := extensionDir(t, "ayu", "")
	writeFile(t, source, "main.ts", themeImport+mirage+morning)
	writeFile(t, source, "night.json", `{"ui":{"background":"#123"}}`)
	writeFile(t, source, "day.json", "{}")
	loader := openPackages(t, directory)
	name := addSource(t, loader, source, Development)
	active := checkStatus(t, loader, name, Development, true, false)
	original := active.Themes()

	if len(original) != 2 || original[0].ID != "ayu-mirage" || original[1].ID != "ayu-light" {
		t.Fatalf("主题顺序与注册顺序不同：%+v", original)
	}
	path := filepath.Join(directory, indexFile)
	before, err := os.Stat(path)

	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, source, "night.json", `{"ui":{"background":"#456"}}`)

	if err := loader.Reload(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	current := checkStatus(t, loader, name, Development, true, false)

	if original[0].UI.Background != style.Hex("#123") || current.Themes()[0].UI.Background != style.Hex("#456") {
		t.Fatal("重载未刷新同一 ID 的颜色或修改了原快照")
	}
	if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
		t.Fatal("只修改颜色不应重写索引")
	}
	loader.Close()

	writeFile(t, source, "night.json", `{"ui":{"background":"#789"}}`)
	writeFile(t, source, "day.json", "{")
	loader = openPackages(t, directory)
	restored, _ := loader.Status(name)
	variant, err := restored.ReadTheme("ayu-mirage")

	if err != nil || variant.Name != "Ayu Mirage" || variant.UI.Background != style.Hex("#789") || restored.IsActive || len(restored.Themes()) != 0 {
		t.Fatalf("恢复选中的主题失败或提前发布注册：%+v, %v", variant, err)
	}
	if _, err := restored.ReadTheme("ayu-light"); err == nil {
		t.Fatal("所选配色文件损坏应报告读取失败")
	}
	if err := loader.LoadEnabled(t.Context()); err == nil {
		t.Fatal("入口第二个变体无效时不应加载成功")
	}
	failed := checkStatus(t, loader, name, Development, true, true)
	index, err := readIndex(path)

	if err != nil || len(failed.Themes()) != 0 || len(index[name].Themes) != 0 {
		t.Fatalf("加载失败后保留了部分变体：%+v, %v", index, err)
	}
}

// TestThemeSource 只持久化所选来源这次实际注册的变体，禁用、切换和卸载清理旧记录。
func TestThemeSource(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	release := releaseDir(t, loader.directory, "ayu")
	writeFile(t, release, "main.ts", themeImport+mirage)
	writeFile(t, release, "night.json", "{}")
	name := addSource(t, loader, release, Release)
	development := extensionDir(t, "ayu", "")
	writeFile(t, development, "main.ts", themeImport+morning+mirage)
	writeFile(t, development, "day.json", "{}")
	writeFile(t, development, "night.json", "{}")
	addSource(t, loader, development, Development)
	day := theme.Definition{ID: "ayu-light", Name: "Ayu Light", Appearance: "light", Path: "day.json"}
	night := theme.Definition{ID: "ayu-mirage", Name: "Ayu Mirage", Appearance: "dark", Path: "night.json"}
	check := func(want ...theme.Definition) {
		t.Helper()
		index, err := readIndex(filepath.Join(loader.directory, indexFile))
		status, exists := loader.Status(name)
		record, saved := index[name]

		if err != nil || exists != saved || !slices.Equal(record.Themes, want) || len(status.Themes()) != len(want) {
			t.Fatalf("注册与索引不一致：%+v, %v", index, err)
		}
	}
	check(day, night)
	writeFile(t, development, "main.ts", themeImport+morning)

	if err := loader.Reload(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	check(day)

	if err := loader.Switch(t.Context(), name, Release); err != nil {
		t.Fatal(err)
	}
	check(night)

	if err := loader.Disable(name); err != nil {
		t.Fatal(err)
	}
	check()

	if err := loader.Enable(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	check(night)

	if err := loader.Uninstall(name); err != nil {
		t.Fatal(err)
	}
	check()
}

// TestThemeConflicts 同一次加载或跨扩展的变体冲突不能覆盖原主题，也不能泄露其他注册。
func TestThemeConflicts(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	source := extensionDir(t, "ayu", "")
	writeFile(t, source, "main.ts", themeImport+mirage)
	writeFile(t, source, "night.json", "{}")
	first := addSource(t, loader, source, Development)
	other := extensionDir(t, "colors", "")
	writeLanguagePack(t, other, "")
	writeFile(t, other, "night.json", "{}")
	writeFile(t, other, "day.json", "{}")
	name, err := loader.Add(t.Context(), other, Development)

	if err != nil {
		t.Fatal(err)
	}

	for _, script := range []string{morning + morning, morning + mirage, strings.Replace(mirage, "ayu-mirage", "light", 1)} {
		writeFile(t, other, "main.ts", themeImport+localeImport+registerChinese+script)

		if err := loader.Enable(t.Context(), name); err == nil {
			t.Fatalf("允许重复或保留的主题 ID：%s", script)
		}
		failed := checkStatus(t, loader, name, Development, false, true)

		if len(failed.Themes()) != 0 || failed.DisplayLanguages() != nil {
			t.Fatal("失败的入口发布了部分注册")
		}
	}
	if err := loader.Disable(first); err != nil {
		t.Fatal(err)
	}
	writeFile(t, other, "main.ts", themeImport+localeImport+registerChinese+mirage)

	if err := loader.Enable(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	status := checkStatus(t, loader, name, Development, true, false)

	if len(status.Themes()) != 1 || status.DisplayLanguages() == nil {
		t.Fatal("停用后未释放主题 ID 或未同时注册界面语言与主题")
	}
}
