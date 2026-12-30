package extension

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// LoadEnabled 在测试线程按收到的顺序提交所有入口，收集各自的错误。
func (loader *Loader) LoadEnabled(ctx context.Context) error {
	results := make(chan *Activation, len(loader.entries))
	n := loader.StartEnabled(ctx, func(task *Activation) { results <- task })
	var err error
	for range n {
		_, loadErr := (<-results).Commit()
		err = errors.Join(err, loadErr)
	}
	return errors.Join(err, ctx.Err())
}

// openTestLoader 每次都从磁盘恢复，避免复用上一次加载器的内存记录。
func openTestLoader(t *testing.T, directory string) *Loader {
	t.Helper()
	loader := openPackages(t, directory)
	loader.run = startEntry

	if err := loader.LoadEnabled(t.Context()); err != nil {
		t.Fatal(err)
	}
	return loader
}

// releaseDir 将测试用正式版放入安装目录下以完整包名命名的子目录。
func releaseDir(t *testing.T, directory, id string) string {
	t.Helper()
	path := filepath.Join(directory, "textend-extension-"+id)

	if err := os.Rename(extensionDir(t, id, "1.0.0"), path); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestMissingDirectory 缺少安装或源码目录时，不得隐式使用当前工作目录。
func TestMissingDirectory(t *testing.T) {
	source := extensionDir(t, "git", "")
	t.Chdir(source)

	if _, err := Open(""); err == nil {
		t.Fatal("Open accepted an empty installation directory")
	}
	var unopened Loader

	if packageName, err := unopened.Add(t.Context(), source, Development); packageName != "" || err == nil {
		t.Fatalf("Add on unopened loader = %q, %v", packageName, err)
	}
	loader := openTestLoader(t, t.TempDir())

	if packageName, err := loader.Add(t.Context(), "", Development); packageName != "" || err == nil {
		t.Fatalf("Add with empty source directory = %q, %v", packageName, err)
	}
}

// TestMissingIndex 启动时不创建缺失的扩展目录，也不自动启用未登记的正式版。
func TestMissingIndex(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "extensions")
	openTestLoader(t, directory).Close()

	if _, err := os.Stat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("empty startup created the extensions directory: %v", err)
	}
	if err := os.Mkdir(directory, 0700); err != nil {
		t.Fatal(err)
	}
	releaseDir(t, directory, "git")

	if err := os.Mkdir(filepath.Join(directory, "tmp"), 0700); err != nil {
		t.Fatal(err)
	}
	wrong := releaseDir(t, directory, "wrong")
	writeFile(t, wrong, "package.json", `{"name":"textend-extension-other","textend":{"id":"other","name":"Other"},"exports":"./main.ts","version":"1.0.0"}`)
	incomplete := releaseDir(t, directory, "incomplete")

	if err := os.Remove(filepath.Join(incomplete, "main.ts")); err != nil {
		t.Fatal(err)
	}
	loader := openTestLoader(t, directory)

	if status := checkStatus(t, loader, "textend-extension-git", Release, false, false); status.Release.Version != "1.0.0" || len(loader.entries) != 1 {
		t.Fatalf("discovered %d entries, git = %+v", len(loader.entries), status)
	}
	if _, err := loader.Add(t.Context(), incomplete, Development); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("linked development folder without an entry: %v", err)
	}
	loader.Close()

	if _, err := os.Stat(filepath.Join(directory, "index.gob")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("discovery created an index: %v", err)
	}
}

