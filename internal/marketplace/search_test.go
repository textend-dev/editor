package marketplace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

// RoundTrip 在测试里截取真实构造的 HTTP 请求，不访问公网。
func (send transport) RoundTrip(request *http.Request) (*http.Response, error) {
	return send(request)
}

// reply 用给定的状态和正文模拟 Registry 或 Combine 响应。
func reply(status int, body string) (*http.Response, error) {
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

// TestQuery 验证五种排序、清空搜索词恢复浏览排序，以及空页只请求 npm。
func TestQuery(t *testing.T) {
	browse := Query{}.WithSort(WeeklyDownloads)
	search := browse.WithText("  C++ & 中文  ")
	sorted := search.WithSort(RecentlyUpdated)

	for _, test := range []struct {
		query Query
		text  string
		sort  string
	}{
		{Query{}, "keywords:textend-extension", "downloads_monthly"},
		{browse, "keywords:textend-extension", "downloads_weekly"},
		{search, "C++ & 中文 keywords:textend-extension", ""},
		{search.WithSort(MostDependents), "C++ & 中文 keywords:textend-extension", "dependent_count"},
		{sorted, "C++ & 中文 keywords:textend-extension", "published_at"},
		{sorted.WithText("Git"), "Git keywords:textend-extension", ""},
		{sorted.WithText("  "), "keywords:textend-extension", "downloads_weekly"},
	} {
		calls := 0
		client := &http.Client{Transport: transport(func(request *http.Request) (*http.Response, error) {
			calls++
			params := request.URL.Query()

			if request.Method != "GET" || request.URL.Scheme != "https" || request.URL.Host != "registry.npmjs.org" || request.URL.Path != "/-/v1/search" {
				t.Fatalf("unexpected request: %s %s", request.Method, request.URL)
			}
			if params.Get("size") != "20" || params.Get("from") != "0" || params.Get("text") != test.text ||
				params.Get("sort") != test.sort || params.Has("sort") != (test.sort != "") {
				t.Errorf("params = %v, want text %q, sort %q", params, test.text, test.sort)
			}
			return reply(200, `{"objects":[],"total":0}`)
		})}
		page, err := test.query.Fetch(t.Context(), client)

		if err != nil || calls != 1 || len(page.Items) != 0 || page.Total != 0 || page.Next != nil {
			t.Fatalf("empty page = %+v, requests = %d, err = %v", page, calls, err)
		}
	}
}

// TestPagination 模拟触底前后的两页，整页和单条都只发一次 Combine 请求。
func TestPagination(t *testing.T) {
	query := Query{}.WithText("git").WithSort(MostDependents)

	for _, offset := range []int{0, 20} {
		var objects, paths, manifests []string

		for index := offset; index < min(offset+20, 21); index++ {
			name := "textend-extension-git-" + strconv.Itoa(index)
			objects = append(objects, fmt.Sprintf(`{"package":{"name":%q,"version":"1.0.0"}}`, name))
			paths = append(paths, "npm/"+name+"@1.0.0/package.json")
			manifests = append(manifests, fmt.Sprintf(`{"name":%q,"version":"1.0.0","exports":"./git.ts","textend":{"id":"git","name":"Git %d"}}`, name, index))
		}
		slices.Reverse(manifests)
		calls := 0
		client := &http.Client{Transport: transport(func(request *http.Request) (*http.Response, error) {
			calls++

			if calls == 1 {
				params := request.URL.Query()

				if params.Get("from") != strconv.Itoa(offset) || params.Get("sort") != "dependent_count" || params.Get("text") != "git keywords:textend-extension" {
					t.Fatalf("page starts at %d: %s", offset, request.URL)
				}
				return reply(200, `{"total":21,"objects":[`+strings.Join(objects, ",")+`]}`)
			}
			if want := "https://cdn.jsdelivr.net/combine/" + strings.Join(paths, ","); request.URL.String() != want {
				t.Fatalf("Combine URL = %s, want %s", request.URL, want)
			}
			return reply(200, strings.Join(manifests, "\n\n"))
		})}
		page, err := query.Fetch(t.Context(), client)

		if err != nil || calls != 2 || page.Total != 21 || len(page.Items) != len(objects) {
			t.Fatalf("offset %d: %d items, total %d, %d requests, err = %v", offset, len(page.Items), page.Total, calls, err)
		}

		for index, item := range page.Items {
			if want := fmt.Sprintf("Git %d", offset+index); item.Name != want {
				t.Fatalf("item %d = %q, want %q", index, item.Name, want)
			}
		}
		if offset == 0 {
			if page.Next == nil || page.Next.WithText("new").from != 0 || page.Next.WithSort(WeeklyDownloads).from != 0 {
				t.Fatal("missing next page or changed query did not reset offset")
			}
			query = *page.Next
		} else if page.Next != nil {
			t.Fatalf("unexpected page after final item: %+v", page.Next)
		}
	}
}

// TestListings 只关联包名与版本都一致的清单，验证被跳过的条目仍计入 npm 的偏移量。
func TestListings(t *testing.T) {
	const registry = `{"total":5,"objects":[
		{"package":{"name":"@textend/extension-git","version":"1.2.3","date":"2026-01-02T03:04:05.000Z",
			"maintainers":[{"username":"first","email":"first@example.org"},{"username":"second"}]},
			"downloads":{"monthly":123,"weekly":45},"dependents":"7","updated":"2026-01-03T00:00:00Z"},
		{"package":{"name":"textend-extension-git","version":"1.2.3"},"dependents":0},
		{"package":{"name":"textend-extension-theme","version":"1.0.0"}},
		{"package":{"name":"textend-extension-test","version":"1.0.0"}}
	]}`
	const combined = `
		{"name":"textend-extension-git","version":"1.2.3","textend":{"id":"git","name":"Old","name":"Third party"}}
		{"name":"textend-extension-theme","version":"1.0.1","textend":{"id":"theme","name":"Wrong version"},"exports":"./index.ts"}
		{"name":"textend-extension-other","version":"1.0.0","textend":{"id":"other","name":"Wrong package"},"exports":"./index.ts"}
		{"name":"textend-extension-test","version":"1.0.0"}
		{"name":"textend-extension-test","version":"1.0.0","textend":{"id":"test","name":"Test"},"exports":"./view.tsx"}
		{"name":"@textend/extension-git","version":"1.2.3","textend":{"id":"git","name":"Git 工具"},
		 "exports":{".":"./src/index.ts"},"description":"Git tools."}`
	client := &http.Client{Transport: transport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host == "registry.npmjs.org" {
			return reply(200, registry)
		}
		if !strings.HasPrefix(request.URL.Path, "/combine/npm/@textend/extension-git@1.2.3/package.json,npm/textend-extension-git@1.2.3/package.json,") {
			t.Fatalf("unexpected Combine path: %s", request.URL)
		}
		return reply(200, combined)
	})}
	page, err := Query{}.Fetch(t.Context(), client)

	if err != nil || len(page.Items) != 2 || page.Total != 5 || page.Next == nil || page.Next.from != 4 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	git, other := page.Items[0], page.Items[1]

	if git.Name != "Git 工具" || git.Entry != "src/index.ts" || git.Description != "Git tools." || git.Downloads != (Downloads{Monthly: 123, Weekly: 45}) || git.Dependents != 7 ||
		git.Maintainer != (Maintainer{Username: "first", Email: "first@example.org"}) || !git.PublishedAt.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("incorrect listing: %+v", git)
	}
	if other.Name != "Third party" || other.Entry != "index.ts" || other.Description != "" || other.Maintainer != (Maintainer{}) || other.Dependents != 0 {
		t.Fatalf("incorrect third-party listing: %+v", other)
	}
}

