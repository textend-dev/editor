package app

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/marketplace"
)

// marketArchive 使用与本地文件选择器相同的 npm 归档，模拟精确版本的发布记录和下载。
func marketArchive(t *testing.T, listing marketplace.Listing) marketTransport {
	t.Helper()
	data, err := os.ReadFile(releaseArchive(t, listing.Manifest))

	if err != nil {
		t.Fatal(err)
	}
	hash := sha512.Sum512(data)
	release := fmt.Sprintf(`{"dist":{"tarball":"https://registry.npmjs.org/%s/-/archive.tgz","integrity":"sha512-%s"}}`, listing.PackageName, base64.StdEncoding.EncodeToString(hash[:]))
	return func(request *http.Request) (*http.Response, error) {
		switch request.URL.Path {
		case "/" + listing.PackageName + "/" + listing.Version:
			return marketResponse(200, release)
		case "/" + listing.PackageName + "/-/archive.tgz":
			return marketResponse(200, string(data))
		default:
			return marketResponse(404, "")
		}
	}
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

// TestMarketActions 在真实列表中安装、更新和卸载同一个扩展，切换列表时操作仍在进行。
func TestMarketActions(t *testing.T) {
	const name = "@textend/extension-sample"
	app, dialogs := newTestApp(t)
	dir := t.TempDir()
	app.initExtensions(dir)
	defer app.extensions.stop()
	callbacks := extensionCallbacks(app.extensions)
	app.openExtensions(nil)
	page := app.session.layout.current().content.(*extensionsPage)
	listing := marketplace.Listing{Manifest: extension.Manifest{PackageName: name, Name: "Sample", ID: "demo", Version: "1.2.3"}}
	page.appendResults(marketplace.Page{Items: []marketplace.Listing{listing}, Total: 1})
	page.market.client = &http.Client{Transport: marketArchive(t, listing)}
	tester := ui.NewTester(app.View, 920, 560)
	defer tester.Close()
	click := func(label string) { clickExtension(t, tester, label) }
	check := func(labels ...string) {
		t.Helper()

		for _, label := range labels {
			if !tester.HasExactText(label) {
				t.Fatalf("missing %q in %v, errors %v", label, tester.Texts(), dialogs.errors)
			}
		}
	}
	receive := func() {
		receiveExtension(t, callbacks)
		tester.Frame()
	}
	click("Marketplace")
	click("Install")
	check("Installing…", "Cancel")
	receive()
	check("Installing…")
	receive()
	check("Enabling…", "Cancel", "1.2.3")

	if tester.HasExactText("Disabled") {
		t.Fatal(tester.Texts())
	}
	click("Installed")
	check("1 installed, 0 enabled", "Enabling…", "Cancel")
	receive()
	click("Marketplace")
	check("Uninstall", "1.2.3")
	click("Installed")
	check("1 installed, 1 enabled", "Enabled", "1.2.3")
	listing.Version = "1.3.0"
	listing.Downloads.Monthly = 32061
	page.market.data.Set(nil)
	page.appendResults(marketplace.Page{Items: []marketplace.Listing{listing}, Total: 1})
	page.market.client = &http.Client{Transport: marketArchive(t, listing)}
	click("Marketplace")
	check("Update to 1.3.0")

	// 侧栏占 160px，剩下 320px。切换进度时版本号不移动，更新文字不被下载量截断。
	tester.Resize(480, 560)
	tester.Frame()
	bounds := func(label string) ui.Rect {
		t.Helper()
		rect, ok := tester.Find(label)

		if !ok {
			t.Fatalf("missing %q in %v", label, tester.Texts())
		}
		return rect
	}
	version := bounds("1.2.3")
	downloads := bounds("32,061")
	click("Update")
	check("Updating…", "Cancel")
	progress := bounds("Updating…")

	if version != bounds("1.2.3") || downloads != bounds("32,061") || progress.X+progress.W > downloads.X {
		t.Fatalf("update layout: version %v, progress %v, downloads %v", version, progress, downloads)
	}
	tester.Resize(920, 560)
	click("Installed")
	check("Updating…", "Cancel", "1.2.3")
	before := bounds("Updating…")
	receive()

	if after := bounds("Updating…"); before != after {
		t.Fatalf("update moved: %v -> %v", before, after)
	}
	// 下载结束后，正式版入口重载期间保留同一套管理操作。
	click("Enabled")

	if !tester.HasExactText("Disable") {
		t.Fatalf("更新重载时无法禁用：%v", tester.Texts())
	}
	tester.Key(0, ui.KeyEscape)
	receive()
	check("1.3.0", "Enabled")
	development := t.TempDir()

	if err := os.CopyFS(development, os.DirFS(filepath.Join(dir, "extensions", name))); err != nil {
		t.Fatal(err)
	}
	app.extensions.run(name, manageExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		return loader.Add(ctx, development, extension.Development)
	}, app.showExtensionError)
	receive()
	check("Development", "1 installed, 1 enabled")
	click("Marketplace")
	dialogs.confirmResult.Button = 1
	click("Uninstall")
	check("Uninstall")

	if dialogs.confirmOptions.Detail == "" || app.extensions.isBusy.Peek() {
		t.Fatalf("cancelled removal: %+v", dialogs.confirmOptions)
	}
	// 延后交付上一项的结果，确认卸载在排队期间也有反馈。
	app.extensions.run("", manageExtension, func(context.Context, *extension.Loader) (string, error) {
		return "", nil
	}, app.showExtensionError)
	dialogs.confirmResult.Button = 0
	click("Uninstall")
	check("Uninstalling…")
	click("Installed")
	check("Uninstalling…")
	receive()
	check("Uninstalling…")
	receive()
	check("No extensions installed")
	click("Marketplace")
	check("Install")

	if _, err := os.Stat(filepath.Join(dir, "extensions", name)); !os.IsNotExist(err) || len(dialogs.errors) != 0 {
		t.Fatalf("uninstall: %v, %v", err, dialogs.errors)
	}
	if _, err := os.Stat(filepath.Join(development, "index.ts")); err != nil {
		t.Fatal(err)
	}
}