// TestRestoreMissingEntry 已登记的来源在入口缺失时仍保留清单。修复入口后可直接重载。
func TestRestoreMissingEntry(t *testing.T) {
	for _, source := range []Source{Development, Release} {
		t.Run(string(source), func(t *testing.T) {
			directory := t.TempDir()
			loader := openTestLoader(t, directory)
			var folder string

			if source == Development {
				folder = extensionDir(t, "git", "")
			} else {
				folder = releaseDir(t, directory, "git")
			}
			name := addSource(t, loader, folder, source)
			original := checkStatus(t, loader, name, source, true, false).Selected()
			loader.Close()

			if err := os.Remove(filepath.Join(folder, original.Entry)); err != nil {
				t.Fatal(err)
			}
			restored := openPackages(t, directory)
			restored.run = startEntry

			if status, ok := restored.Status(name); !ok || status.Selected() != original || status.IsActive || status.HasLoadError {
				t.Fatalf("static restore = %+v, %v", status, ok)
			}
			if err := restored.LoadEnabled(t.Context()); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("missing entry = %v", err)
			}
			checkStatus(t, restored, name, source, true, true)

			if got, err := restored.Install(t.Context(), npmArchive(t, "@textend/extension-git", "git"), nil); err == nil || got != "" {
				t.Fatalf("duplicate ID accepted: %q, %v", got, err)
			}
			writeFile(t, folder, original.Entry, "export {}")

			if err := restored.Reload(t.Context(), name); err != nil {
				t.Fatal(err)
			}
			checkStatus(t, restored, name, source, true, false)
		})
	}
}

// TestCanceledStartup 取消启动不执行尚未加载的入口，保留可供调用方清理的安装记录。
func TestCanceledStartup(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	packageName := addSource(t, loader, extensionDir(t, "git", ""), Development)
	loader.Close()
	loader = openPackages(t, directory)
	loader.run = startEntry
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := loader.LoadEnabled(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("LoadEnabled = %v", err)
	}
	if status, ok := loader.Status(packageName); !ok || !status.IsEnabled || status.IsActive || status.HasLoadError {
		t.Fatalf("canceled startup = %+v, %v", status, ok)
	}
}

// TestCorruptIndex 索引损坏时不以空记录继续启动或覆盖原文件。
func TestCorruptIndex(t *testing.T) {
	directory := t.TempDir()
	writeFile(t, directory, "index.gob", "broken")

	if loader, err := Open(directory); err == nil || loader != nil {
		t.Fatalf("Open = %v, %v", loader, err)
	}
	data, err := os.ReadFile(filepath.Join(directory, "index.gob"))

	if err != nil || string(data) != "broken" {
		t.Fatalf("index after failed startup = %q, %v", data, err)
	}
}

// TestDisabledSwitchRestart 禁用时切换仍需记住所选来源，启用失败标记只在当前会话保留。
func TestDisabledSwitchRestart(t *testing.T) {
	ctx := t.Context()
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	release := releaseDir(t, directory, "git")
	development := extensionDir(t, "git", "")
	packageName := addSource(t, loader, release, Release)

	if err := loader.Disable(packageName); err != nil {
		t.Fatal(err)
	}
	addSource(t, loader, development, Development)

	if err := loader.Switch(ctx, packageName, Release); err != nil {
		t.Fatal(err)
	}
	loader.run = failEntry

	if err := loader.Enable(ctx, packageName); err == nil {
		t.Fatal("expected a failed enable")
	}
	checkStatus(t, loader, packageName, Release, false, true)
	loader.Close()

	writeFile(t, release, "package.json", `{"name":"textend-extension-git","textend":{"id":"git","name":"Git"},"exports":"./main.ts","version":"1.2.0"}`)
	writeFile(t, development, "package.json", `{"name":"textend-extension-git","textend":{"id":"git","name":"Local"},"exports":"./main.ts"}`)
	status := checkStatus(t, openTestLoader(t, directory), packageName, Release, false, false)

	if status.Release.Version != "1.2.0" || status.Development.Name != "Local" || status.Development.Directory != development {
		t.Fatalf("restored sources = %+v", status.Installation)
	}
}

// TestEnableRestart 启用成功后立即保存选择。注册信息未变时，重载和重启不改写索引。
func TestEnableRestart(t *testing.T) {
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	release := releaseDir(t, directory, "git")
	packageName := addSource(t, loader, release, Release)

	if err := loader.Disable(packageName); err != nil {
		t.Fatal(err)
	}
	if err := loader.Enable(t.Context(), packageName); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "index.gob")
	before, err := os.Stat(path)

	if err != nil {
		t.Fatal(err)
	}
	if err := loader.Reload(t.Context(), packageName); err != nil {
		t.Fatal(err)
	}
	loader.Close()
	checkStatus(t, openTestLoader(t, directory), packageName, Release, true, false)
	after, err := os.Stat(path)

	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("index replaced during reload or restart: %v", err)
	}
}

