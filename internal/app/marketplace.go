package app

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/marketplace"
	"github.com/textend-dev/editor/locales"
)

// marketView 保留当前搜索条件、已展示的结果和滚动位置。请求只属于本次挂载。
type marketView struct {
	text    *ui.Signal[string]
	query   *ui.Signal[marketplace.Query]
	data    *ui.Signal[*marketplace.Page]
	related map[string]extension.Manifest
	scroll  *ui.ScrollState
	client  *http.Client
}

// newMarketView 打开 Installed 时只准备本地状态，不请求市场。
func newMarketView() marketView {
	return marketView{
		text:    ui.NewSignal(""),
		query:   ui.NewSignal(marketplace.Query{}),
		data:    ui.NewSignal[*marketplace.Page](nil),
		related: make(map[string]extension.Manifest),
		scroll:  ui.NewScrollState(),
		client:  http.DefaultClient,
	}
}

// reset 保留输入框及其焦点，只替换查询和列表。
func (market *marketView) reset(query marketplace.Query) {
	if market.query.Peek() == query {
		return
	}
	market.scroll.ScrollTo(0, 0)
	market.data.Set(nil)
	market.query.Set(query)
}

// marketList 切换搜索词或排序时释放旧请求，切回已加载的列表时从原位置继续。
func (page *extensionsPage) marketList(width extensionWidth) {
	market := &page.market
	ui.DynamicOn(market.query.Get, func(query marketplace.Query) {
		var first *marketplace.Query

		if market.data.Peek() == nil {
			first = &query
		}
		request := ui.NewSignal(first)
		ui.Show(func() bool { return market.data.Get() != nil }, func() {
			if len(market.data.Peek().Items) == 0 {
				page.empty()
				return
			}
			items := func() []marketplace.Listing { return market.data.Get().Items }
			list := ui.List(items, func(item marketplace.Listing) string { return item.PackageName }, func(item marketplace.Listing, row ui.ListRow) {
				ui.DynamicOn(func() extension.Status { return page.installedPackage(item.PackageName) }, func(status extension.Status) {
					page.row(status, item, row, width)
				})
			}).RowHeight(extensionRowHeight).Overscan(0).RowLabel(func(item marketplace.Listing) string { return item.Name }).
				Style(style.Grow(1), style.Width(style.Fill))
			list.TrackScroll(market.scroll)
			// 追加结果后仍可能不足一屏，等布局完成再判断是否还在底部。
			ui.AfterFrame(func() {
				if list.AtEnd() && request.Peek() == nil {
					request.Set(market.data.Peek().Next)
				}
			})
		})
		ui.DynamicOn(request.Get, func(next *marketplace.Query) {
			if next == nil {
				return
			}
			page.loadMarketPage(next, request)
		})
	})
}

// loadMarketPage 在视图卸载或请求改变时取消查询。翻页期间保持原列表可见。
func (page *extensionsPage) loadMarketPage(query *marketplace.Query, request *ui.Signal[*marketplace.Query]) {
	market := &page.market
	isFirstPage := market.data.Peek() == nil
	ui.Errored(marketError, func() {
		ui.Loading(func() {
			if isFirstPage {
				ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text(locales.ExtensionsLoading).Style(style.TextColor(style.Palette.TextMuted))
				})
			}
		}, func() {
			batch := ui.NewAsync[struct{}](nil, func(ctx context.Context, _ struct{}) (marketplace.Page, error) {
				// 输入停顿后再搜索。浏览、切换排序和翻页直接请求。
				if isFirstPage && query.Sort() == marketplace.Relevance {
					select {
					case <-ctx.Done():
						return marketplace.Page{}, ctx.Err()
					case <-time.After(300 * time.Millisecond):
					}
				}
				ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				return query.Fetch(ctx, market.client)
			})
			ui.WatchFunc(batch.Get, func(result, _ marketplace.Page) {
				request.Set(page.appendResults(result))
			}, nil)
		})
	})
}

// appendResults 只接收当前查询的结果。整页均未匹配到有效清单时，继续读取下一页。
func (page *extensionsPage) appendResults(result marketplace.Page) *marketplace.Query {
	if len(result.Items) == 0 && result.Next != nil {
		return result.Next
	}
	if page.host != nil {
		for _, item := range result.Items {
			page.host.listings[item.PackageName] = item
		}
	}
	if previous := page.market.data.Peek(); previous != nil {
		result.Items = append(previous.Items, result.Items...)
	}
	page.market.data.Set(&result)
	return nil
}

// marketError 重试本次请求，保留已经加载的列表。
func marketError(err error, retry func()) {
	ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center), style.PaddingY(8), style.Gap(8)).Children(func() {
		ui.Text(locales.ExtensionsMarketError).Tooltip(err.Error()).Style(style.TextColor(style.Palette.Danger))
		ui.Text(locales.ExtensionsRetry).OnClick(retry).Style(style.Cursor(style.CursorPointer), style.TextColor(style.Palette.Accent), style.Hover(style.Underline(true)))
	})
}

// installedPackage 只在可见行按完整包名读取最新安装状态。
func (page *extensionsPage) installedPackage(packageName string) extension.Status {
	if page.host != nil {
		for _, status := range page.host.statuses.Get() {
			if status.Selected().PackageName == packageName {
				return page.displayStatus(status)
			}
		}
	}
	return extension.Status{}
}

// sortMenu 只在搜索时列出相关性，名称排序只属于本地列表。
func (page *extensionsPage) sortMenu(menu *ui.Menu) {
	isMarket := page.isMarket.Peek()
	order := page.order.Peek()

	if isMarket {
		order = page.market.query.Peek().Sort()
	}
	option := func(value marketplace.Sort, label string) {
		menu.Item(label).Radio(value == order).OnClick(func() {
			if isMarket {
				page.market.reset(page.market.query.Peek().WithSort(value))
			} else if value != order {
				page.scroll.ScrollTo(0, 0)
				page.order.Set(value)
			}
		})
	}

	if !isMarket {
		option(sortByName, locales.ExtensionsSortName())
	} else if strings.TrimSpace(page.market.text.Peek()) != "" {
		option(marketplace.Relevance, locales.ExtensionsSortRelevance())
	}
	option(marketplace.MonthlyDownloads, locales.ExtensionsSortMonthly())

	if isMarket {
		option(marketplace.WeeklyDownloads, locales.ExtensionsSortWeekly())
		option(marketplace.MostDependents, locales.ExtensionsSortDependents())
	}
	option(marketplace.RecentlyUpdated, locales.ExtensionsSortUpdated())
}