// TestMarketQueue 控制四个并行下载的完成顺序，取消一个在途请求和一个已排队的归档。
func TestMarketQueue(t *testing.T) {
	app, _ := newTestApp(t)
	app.initExtensions(t.TempDir())
	host := app.extensions
	defer host.stop()
	callbacks := make(chan func(), 12)
	host.dispatch = func(apply func()) { callbacks <- apply }
	const version = "1.2.3"
	started := make(chan string, 4)
	var completed []string
	download := func(id string) chan struct{} {
		name := "textend-extension-" + id
		item := marketplace.Listing{Manifest: extension.Manifest{PackageName: name, ID: id, Version: version}}
		send := marketArchive(t, item)
		ready := make(chan struct{})
		client := &http.Client{Transport: marketTransport(func(request *http.Request) (*http.Response, error) {
			if request.URL.Path == "/"+name+"/-/archive.tgz" {
				started <- id

				select {
				case <-ready:
				case <-request.Context().Done():
					return nil, request.Context().Err()
				}
			}
			return send(request)
		})}
		host.download(client, item, installRelease, func(err error) {
			if err != nil {
				t.Fatal(err)
			}
			completed = append(completed, id)
		})
		return ready
	}
	first := download("first")
	second := download("second")
	third := download("third")
	download("fourth")

	for range 4 {
		select {
		case <-started:
		case <-time.After(4 * time.Second):
			t.Fatal("downloads did not run concurrently")
		}
	}
	host.cancelJob(host.progress.Peek()["textend-extension-fourth"])
	receiveExtension(t, callbacks)
	// 先占住加载器，确保三个包全都下载完以后仍能取消其中一个。
	block := make(chan struct{})
	host.run("", manageExtension, func(ctx context.Context, _ *extension.Loader) (string, error) {
		select {
		case <-block:
		case <-ctx.Done():
		}
		return "", nil
	}, func(error) {})

	for _, ready := range []chan struct{}{third, first, second} {
		close(ready)
		receiveExtension(t, callbacks)
	}
	if len(host.queue) != 3 || len(host.statuses.Peek()) != 0 {
		t.Fatalf("queue %v, statuses %v", host.queue, host.statuses.Peek())
	}
	host.cancelJob(host.progress.Peek()["textend-extension-first"])
	close(block)
	receiveExtension(t, callbacks)

	if host.progress.Peek()["textend-extension-third"].cancel != nil || host.progress.Peek()["textend-extension-second"].cancel == nil {
		t.Fatal("only the first ready job should start")
	}
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)

	if len(host.statuses.Peek()) != 2 || len(host.queue) != 1 || host.queue[0].operation != enableExtension {
		t.Fatalf("安装顺序或自动启用队列有误：%v, %v", host.statuses.Peek(), host.queue)
	}
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)

	if !slices.Equal(completed, []string{"third", "second"}) || len(host.statuses.Peek()) != 2 || host.isBusy.Peek() || len(host.progress.Peek()) != 0 {
		t.Fatalf("completed %v, installed %v", completed, host.statuses.Peek())
	}
}