func TestRelated(t *testing.T) {
	const combined = `
		{"name":"textend-extension-html","version":"1.3.1","textend":{"id":"html","name":"HTML"}}
		{"name":"@textend/extension-other","version":"1.0.0","textend":{"id":"other","name":"Other"}}
		{"name":"textend-extension-invalid","version":"1.0.0"}
		{"name":"@textend/extension-css","version":"0.1.0","textend":{"id":"css","name":"CSS"}}`
	names := []string{"@textend/extension-css", "textend-extension-html", "textend-extension-invalid"}
	calls := 0
	client := &http.Client{Transport: transport(func(request *http.Request) (*http.Response, error) {
		calls++
		const want = "https://cdn.jsdelivr.net/combine/npm/@textend/extension-css@latest/package.json,npm/textend-extension-html@latest/package.json,npm/textend-extension-invalid@latest/package.json"

		if request.URL.String() != want {
			t.Fatalf("Combine URL = %s, want %s", request.URL, want)
		}
		return reply(200, combined)
	})}

	if _, err := Related(t.Context(), client, nil); err != nil || calls != 0 {
		t.Fatalf("empty request: %d calls, err = %v", calls, err)
	}
	manifests, err := Related(t.Context(), client, names)

	if err != nil || calls != 1 || len(manifests) != 2 || manifests[names[0]].Version != "0.1.0" || manifests[names[1]].Name != "HTML" {
		t.Fatalf("related = %+v, %d calls, err = %v", manifests, calls, err)
	}
}

// TestFetchErrors HTTP 失败、响应截断和请求取消均交给调用方处理，不发起逐包请求。
func TestFetchErrors(t *testing.T) {
	const registry = `{"total":1,"objects":[{"package":{"name":"textend-extension-git","version":"1.0.0"}}]}`

	for _, test := range []struct {
		request int
		status  int
		body    string
		want    string
	}{
		{1, 429, "", "429"},
		{1, 200, `{"objects":`, "npm"},
		{2, 503, "", "503"},
		{2, 200, `{"name":`, "jsDelivr"},
		{2, 0, "", "canceled"},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		client := &http.Client{Transport: transport(func(request *http.Request) (*http.Response, error) {
			calls++

			if calls < test.request {
				return reply(200, registry)
			}
			if test.status == 0 {
				cancel()
				return nil, request.Context().Err()
			}
			return reply(test.status, test.body)
		})}
		_, err := Query{}.Fetch(ctx, client)
		cancel()

		if calls != test.request || err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("expected %q on request %d, got %v after %d requests", test.want, test.request, err, calls)
		}
		if test.status == 0 && !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation lost: %v", err)
		}
	}
}
