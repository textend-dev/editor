package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/hotexit"
)

// extensionCallbacks 让测试在主线程上接收后台结果，时机由调用方决定。
func extensionCallbacks(host *extensionHost) <-chan func() {
	callbacks := make(chan func(), 1)
	host.dispatch = func(apply func()) { callbacks <- apply }
	return callbacks
}

// requireExtensionSuccess 只在尚未构建 Lua 原生库时跳过运行测试。
func requireExtensionSuccess(t *testing.T, err error) {
	t.Helper()

	if err == nil {
		return
	}
	if strings.Contains(err.Error(), "mygo native build") {
		t.Skip("run go tool mygo native build -target host ./internal/lua")
	}
	t.Fatal(err)
}

// TestExtensionLifecycle 在同一用户目录启动两次，验证扩展独立于文档会话和窗口。
func TestExtensionLifecycle(t *testing.T) {
	dataDir := t.TempDir()
	development := t.TempDir()

	for name, contents := range map[string]string{
		"extension.json": `{"id":"git","name":"Git"}`,
		"main.lua":       "return {}",
	} {
		if err := os.WriteFile(filepath.Join(development, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	app := New()
	app.initExtensions(dataDir)
	callbacks := extensionCallbacks(app.extensions)
	stopExtensions := app.extensions.start()
	(<-callbacks)()
	var loadErr error
	app.extensions.run(func(ctx context.Context, loader *extension.Loader) (string, error) {
		return loader.Add(ctx, development, extension.Development)
	}, func(err error) { loadErr = err })
	(<-callbacks)()
	stopExtensions()
	requireExtensionSuccess(t, loadErr)

	if _, ok := app.extensions.loader.Status("git"); ok {
		t.Fatal("quit retained the extension")
	}

	restartedApp := New()
	restartedApp.sessionStore = hotexit.NewStore(filepath.Join(dataDir, "session"))

	if err := restartedApp.sessionStore.Clear(); err != nil {
		t.Fatal(err)
	}
	restartedApp.initExtensions(dataDir)
	host := restartedApp.extensions
	statuses := host.statuses.Peek()

	if len(statuses) != 1 || !statuses[0].IsEnabled || statuses[0].IsActive || statuses[0].Selected().Name != "Git" {
		t.Fatalf("before background startup: %+v", statuses)
	}
	callbacks = extensionCallbacks(host)
	stopExtensions = host.start()
	defer stopExtensions()
	apply := <-callbacks

	if !host.isBusy.Peek() || host.statuses.Peek()[0].IsActive {
		t.Fatal("published startup result outside the main thread")
	}
	restartedApp.onWindowClosed()
	apply()
	status := host.statuses.Peek()[0]

	if host.isBusy.Peek() || !status.IsActive || status.Selected().Directory != development {
		t.Fatalf("after restart and window close: %+v", status)
	}
	if err := os.WriteFile(filepath.Join(development, "main.lua"), []byte(`error("reload failed")`), 0600); err != nil {
		t.Fatal(err)
	}
	host.run(func(ctx context.Context, loader *extension.Loader) (string, error) {
		return "git", loader.Reload(ctx, "git")
	}, func(err error) { loadErr = err })
	apply = <-callbacks

	if loadErr != nil || host.statuses.Peek()[0] != status {
		t.Fatal("the reload changed the visible status before delivery")
	}
	apply()
	failed := host.statuses.Peek()[0]

	if loadErr == nil || !strings.Contains(loadErr.Error(), "reload failed") || !failed.HasLoadError || !failed.IsEnabled || failed.IsActive {
		t.Fatalf("reload failure: %+v, %v", failed, loadErr)
	}
}

// TestExtensionQuit 中途退出时取消任务，不阻塞主线程等待回调，也不弹出迟到的错误。
func TestExtensionQuit(t *testing.T) {
	app := New()
	app.initExtensions(t.TempDir())
	callbacks := extensionCallbacks(app.extensions)
	stop := app.extensions.start()
	(<-callbacks)()
	started := make(chan struct{})
	app.extensions.run(func(ctx context.Context, loader *extension.Loader) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}, func(err error) { t.Errorf("late quit callback: %v", err) })
	<-started
	stop()
	(<-callbacks)()
}
