package app

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/marketplace"
)

const relatedManifest = `{
	"name":"textend-extension-toolkit","version":"1.0.0","textend":{"id":"toolkit","name":"Toolkit"},
	"peerDependencies":{"textend-extension-css":"*","textend-extension-html":"*","textend-extension-xml":"*"},
	"peerDependenciesMeta":{"textend-extension-css":{"optional":true},"textend-extension-html":{"optional":true},"textend-extension-xml":{"optional":true}}
}`

func linkRelated(t *testing.T, page *extensionsPage, manifest string) extension.Manifest {
	t.Helper()
	dir := t.TempDir()
	writeExtensionFile(t, dir, "package.json", manifest)
	writeExtensionFile(t, dir, "index.ts", "export {}")
	loader := page.host.loader
	name, err := loader.Add(t.Context(), dir, extension.Development)

	if err != nil {
		t.Fatal(err)
	}
	page.host.statuses.Set(loader.Statuses())
	return page.installedPackage(name).Selected().Manifest
}

func TestRelatedExtensions(t *testing.T) {
	const html = `{"name":"textend-extension-html","textend":{"id":"html","name":"HTML"}}`
	css := marketplace.Listing{Manifest: extension.Manifest{PackageName: "textend-extension-css", Name: "CSS", ID: "css", Version: "1.2.0"}}
	xml := marketplace.Listing{Manifest: extension.Manifest{PackageName: "textend-extension-xml", Name: "XML", ID: "xml", Version: "1.1.0"}}
	download := marketArchive(t, xml)
	page, tester := marketTester(t, func(request *http.Request) (*http.Response, error) {
		if strings.Contains(request.URL.Path, css.PackageName) {
			<-request.Context().Done()
			return nil, request.Context().Err()
		}
		return download(request)
	})
	parent := linkRelated(t, page, relatedManifest)
	local := linkRelated(t, page, html)
	page.appendResults(marketplace.Page{Items: []marketplace.Listing{{Manifest: parent}, css, xml}, Total: 3})
	callbacks := extensionCallbacks(page.host)
	tester.Resize(480, 560)
	tester.Frame()
	click := func(label string) {
		t.Helper()
		clickExtension(t, tester, label)
	}
	find := func(label string) ui.Rect {
		t.Helper()
		rect, ok := tester.Find(label)

		if !ok {
			t.Fatalf("missing %q in %v", label, tester.Texts())
		}
		return rect
	}
	click("Related…")
	panel := find("Related Extensions")
	enable := find("Enable")

	if panel.X != 168 || panel.W != 304 || find("CSS").Y >= find("HTML").Y || find("HTML").Y >= find("XML").Y {
		t.Fatalf("窄分屏配套项布局异常 %v", panel)
	}
	click("Related…")

	if tester.HasExactText("Related Extensions") {
		t.Fatal("再次点击 Related… 后浮层仍然打开")
	}
	click("Related…")
	tester.Key(0, ui.KeyTab)

	if !tester.Focused("Install") {
		t.Fatalf("Tab 跳过了配套项 %v", tester.Texts())
	}
	click("Install")
	click("Install")

	if len(page.host.progress.Peek()) != 2 {
		t.Fatal(tester.Texts())
	}
	click("Marketplace")
	find("Installing…")
	click("Related…")
	find("Related Extensions")
	click("Cancel")

	if page.host.progress.Peek()[css.PackageName] != nil || page.host.progress.Peek()[xml.PackageName] == nil {
		t.Fatalf("取消影响了其他包 %v", tester.Texts())
	}
	click("Installed")
	click("Related…")
	receive := func() {
		t.Helper()
		receiveExtension(t, callbacks)
		tester.Frame()
	}
	for page.host.progress.Peek()[xml.PackageName] != nil {
		receive()
	}
	find("Enabled")
	if find("Related Extensions") != panel || find("Enable") != enable {
		t.Fatal("新装项移动了浮层或待启用按钮")
	}
	click("Enable")
	find("Enabling…")
	receive()
	find("Related Extensions")

	if !page.installedPackage(local.PackageName).IsActive || !page.installedPackage(xml.PackageName).IsActive ||
		page.installedPackage(parent.PackageName).IsEnabled || page.installedPackage(css.PackageName).Source != "" {
		t.Fatal(page.host.statuses.Peek())
	}
	tester.Key(0, ui.KeyEscape)

	if tester.HasExactText("Related Extensions") || find("Sample").Y >= find("Toolkit").Y {
		t.Fatalf("关闭浮层后未恢复排序 %v", tester.Texts())
	}
}