// TestFailedSwitchRestart 切换失败后重启仍加载目标来源，其他扩展独立恢复。
func TestFailedSwitchRestart(t *testing.T) {
	ctx := t.Context()
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	development := extensionDir(t, "git", "")
	packageName := addSource(t, loader, development, Development)
	addSource(t, loader, releaseDir(t, directory, "git"), Release)
	other := addSource(t, loader, extensionDir(t, "other", ""), Development)

	if err := loader.Switch(ctx, packageName, Release); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(development, "main.ts")); err != nil {
		t.Fatal(err)
	}

	if err := loader.Switch(ctx, packageName, Development); err == nil {
		t.Fatal("expected a failed switch")
	}
	loader.Close()

	restored := openPackages(t, directory)
	restored.run = startEntry

	if err := restored.LoadEnabled(ctx); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("LoadEnabled = %v", err)
	}
	status := checkStatus(t, restored, packageName, Development, true, true)

	if status.Release.Version != "1.0.0" || status.Development.ID != "git" {
		t.Fatalf("missing manifest after failed switch: %+v", status)
	}
	if status := checkStatus(t, restored, other, Development, true, false); status.Release.Directory != "" {
		t.Fatalf("unexpected release: %+v", status.Release)
	}
}

// TestInvalidIndex 拒绝不能还原的记录，避免执行错误目录的入口或覆盖原索引。
func TestInvalidIndex(t *testing.T) {
	for _, testCase := range []struct {
		packageName, directory string
		source                 Source
	}{
		{"../git", "", Release},
		{"git", "", Release},
		{"@textend/../git", "", Release},
		{"textend-extension-git", "", "unknown"},
		{"textend-extension-git", "", Development},
		{"textend-extension-git", "relative", Development},
	} {
		directory := t.TempDir()
		records := map[string]indexEntry{
			testCase.packageName: {Source: testCase.source, DevelopmentDirectory: testCase.directory, IsEnabled: true},
		}
		var data bytes.Buffer

		if err := gob.NewEncoder(&data).Encode(records); err != nil {
			t.Fatal(err)
		}
		writeFile(t, directory, "index.gob", data.String())

		if loader, err := Open(directory); loader != nil || err == nil {
			t.Fatalf("Open(%+v) = %v, %v", testCase, loader, err)
		}
	}
}

