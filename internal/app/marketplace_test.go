package app

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/marketplace"
)

type marketTransport func(*http.Request) (*http.Response, error)

// RoundTrip 保留真实查询和清单解析，只替换网络响应。
func (send marketTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return send(request)
}

// marketResponse 测试数据不写入用户的网络图片缓存。
func marketResponse(status int, body string) (*http.Response, error) {
	return &http.Response{
		StatusCode: status, Status: http.StatusText(status),
		Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Cache-Control": {"no-store"}},
	}, nil
}

// marketTester 从实际窗口挂载扩展页，不访问外部服务。
func marketTester(t *testing.T, send marketTransport) (*extensionsPage, *ui.Tester) {
	t.Helper()
	app, _ := newTestApp(t)
	app.initExtensions(t.TempDir())
	t.Cleanup(app.extensions.stop)
	app.openExtensions(nil)
	page := app.session.layout.current().content.(*extensionsPage)
	page.market.client = &http.Client{Transport: send}
	tester := ui.NewTester(app.View, 920, 560)
	tester.SetSystemMenus(true)
	t.Cleanup(tester.Close)
	return page, tester
}

// waitMarket 让 MyGo 在主线程接收后台返回值，再检查本帧实际展示的内容。
func waitMarket(t *testing.T, tester *ui.Tester, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)

	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("market view did not settle: %v", tester.Texts())
		}
		time.Sleep(time.Millisecond)
		tester.Frame()
	}
}

// clickExtension 通过可访问名称点击界面上的入口。
func clickExtension(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()

	if err := tester.Click(label); err != nil {
		t.Fatalf("%s: %v, %v", label, err, tester.Texts())
	}
}

