// Package marketplace 从 npm 搜索扩展，按页读取发布清单，不执行扩展入口。
package marketplace

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/textend-dev/editor/internal/extension"
)

// Sort 对应 npm Registry 的排序参数。相关性排序省略该参数。
type Sort string

const (
	Relevance        Sort = ""
	MonthlyDownloads Sort = "downloads_monthly"
	WeeklyDownloads  Sort = "downloads_weekly"
	MostDependents   Sort = "dependent_count"
	RecentlyUpdated  Sort = "published_at"
)

// Query 描述一次分页请求。零值从月下载量最高的扩展开始浏览。
type Query struct {
	text       string
	browseSort Sort
	searchSort Sort
	from       int
}

// WithText 从头按相关性搜索，清空搜索词后恢复浏览时的排序。
func (query Query) WithText(text string) Query {
	return Query{text: strings.TrimSpace(text), browseSort: query.browseSort}
}

// WithSort 从第一页开始应用新排序，搜索期间的选择不改变浏览排序。
func (query Query) WithSort(order Sort) Query {
	query.from = 0

	if query.text == "" {
		query.browseSort = order
	} else {
		query.searchSort = order
	}
	return query
}

// Sort 返回当前列表实际使用的排序。
func (query Query) Sort() Sort {
	if query.text != "" {
		return query.searchSort
	}
	return cmp.Or(query.browseSort, MonthlyDownloads)
}

// Page 保留 npm 的结果总数和顺序。最后一页的 Next 为 nil。
type Page struct {
	Items []Listing
	Total int
	Next  *Query
}

// Listing 将确切版本的清单与包级统计和维护人信息放在一起。
type Listing struct {
	extension.Manifest
	PublishedAt time.Time
	Maintainer  Maintainer
	Downloads   Downloads
	Dependents  int64
}

// Maintainer 使用 npm 列表中第一位维护人的用户名和邮箱。
type Maintainer struct {
	Username string `json:"username"`
	Email    string `json:"email"`
}

// Downloads 记录整个包的下载量，包含所有已发布版本。
type Downloads struct {
	Monthly int64 `json:"monthly"`
	Weekly  int64 `json:"weekly"`
}

type registryResult struct {
	Package struct {
		Name        string       `json:"name"`
		Version     string       `json:"version"`
		Date        time.Time    `json:"date"`
		Maintainers []Maintainer `json:"maintainers"`
	} `json:"package"`
	Downloads  Downloads      `json:"downloads"`
	Dependents dependentCount `json:"dependents"`
}

type dependentCount int64

// UnmarshalJSONFrom 处理 npm 同一页中出现的两种 dependents 值，例如 "21" 和 0。
func (count *dependentCount) UnmarshalJSONFrom(decoder *jsontext.Decoder) error {
	return json.UnmarshalDecode(decoder, (*int64)(count), json.StringifyNumbers(decoder.PeekKind() == '"'))
}

// Fetch 只请求当前页，调用方在触底时用 Next 继续。两次请求共用同一个取消信号。
func (query Query) Fetch(ctx context.Context, client *http.Client) (Page, error) {
	params := url.Values{
		"text": {strings.TrimSpace(query.text + " keywords:textend-extension")},
		"size": {"20"},
		"from": {strconv.Itoa(query.from)},
	}

	if order := query.Sort(); order != Relevance {
		params.Set("sort", string(order))
	}
	body, err := get(ctx, client, "https://registry.npmjs.org/-/v1/search?"+params.Encode())

	if err != nil {
		return Page{}, fmt.Errorf("search npm: %w", err)
	}
	var response struct {
		Objects []registryResult `json:"objects"`
		Total   int              `json:"total"`
	}
	err = json.UnmarshalRead(body, &response)
	body.Close()

	if err != nil {
		return Page{}, fmt.Errorf("decode npm search results: %w", err)
	}
	page := Page{Total: response.Total}

	if len(response.Objects) == 0 {
		return page, nil
	}
	page.Items, err = listings(ctx, client, response.Objects)

	if err != nil {
		return Page{}, err
	}

	// from 是 npm 搜索结果的偏移量，与匹配到的扩展清单数无关。
	query.from += len(response.Objects)

	if query.from < page.Total {
		page.Next = &query
	}
	return page, nil
}

// get 只交付成功响应的正文，由读取方关闭。
func get(ctx context.Context, client *http.Client, address string) (io.ReadCloser, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)

	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)

	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("%s: %s", request.URL.Host, response.Status)
	}
	return response.Body, nil
}