// TestLocalInstallDuringDownload 本地首次安装成功后，同包市场归档无论已排队还是迟到都不能抢占启用任务。
func TestLocalInstallDuringDownload(t *testing.T) {
	const name = "textend-extension-demo"
	listing := marketplace.Listing{Manifest: extension.Manifest{PackageName: name, ID: "demo", Version: "1.0.0"}}

	for _, source := range []extension.Source{extension.Release, extension.Development} {
		t.Run(string(source), func(t *testing.T) {
			app, dialogs := newTestApp(t)
			app.initExtensions(t.TempDir())
			host := app.extensions
			defer host.stop()
			callbacks := extensionCallbacks(host)
			host.download(&http.Client{Transport: marketArchive(t, listing)}, listing, installRelease, app.showExtensionError)
			downloaded := <-callbacks

			if source == extension.Release {
				dialogs.openPath = releaseArchive(t, listing.Manifest)
			} else {
				dialogs.openPath = t.TempDir()
				writeExtensionFile(t, dialogs.openPath, "package.json", `{"name":"textend-extension-demo","textend":{"id":"demo","name":"Demo"}}`)
				writeExtensionFile(t, dialogs.openPath, "index.ts", "export {}")
			}
			app.installExtension(source)

			// 分别在本地安装结果交付前后处理市场下载完成的回调。
			if source == extension.Release {
				downloaded()
			}
			receiveExtension(t, callbacks)

			if source == extension.Development {
				downloaded()
			}
			if job := host.progress.Peek()[name]; job == nil || job.operation != enableExtension || len(host.queue) != 0 {
				t.Fatalf("本地安装后未直接启用：%v，%v", job, host.queue)
			}
			receiveExtension(t, callbacks)
			status := host.statuses.Peek()[0]

			if status.Source != source || !status.IsActive || host.isBusy.Peek() || len(host.progress.Peek()) != 0 || len(dialogs.errors) != 0 {
				t.Fatalf("本地安装结果错误：%+v，%v", status, dialogs.errors)
			}
		})
	}
}

// TestCancelEnable 首次启用和手动重试都能中断死循环。取消不会卸载、记为失败或阻塞下一项。
func TestCancelEnable(t *testing.T) {
	const name = "textend-extension-loop"
	app, dialogs := newTestApp(t)
	dataDir := t.TempDir()
	app.initExtensions(dataDir)
	host := app.extensions
	defer host.stop()
	callbacks := extensionCallbacks(host)
	app.openExtensions(nil)
	page := app.session.layout.current().content.(*extensionsPage)
	item := marketplace.Listing{Manifest: extension.Manifest{PackageName: name, ID: "loop", Name: "Loop", Version: "1.0.0"}}
	page.appendResults(marketplace.Page{Items: []marketplace.Listing{item}, Total: 1})
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	click := func(label string) { clickExtension(t, tester, label) }
	receive := func() {
		receiveExtension(t, callbacks)
		tester.Frame()
	}
	folder := t.TempDir()
	dialogs.openPath = folder
	writeExtensionFile(t, folder, "package.json", `{"name":"textend-extension-loop","textend":{"id":"loop","name":"Loop"}}`)
	writeExtensionFile(t, folder, "index.ts", `while (true) {}`)
	app.installExtension(extension.Development)
	receive()

	for _, list := range []string{"Marketplace", "Installed"} {
		if list == "Marketplace" {
			click("Marketplace")
		} else {
			click("Disabled")
			click("Enable")
		}
		if !tester.HasExactText("Cancel") || !tester.HasExactText("Enabling…") {
			t.Fatalf("%s 缺少取消启用入口：%v", list, tester.Texts())
		}
		click("Cancel")
		receive()

		if list == "Marketplace" {
			click("Installed")
		}
		if !tester.HasExactText("Disabled") || !tester.HasExactText("1 installed, 0 enabled") || host.isBusy.Peek() || len(dialogs.errors) != 0 {
			t.Fatalf("取消后没有恢复禁用状态：%v，%v", tester.Texts(), dialogs.errors)
		}
	}
	restored, err := extension.Open(filepath.Join(dataDir, "extensions"))

	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()

	if status, ok := restored.Status(name); !ok || status.IsEnabled || status.HasLoadError || status.Development.Directory != folder {
		t.Fatalf("取消后安装记录错误：%+v", status)
	}
	writeExtensionFile(t, folder, "index.ts", "export {}")
	click("Disabled")
	click("Enable")
	receive()

	if !tester.HasExactText("Enabled") || !tester.HasExactText("1 installed, 1 enabled") {
		t.Fatal(tester.Texts())
	}
}