// TestIndexWriteFailure 用同名目录阻止索引替换，检查保存失败时用户仍可重试。
func TestIndexWriteFailure(t *testing.T) {
	ctx := t.Context()
	directory := t.TempDir()
	loader := openTestLoader(t, directory)
	source := extensionDir(t, "git", "")
	packageName := addSource(t, loader, source, Development)
	addSource(t, loader, releaseDir(t, directory, "git"), Release)
	disabledPackage := addSource(t, loader, extensionDir(t, "disabled", ""), Development)

	if err := loader.Disable(disabledPackage); err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(directory, "index.gob")

	if err := os.Rename(index, filepath.Join(directory, "original.gob")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(index, 0700); err != nil {
		t.Fatal(err)
	}
	if err := loader.Disable(packageName); err == nil {
		t.Fatal("Disable succeeded without saving")
	}
	if err := loader.DisableAt(packageName, Release); err == nil {
		t.Fatal("DisableAt succeeded without saving")
	}
	if err := loader.Switch(ctx, packageName, Release); err == nil {
		t.Fatal("Switch succeeded without saving")
	}
	if err := loader.Unlink(ctx, packageName); err == nil {
		t.Fatal("Unlink succeeded without saving")
	}
	if err := loader.Uninstall(packageName); err == nil {
		t.Fatal("Uninstall succeeded without saving")
	}
	status := checkStatus(t, loader, packageName, Development, true, false)

	if _, err := os.Stat(filepath.Join(status.Release.Directory, "main.ts")); err != nil {
		t.Fatal(err)
	}

	if err := loader.Enable(ctx, disabledPackage); err == nil {
		t.Fatal("Enable succeeded without saving")
	}
	checkStatus(t, loader, disabledPackage, Development, false, false)

	if _, err := loader.Add(ctx, extensionDir(t, "other", ""), Development); err == nil {
		t.Fatal("Add succeeded without saving")
	}
	if _, ok := loader.Status("textend-extension-other"); ok {
		t.Fatal("unsaved extension was left running")
	}

	loader.run = runBackground
	writeLanguagePack(t, source, registerChinese)
	if err := loader.Reload(ctx, packageName); err == nil {
		t.Fatal("Reload published new resources without saving")
	}
	failed := checkStatus(t, loader, packageName, Development, true, true)
	if failed.resources != nil || loader.contexts.sources[packageName].instance != nil {
		t.Fatal("索引写入失败后仍发布了资源或实例")
	}
}

// TestStartupConflicts 按指定顺序提交两个都已执行成功的入口，历史记录和包名不能改变归属。
func TestStartupConflicts(t *testing.T) {
	for _, conflict := range []string{registerChinese, mirage} {
		dir := t.TempDir()
		loader := openPackages(t, dir)
		old, next := extensionDir(t, "alpha", ""), extensionDir(t, "beta", "")

		for _, path := range []string{old, next} {
			writeLanguagePack(t, path, "")
			writeFile(t, path, "night.json", "{}")
		}
		writeFile(t, old, "main.ts", localeImport+themeImport+registerChinese+mirage)
		loser := addSource(t, loader, old, Development)
		winner := addSource(t, loader, next, Development)
		loader.Close()
		writeFile(t, next, "main.ts", localeImport+themeImport+conflict)

		loader = openPackages(t, dir)
		results := make(chan *Activation, 2)
		if n := loader.StartEnabled(t.Context(), func(task *Activation) { results <- task }); n != 2 {
			t.Fatalf("启动了 %d 个扩展，期望 2 个", n)
		}
		first, second := <-results, <-results
		if first.name == loser {
			first, second = second, first
		}
		if first.err != nil || second.err != nil {
			t.Fatalf("提交前发生冲突：%v, %v", first.err, second.err)
		}
		if name, err := first.Commit(); err != nil || name != winner {
			t.Fatalf("先提交 %q：%v", name, err)
		}
		if name, err := second.Commit(); err == nil || name != loser {
			t.Fatalf("未拒绝冲突的 %q：%v", name, err)
		}
		checkStatus(t, loader, winner, Development, true, false)
		failed := checkStatus(t, loader, loser, Development, true, true)
		if failed.resources != nil || loader.contexts.sources[loser].instance != nil {
			t.Fatal("提交失败后仍发布了资源或实例")
		}
		if _, err := second.state.(*background).root.Stat("main.ts"); !errors.Is(err, os.ErrClosed) {
			t.Fatalf("冲突实例的目录未释放：%v", err)
		}
		checkLanguageIndex(t, loader, loser, nil)
	}
}

// TestPendingStartup 入口已返回、提交仍在排队时，后续操作直接释放旧结果。
func TestPendingStartup(t *testing.T) {
	dir := t.TempDir()
	loader := openTestLoader(t, dir)
	name := addSource(t, loader, extensionDir(t, "git", ""), Development)
	loader.Close()

	for _, op := range []string{"switch", "reload", "close", "disable"} {
		loader = openPackages(t, dir)
		loader.run = startEntry
		results := make(chan *Activation, 1)
		if loader.StartEnabled(t.Context(), func(task *Activation) { results <- task }) != 1 {
			t.Fatal("未启动已启用的扩展")
		}
		task := <-results
		var err error

		switch op {
		case "switch":
			// 用户切换来源，又在排队期间切回原版。
			loader.Interrupt(name)
			err = loader.Switch(t.Context(), name, Development)
		case "reload":
			err = loader.Reload(t.Context(), name)
		case "disable":
			err = loader.Disable(name)
		case "close":
			loader.Close()
		}
		if err != nil || !task.state.(*testInstance).closed {
			t.Fatalf("%s 未释放排队中的结果：%v", op, err)
		}
		if changed, err := task.Commit(); changed != "" || err != nil {
			t.Fatalf("%s 后发布了旧结果：%q, %v", op, changed, err)
		}
		if op != "close" {
			checkStatus(t, loader, name, Development, op != "disable", false)
		}
		loader.Close()
	}
}