// TestMarketplace 浏览首屏只请求可见行的维护人头像，触底追加末页，切换页面保留滚动和资料。
func TestMarketplace(t *testing.T) {
	prefix := "textend-extension-" + strings.ToLower(rand.Text())
	var lock sync.Mutex
	var offsets []string
	var avatars []string
	var photo strings.Builder

	if err := png.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	email := func(index int) string { return fmt.Sprintf("%s-%d@example.org", prefix, index) }
	send := marketTransport(func(request *http.Request) (*http.Response, error) {
		lock.Lock()
		defer lock.Unlock()

		switch {
		case request.URL.Host == "registry.npmjs.org":
			offset := request.URL.Query().Get("from")
			offsets = append(offsets, offset)
			start, _ := strconv.Atoi(offset)
			var objects []string

			for index := start; index < min(start+20, 22); index++ {
				objects = append(objects, fmt.Sprintf(`{"package":{"name":"%s-%d","version":"1.0.0","date":"2026-01-15T12:00:00Z","maintainers":[{"username":"Alice","email":%q},{"username":"Bob"}]},"downloads":{"monthly":%d}}`, prefix, index, email(index), 1780+index))
			}
			return marketResponse(200, `{"total":22,"objects":[`+strings.Join(objects, ",")+`]}`)
		case strings.HasPrefix(request.URL.Path, "/combine/"):
			var body strings.Builder

			for _, path := range strings.Split(strings.TrimPrefix(request.URL.Path, "/combine/"), ",") {
				name := strings.TrimSuffix(strings.TrimPrefix(path, "npm/"), "@1.0.0/package.json")
				index := strings.TrimPrefix(name, prefix+"-")
				fmt.Fprintf(&body, `{"name":%q,"version":"1.0.0","exports":"./main.ts","description":"Description %s","textend":{"name":"Tool %s","id":"tool-%s"}}`, name, index, index, index)
			}
			return marketResponse(200, body.String())
		case request.URL.Host == "gravatar.com":
			avatars = append(avatars, request.URL.Path)
			return marketResponse(200, photo.String())
		default:
			t.Errorf("unexpected request: %s", request.URL)
			return marketResponse(404, "")
		}
	})
	netimage.SetClient(&http.Client{Transport: send})
	t.Cleanup(func() { netimage.SetClient(nil) })
	page, tester := marketTester(t, send)
	pkg := extension.Package{Directory: t.TempDir(), Manifest: extension.Manifest{PackageName: prefix + "-0", Name: "Local Git", ID: "git", Version: "0.9.0"}}
	page.host.statuses.Set([]extension.Status{{Installation: extension.Installation{Release: pkg, Source: extension.Release}}})
	tester.Frame()
	clickExtension(t, tester, "Search installed")
	tester.Type("git")
	clickExtension(t, tester, "Marketplace")
	waitMarket(t, tester, func() bool { return tester.HasExactText("Tool 0") })

	if !tester.HasExactText("22 extensions") || !tester.HasExactText("Uninstall") || !tester.HasExactText("Install") ||
		!tester.HasExactText("Alice") || tester.HasExactText("Bob") || !tester.HasExactText("Update to 1.0.0") {
		t.Fatal(tester.Texts())
	}
	hasAvatar := func(index int) bool {
		lock.Lock()
		defer lock.Unlock()
		return slices.Contains(avatars, fmt.Sprintf("/avatar/%x", sha256.Sum256([]byte(email(index)))))
	}
	waitMarket(t, tester, func() bool { return hasAvatar(0) })

	if hasAvatar(19) || len(page.market.data.Peek().Items) != 20 {
		t.Fatal("loaded an offscreen avatar or another page before reaching the bottom")
	}
	tester.Scroll(ui.Point{X: 460, Y: 300}, 0, 2400)
	waitMarket(t, tester, func() bool { return len(page.market.data.Peek().Items) == 22 })
	tester.Scroll(ui.Point{X: 460, Y: 300}, 0, 2400)
	waitMarket(t, tester, func() bool { return hasAvatar(21) && tester.HasExactText("Tool 21") })
	top := page.market.scroll.Y()
	clickExtension(t, tester, "Installed")

	if !tester.HasExactText("Update to 1.0.0") || !tester.HasExactText("Local Git") || !tester.HasExactText("Alice") || !tester.HasExactText("1 installed, 0 enabled") || page.query.Peek() != "git" {
		t.Fatal(tester.Texts())
	}
	clickExtension(t, tester, "Marketplace")
	tester.Frame()

	if top == 0 || top != page.market.scroll.Y() || !tester.HasExactText("Tool 21") {
		t.Fatalf("scroll: %v -> %v, view: %v", top, page.market.scroll.Y(), tester.Texts())
	}
	clickExtension(t, tester, "Sort extensions")

	if err := tester.ChooseMenuItem("Weekly Downloads"); err != nil {
		t.Fatal(err)
	}
	waitMarket(t, tester, func() bool { return tester.HasExactText("Tool 0") })
	lock.Lock()
	defer lock.Unlock()

	if !slices.Equal(offsets, []string{"0", "20", "0"}) || page.market.scroll.Y() != 0 || len(page.market.data.Peek().Items) != 20 {
		t.Fatalf("sort did not restart at the first page: %v, scroll: %v", offsets, page.market.scroll.Y())
	}
}