// TestMarketCancelAndRetry 取消一个已经发出的请求，立即重试。旧回调不能影响新任务。
func TestMarketCancelAndRetry(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	host := app.extensions
	defer host.stop()
	callbacks := make(chan func(), 4)
	host.dispatch = func(apply func()) { callbacks <- apply }
	app.openExtensions(nil)
	page := app.session.layout.current().content.(*extensionsPage)
	item := marketplace.Listing{Manifest: extension.Manifest{PackageName: "textend-extension-sample", ID: "demo", Name: "Sample", Version: "1.2.3"}}
	page.appendResults(marketplace.Page{Items: []marketplace.Listing{item}, Total: 1})
	started := make(chan struct{})
	page.market.client = &http.Client{Transport: marketTransport(func(request *http.Request) (*http.Response, error) {
		close(started)
		<-request.Context().Done()
		return nil, request.Context().Err()
	})}
	tester := ui.NewTester(app.View, 920, 560)
	defer tester.Close()
	clickExtension(t, tester, "Marketplace")
	clickExtension(t, tester, "Install")
	<-started
	clickExtension(t, tester, "Cancel")
	page.market.client = &http.Client{Transport: marketTransport(func(*http.Request) (*http.Response, error) {
		return marketResponse(404, "")
	})}
	clickExtension(t, tester, "Install")
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)
	tester.Frame()

	if !tester.HasExactText("Install") || len(dialogs.errors) != 1 || len(host.statuses.Peek()) != 0 {
		t.Fatalf("after cancellation and 404: %v, %v", tester.Texts(), dialogs.errors)
	}
	page.market.client = &http.Client{Transport: marketArchive(t, item)}
	clickExtension(t, tester, "Install")
	tester.Key(ui.Cmd, ui.KeyW)
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)
	receiveExtension(t, callbacks)
	app.openExtensions(nil)
	tester.Frame()

	if !tester.HasExactText("Sample") || !tester.HasExactText("1 installed, 1 enabled") {
		t.Fatal(tester.Texts())
	}
}

// TestMarketQuit 退出时同时取消下载和等待中的归档。即使没有主线程回调也要释放临时文件。
func TestMarketQuit(t *testing.T) {
	temp := t.TempDir()

	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, temp)
	}
	app, _ := newTestApp(t)
	app.initExtensions(t.TempDir())
	host := app.extensions
	callbacks := make(chan func(), 4)
	host.dispatch = func(apply func()) { callbacks <- apply }
	done := func(err error) { t.Fatalf("late callback: %v", err) }
	started := make(chan struct{})
	host.run("", manageExtension, func(ctx context.Context, _ *extension.Loader) (string, error) {
		close(started)
		<-ctx.Done()
		return "", ctx.Err()
	}, done)
	<-started
	item := marketplace.Listing{Manifest: extension.Manifest{PackageName: "textend-extension-queued", ID: "queued", Version: "1.0.0"}}
	host.download(&http.Client{Transport: marketArchive(t, item)}, item, installRelease, done)
	receiveExtension(t, callbacks)
	requested := make(chan struct{})
	item.PackageName = "textend-extension-pending"
	host.download(&http.Client{Transport: marketTransport(func(request *http.Request) (*http.Response, error) {
		close(requested)
		<-request.Context().Done()
		return nil, request.Context().Err()
	})}, item, installRelease, done)
	<-requested
	host.stop()
	close(callbacks)

	for apply := range callbacks {
		apply()
	}
	if paths, err := filepath.Glob(filepath.Join(temp, "textend-*.tgz")); err != nil || len(paths) > 0 {
		t.Fatalf("unfinished downloads: %v, %v", paths, err)
	}
}