// TestRelatedUnlink 仅有开发版时，浮层跟随卸载进度，完成后按需获取正式版清单。
func TestRelatedUnlink(t *testing.T) {
	const html = `{"name":"textend-extension-html","version":"1.0.0","textend":{"id":"html","name":"HTML"}}`
	var calls atomic.Int32
	respond := make(chan struct{})
	page, tester := marketTester(t, func(request *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return marketResponse(200, `{"name":"textend-extension-css","version":"1.1.0","textend":{"id":"css","name":"CSS"}}
				{"name":"textend-extension-xml","version":"1.2.0","textend":{"id":"xml","name":"XML"}}`)
		}
		if request.URL.Path != "/combine/npm/textend-extension-html@latest/package.json" {
			t.Errorf("卸载后只需获取 HTML 清单：%v", request.URL)
		}

		select {
		case <-request.Context().Done():
			return nil, request.Context().Err()
		case <-respond:
			return marketResponse(200, html)
		}
	})
	linkRelated(t, page, relatedManifest)
	linkRelated(t, page, html)
	callbacks := extensionCallbacks(page.host)
	count := func(label string) int {
		var matches int

		for _, text := range tester.Texts() {
			if text == label {
				matches++
			}
		}
		return matches
	}
	tester.Frame()

	if err := tester.RightClick("HTML"); err != nil {
		t.Fatal(err)
	}
	clickExtension(t, tester, "Unlink Development Folder…")
	clickExtension(t, tester, "Related…")
	waitMarket(t, tester, func() bool { return tester.HasExactText("CSS") })

	if count("Uninstalling…") != 2 || calls.Load() != 1 {
		t.Errorf("列表与配套浮层应同时显示卸载进度：%v", tester.Texts())
	}
	receiveExtension(t, callbacks)
	tester.Frame()

	if !tester.HasExactText("Loading extensions…") || !tester.HasExactText("CSS") || !tester.HasExactText("XML") {
		t.Fatalf("解除关联后应加载正式版清单：%v", tester.Texts())
	}
	close(respond)
	waitMarket(t, tester, func() bool { return tester.HasExactText("1.0.0") })

	if calls.Load() != 2 || count("Install") != 3 {
		t.Fatalf("浮层未显示正式版，清单请求 %d 次：%v", calls.Load(), tester.Texts())
	}
}

func TestRelatedLoadsMissingOnly(t *testing.T) {
	var calls atomic.Int32
	page, tester := marketTester(t, func(request *http.Request) (*http.Response, error) {
		if calls.Add(1) == 3 {
			if request.URL.Path != "/combine/npm/textend-extension-xml@latest/package.json" {
				t.Errorf("重复请求了已知的配套清单 %v", request.URL)
			}
			return marketResponse(404, "")
		}
		if request.URL.Path != "/combine/npm/textend-extension-css@latest/package.json,npm/textend-extension-xml@latest/package.json" {
			t.Errorf("unexpected request %v", request.URL)
		}
		if calls.Load() == 1 {
			return marketResponse(503, "")
		}
		return marketResponse(200, `{"name":"textend-extension-css","version":"1.0.0","textend":{"id":"css","name":"CSS"}}`)
	})
	linkRelated(t, page, relatedManifest)
	linkRelated(t, page, `{"name":"textend-extension-html","textend":{"id":"html","name":"HTML"}}`)
	tester.Frame()

	if calls.Load() != 0 {
		t.Fatal("打开本地列表时请求了清单")
	}
	clickExtension(t, tester, "Related…")
	waitMarket(t, tester, func() bool { return tester.HasExactText("Retry") })

	if !tester.HasExactText("Enable") {
		t.Fatal(tester.Texts())
	}
	clickExtension(t, tester, "Retry")
	waitMarket(t, tester, func() bool { return tester.HasExactText("CSS") })

	if calls.Load() != 2 || !tester.HasExactText("Install") || !tester.HasExactText("Unavailable") {
		t.Fatal(tester.Texts())
	}
	tester.Key(0, ui.KeyEscape)
	clickExtension(t, tester, "Related…")
	waitMarket(t, tester, func() bool { return tester.HasExactText("Retry") })

	if !tester.HasExactText("CSS") || !tester.HasExactText("Enable") || calls.Load() != 3 {
		t.Fatal(tester.Texts())
	}
}

// 大量配套项只滚动浮层，滚到底部仍能点击最后一项。
func TestRelatedScroll(t *testing.T) {
	page, tester := marketTester(t, nil)
	var deps, meta []string

	for i := range 16 {
		id := fmt.Sprintf("mode-%02d", i)
		name := "textend-extension-" + id
		deps = append(deps, fmt.Sprintf(`%q:"*"`, name))
		meta = append(meta, fmt.Sprintf(`%q:{"optional":true}`, name))
		page.host.listings[name] = marketplace.Listing{Manifest: extension.Manifest{
			PackageName: name, ID: id, Name: id, Version: "1.0.0",
		}}
	}
	linkRelated(t, page, `{"name":"textend-extension-tools","textend":{"id":"tools","name":"Tools"},
		"peerDependencies":{`+strings.Join(deps, ",")+`},"peerDependenciesMeta":{`+strings.Join(meta, ",")+`}}`)
	tester.Frame()
	clickExtension(t, tester, "Related…")
	panel, ok := tester.Find("Related Extensions")

	if !ok || panel.H > 320 || panel.H < 120 {
		t.Fatalf("浮层高度 %v", panel)
	}
	tester.Scroll(panel.Center(), 0, 900)
	tester.Frame()
	last, ok := tester.Find("mode-15")

	if !ok || last.Y < panel.Y || last.Y+last.H > panel.Y+panel.H || page.scroll.Y() != 0 {
		t.Fatalf("未滚动到末项 %v, %v", panel, last)
	}
}