// TestExtensionRowLayout 两个列表在窄分屏下保持三行对齐，连续长文本不能挤占版本或日期。
func TestExtensionRowLayout(t *testing.T) {
	page, tester := marketTester(t, nil)
	manifest, err := extension.ParseManifest([]byte(relatedManifest), extension.Release)

	if err != nil {
		t.Fatal(err)
	}
	manifest.Name = strings.Repeat("Preview", 10)
	manifest.Description = strings.Repeat("Description", 10)
	owner := strings.Repeat("maintainer", 4)
	listing := marketplace.Listing{
		Manifest: manifest, Maintainer: marketplace.Maintainer{Username: owner},
		PublishedAt: time.Date(2026, 1, 2, 0, 30, 0, 0, time.Local).UTC(),
	}
	page.appendResults(marketplace.Page{Items: []marketplace.Listing{listing}, Total: 1})
	pkg := extension.Package{Directory: t.TempDir(), Manifest: manifest}
	page.host.statuses.Set([]extension.Status{{Installation: extension.Installation{Release: pkg, Source: extension.Release}}})
	tester.Frame()
	bounds := func(role ui.AccessRole, label string) ui.Rect {
		t.Helper()
		item, ok := tester.AccessByRole(role, label)

		if !ok || item.Offscreen {
			t.Fatalf("missing %q in %v", label, tester.Texts())
		}
		return item.Bounds
	}

	for _, view := range []string{"Installed", "Marketplace"} {
		action, role := "Disabled", ui.RoleMenuButton

		if view == "Marketplace" {
			page.host.statuses.Set(nil)
			action, role = "Install", ui.RoleButton
		}
		clickExtension(t, tester, view)
		tester.Resize(920, 560)
		tester.Frame()
		bounds(ui.RoleText, "2026-01-02")
		tester.Resize(480, 560)
		tester.Frame()
		row := bounds(ui.RoleListItem, manifest.Name)
		name := bounds(ui.RoleText, manifest.Name)
		description := bounds(ui.RoleText, manifest.Description)
		avatar := bounds(ui.RoleImage, owner)
		username := bounds(ui.RoleText, owner)
		related := bounds(ui.RoleButton, "Related…")
		button := bounds(role, action)

		if gap := button.X - (related.X + related.W); gap != 8 {
			t.Fatalf("%s: gap between Related and %s = %v, want 8", view, action, gap)
		}

		if name.X != row.X+8 || description.X != name.X || avatar.X != name.X || avatar.W != 16 || avatar.H != 16 {
			t.Fatalf("%s: row %v, name %v, description %v, avatar %v", view, row, name, description, avatar)
		}
		if name.H > 18 || description.H > 18 || username.H > 18 || name.X+name.W > bounds(ui.RoleText, manifest.Version).X ||
			description.W != row.W-16 || username.X+username.W+8 != bounds(ui.RoleText, "2026-01-02").X {
			t.Fatalf("%s: name %v, description %v, maintainer %v", view, name, description, username)
		}
	}
}

// TestMarketShortPages 无效清单可能使多页结果仍不足一屏。续页失败后只重试该页。
func TestMarketShortPages(t *testing.T) {
	var offsets []string
	page, tester := marketTester(t, func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "registry.npmjs.org" {
			offset := request.URL.Query().Get("from")
			offsets = append(offsets, offset)

			if len(offsets) == 3 {
				return marketResponse(503, "")
			}
			return marketResponse(200, fmt.Sprintf(`{"total":8,"objects":[{"package":{"name":"textend-extension-%s","version":"1.0.0"}},{"package":{"name":"other","version":"1.0.0"}}]}`, offset))
		}
		offset := offsets[len(offsets)-1]
		return marketResponse(200, fmt.Sprintf(`{"name":"textend-extension-%s","version":"1.0.0","exports":"./main.ts","textend":{"name":"Tool %s","id":"tool-%s"}}{}`, offset, offset, offset))
	})
	clickExtension(t, tester, "Marketplace")
	waitMarket(t, tester, func() bool { return tester.HasExactText("Retry") })

	if !tester.HasExactText("Tool 0") || !tester.HasExactText("Tool 2") {
		t.Fatal(tester.Texts())
	}
	clickExtension(t, tester, "Retry")
	waitMarket(t, tester, func() bool { return tester.HasExactText("Tool 6") })

	if !slices.Equal(offsets, []string{"0", "2", "4", "4", "6"}) || len(page.market.data.Peek().Items) != 4 {
		t.Fatalf("requests: %v, view: %v", offsets, tester.Texts())
	}
}

