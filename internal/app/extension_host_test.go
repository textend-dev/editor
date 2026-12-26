package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/textend-dev/editor/internal/extension"
)

// extensionCallbacks 让测试在主线程上接收后台结果，时机由调用方决定。
func extensionCallbacks(host *extensionHost) <-chan func() {
	callbacks := make(chan func(), 1)
	host.dispatch = func(apply func()) { callbacks <- apply }
	return callbacks
}

// TestExtensionLifecycle 自动启用的扩展独立于页面、窗口和文档会话。重启后再执行一次入口。
func TestExtensionLifecycle(t *testing.T) {
	dataDir := t.TempDir()
	development := t.TempDir()
	const name = "@textend/extension-git"

	for file, contents := range map[string]string{
		"package.json": `{"name":"@textend/extension-git","textend":{"id":"git","name":"Git"},"exports":"./main.ts"}`,
		"main.ts":      `const loaded: boolean = true`,
	} {
		if err := os.WriteFile(filepath.Join(development, file), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	app := New()
	app.initExtensions(dataDir)
	callbacks := extensionCallbacks(app.extensions)
	app.extensions.run("", manageExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		return loader.Add(ctx, development, extension.Development)
	}, func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	})
	apply := <-callbacks

	if !app.extensions.isBusy.Peek() || len(app.extensions.statuses.Peek()) != 0 {
		t.Fatal("published installation outside the main thread")
	}
	app.onWindowClosed()
	apply()
	installed := app.extensions.statuses.Peek()

	if len(installed) != 1 || installed[0].IsEnabled || installed[0].IsActive || app.extensions.progress.Peek()[name].operation != enableExtension {
		t.Fatalf("安装后首次启用前状态错误：%+v", installed)
	}
	receiveExtension(t, callbacks)
	statuses := app.extensions.statuses.Peek()

	if app.extensions.isBusy.Peek() || len(statuses) != 1 || statuses[0].Selected().PackageName != name || !statuses[0].IsEnabled || !statuses[0].IsActive || statuses[0].HasLoadError {
		t.Fatalf("after closing the window: %+v", statuses)
	}
	app.extensions.stop()
	if _, ok := app.extensions.loader.Status(name); ok {
		t.Fatal("quit retained the extension")
	}
	restarted := New()
	restarted.setDataDir(dataDir)

	if err := restarted.sessionStore.Clear(); err != nil {
		t.Fatal(err)
	}
	restarted.initExtensions(dataDir)
	defer restarted.extensions.stop()
	restored := restarted.extensions.statuses.Peek()
	if len(restored) != 1 || restored[0].Installation != statuses[0].Installation || restored[0].IsActive || restarted.extensions.isBusy.Peek() {
		t.Fatalf("after restart: %+v", restored)
	}
	callbacks = extensionCallbacks(restarted.extensions)
	restarted.extensions.start()
	receiveExtension(t, callbacks)

	if got := restarted.extensions.statuses.Peek(); len(got) != 1 || got[0] != statuses[0] {
		t.Fatalf("after startup activation: %+v", got)
	}
}

// TestExtensionQuit 中途退出时取消任务，不阻塞主线程等待回调，也不弹出迟到的错误。
func TestExtensionQuit(t *testing.T) {
	app := New()
	app.initExtensions(t.TempDir())
	callbacks := extensionCallbacks(app.extensions)
	started := make(chan struct{})
	app.extensions.run("", manageExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}, func(err error) { t.Errorf("late quit callback: %v", err) })
	<-started
	app.extensions.stop()
	(<-callbacks)()
}

// receiveExtension 指定何时由主线程接收结果，便于观察安装与卸载中的列表状态。
func receiveExtension(t *testing.T, callbacks <-chan func()) {
	t.Helper()

	select {
	case apply := <-callbacks:
		apply()
	case <-time.After(4 * time.Second):
		t.Fatal("missing extension callback")
	}
}

// writeExtensionFile 写入测试扩展的清单、脚本或配置。
func writeExtensionFile(t *testing.T, folder, file, contents string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(folder, file), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}