// TestExtensionEmptyState 在同一窗口输入、清空并切换列表，空状态始终只显示一行居中提示。
func TestExtensionEmptyState(t *testing.T) {
	_, tester := marketTester(t, func(*http.Request) (*http.Response, error) {
		return marketResponse(200, `{"objects":[],"total":0}`)
	})
	center := func(label string) ui.Point {
		t.Helper()
		bounds, found := tester.Find(label)

		if !found || tester.HasExactText("Browse Marketplace") || tester.HasExactText("Clear search") {
			t.Fatal(tester.Texts())
		}
		return bounds.Center()
	}
	installed := center("No extensions installed")
	clickExtension(t, tester, "Search installed")
	tester.Type("111")
	filtered := center("No matching extensions")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Key(0, ui.KeyBackspace)
	cleared := center("No extensions installed")
	clickExtension(t, tester, "Marketplace")
	waitMarket(t, tester, func() bool { return tester.HasExactText("0 extensions") })
	market := center("No matching extensions")

	if installed != filtered || installed != cleared || installed != market {
		t.Fatalf("empty message moved: %v -> %v -> %v -> %v", installed, filtered, cleared, market)
	}
}

// TestMarketSearch 旧请求还没结束时改变搜索词，检查相关性排序、手选排序和两个输入框的独立性。
func TestMarketSearch(t *testing.T) {
	queries := make(chan string, 12)
	stopped := make(chan struct{})
	page, tester := marketTester(t, func(request *http.Request) (*http.Response, error) {
		params := request.URL.Query()
		queries <- params.Get("text") + "|" + params.Get("sort") + "|" + params.Get("from")

		if params.Get("text") == "blocked keywords:textend-extension" {
			<-request.Context().Done()
			close(stopped)
			return nil, request.Context().Err()
		}
		return marketResponse(200, `{"objects":[],"total":0}`)
	})
	expect := func(want string) {
		t.Helper()
		waitMarket(t, tester, func() bool { return len(queries) > 0 })

		if got := <-queries; got != want {
			t.Fatalf("query = %q, want %q", got, want)
		}
	}
	choose := func(label string, options ...string) {
		t.Helper()
		clickExtension(t, tester, "Sort extensions")

		if got := tester.Menu(); !slices.Equal(got, options) {
			t.Fatalf("sort menu: %v, want %v", got, options)
		}
		if err := tester.ChooseMenuItem(label); err != nil {
			t.Fatal(err)
		}
	}

	choose("Recently Updated", "Name", "Monthly Downloads", "Recently Updated")
	clickExtension(t, tester, "Marketplace")
	expect("keywords:textend-extension|downloads_monthly|0")
	waitMarket(t, tester, func() bool { return tester.HasExactText("0 extensions") })
	options := []string{"Monthly Downloads", "Weekly Downloads", "Most Dependents", "Recently Updated"}
	choose("Weekly Downloads", options...)
	expect("keywords:textend-extension|downloads_weekly|0")
	clickExtension(t, tester, "Search marketplace")
	tester.Type("block")
	tester.Type("ed")
	expect("blocked keywords:textend-extension||0")
	tester.Type(" again")
	waitMarket(t, tester, func() bool {
		select {
		case <-stopped:
			return true
		default:
			return false
		}
	})
	expect("blocked again keywords:textend-extension||0")
	waitMarket(t, tester, func() bool { return tester.HasExactText("No matching extensions") })
	choose("Most Dependents", append([]string{"Relevance"}, options...)...)
	expect("blocked again keywords:textend-extension|dependent_count|0")
	waitMarket(t, tester, func() bool { return tester.HasExactText("No matching extensions") })
	clickExtension(t, tester, "Installed")

	if page.query.Peek() != "" || page.order.Peek() != "published_at" {
		t.Fatal("market search changed the installed tab")
	}
	const fullName = "@textend/extension-language-typescript"
	clickExtension(t, tester, "Search installed")
	tester.Type(fullName)

	if page.query.Peek() != fullName {
		t.Fatal("installed search truncated the package name")
	}
	clickExtension(t, tester, "Marketplace")

	if page.market.text.Peek() != "blocked again" || page.market.query.Peek().Sort() != "dependent_count" {
		t.Fatal("switching tabs lost search options")
	}
	clickExtension(t, tester, "Search marketplace")
	tester.Command("selectAll")
	tester.SetClipboard(fullName)
	tester.Command("paste")
	tester.Type("x")
	expect(fullName[:37] + " keywords:textend-extension||0")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Key(0, ui.KeyBackspace)
	expect("keywords:textend-extension|downloads_weekly|0")
	waitMarket(t, tester, func() bool { return tester.HasExactText("0 extensions") })

	if len(queries) != 0 || page.market.text.Peek() != "" {
		t.Fatalf("unexpected search after clearing: %v", tester.Texts())
	}
}

// TestMarketRetry 失败后保留搜索和排序入口，显式重试成功后恢复空列表。
func TestMarketRetry(t *testing.T) {
	calls := 0
	_, tester := marketTester(t, func(request *http.Request) (*http.Response, error) {
		calls++

		if calls == 1 {
			return marketResponse(429, "")
		}
		return marketResponse(200, `{"total":0,"objects":[]}`)
	})
	clickExtension(t, tester, "Marketplace")
	waitMarket(t, tester, func() bool { return tester.HasExactText("Retry") })
	clickExtension(t, tester, "Retry")
	waitMarket(t, tester, func() bool { return tester.HasExactText("0 extensions") })

	if calls != 2 || tester.HasExactText("Retry") || !tester.HasExactText("No matching extensions") {
		t.Fatalf("retry got %d calls: %v", calls, tester.Texts())
	}
}

// TestMarketListings 本地列表只复用浏览过的市场资料，按包名匹配、按 SemVer 优先级提示更新。
func TestMarketListings(t *testing.T) {
	page, tester := marketTester(t, nil)
	var statuses []extension.Status

	for _, name := range []string{"alpha", "beta", "gamma", "delta"} {
		pkg := extension.Package{Manifest: extension.Manifest{PackageName: "textend-extension-" + name, Name: name, Version: "1.0.0+local"}}
		item := extension.Installation{Release: pkg, Source: extension.Release}

		if name == "delta" {
			item.Development = pkg
			item.Source = extension.Development
		}
		statuses = append(statuses, extension.Status{Installation: item})
	}
	page.host.statuses.Set(statuses)
	tester.Frame()

	if tester.HasExactText("Update to 2.0.0") {
		t.Fatal("unexpected update without marketplace data")
	}
	page.appendResults(marketplace.Page{Items: []marketplace.Listing{
		{Manifest: extension.Manifest{PackageName: "textend-extension-beta", Version: "1.0.0+other"}, Downloads: marketplace.Downloads{Monthly: 20}, PublishedAt: time.Unix(5, 0)},
		{Manifest: extension.Manifest{PackageName: "textend-extension-gamma", Version: "0.9.0"}, Downloads: marketplace.Downloads{Monthly: 0}, PublishedAt: time.Unix(8, 0)},
		{Manifest: extension.Manifest{PackageName: "textend-extension-delta", Version: "2.0.0"}, Downloads: marketplace.Downloads{Monthly: 5}, PublishedAt: time.Unix(6, 0)},
	}})
	checkOrder := func(order marketplace.Sort, want ...string) {
		t.Helper()
		page.order.Set(order)
		tester.Frame()
		var got []string

		for _, status := range page.results() {
			got = append(got, status.Selected().Name)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("order %q = %v, want %v", order, got, want)
		}
	}
	checkOrder(marketplace.MonthlyDownloads, "beta", "delta", "gamma", "alpha")
	checkOrder(marketplace.RecentlyUpdated, "gamma", "delta", "beta", "alpha")
	checkOrder(sortByName, "alpha", "beta", "delta", "gamma")

	for _, label := range tester.Texts() {
		if strings.HasPrefix(label, "Update to ") {
			t.Fatal(label)
		}
	}
}
