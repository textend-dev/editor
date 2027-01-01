package app

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/marketplace"
	"github.com/textend-dev/editor/locales"
)

const extensionRowHeight = 80

const sortByName marketplace.Sort = "name"

// extensionsPage 只保留标签页内的交互状态，安装和运行状态由宿主提供。
type extensionsPage struct {
	host     *extensionHost
	isMarket *ui.Signal[bool]
	market   marketView
	order    *ui.Signal[marketplace.Sort]
	query    *ui.Signal[string]
	scroll   *ui.ScrollState
	sortLast *ui.Signal[[]string]
	install  func(extension.Source)
	actions  func(*ui.Menu, extension.Status)
	visit    func(string)
	remove   func(extension.Status, bool)
	report   func(error)
}

// openExtensions 复用已打开的页面及其分屏，保留空白文档和未保存的内容。
func (app *App) openExtensions(*mygo.Window) error {
	openPage(app, app.newExtensionsPage)
	return nil
}

// newExtensionsPage 新建和恢复标签时共用，页面挂载时再读取最新状态。
func (app *App) newExtensionsPage() *extensionsPage {
	return &extensionsPage{
		host: app.extensions, isMarket: ui.NewSignal(false), market: newMarketView(),
		query: ui.NewSignal(""), scroll: ui.NewScrollState(), order: ui.NewSignal(sortByName),
		sortLast: ui.NewSignalFunc[[]string](nil, slices.Equal),
		install:  app.installExtension, actions: app.extensionMenu, visit: app.visitRepository,
		remove: app.removeExtension, report: app.showExtensionError,
	}
}

func (*extensionsPage) title() string { return locales.ExtensionsTitle() }

// counts 市场显示当前查询的总数，本地计数不随筛选改变。
func (page *extensionsPage) counts() string {
	if page.isMarket.Get() {
		if data := page.market.data.Get(); data != nil {
			return locales.ExtensionsMarketCount(data.Total)
		}
		return ""
	}
	var installed, enabled int

	if page.host != nil {
		statuses := page.host.statuses.Get()
		installed = len(statuses)

		for _, status := range statuses {
			if status.IsEnabled {
				enabled++
			}
		}
	}
	return locales.ExtensionsCount(strconv.Itoa(installed), strconv.Itoa(enabled))
}

// extensionName 入口或清单读取失败时仍能用安装记录中的完整包名找到扩展。
func extensionName(pkg extension.Manifest) string { return cmp.Or(pkg.Name, pkg.PackageName) }

// displayStatus 切换时两个列表立即选中目标版本，加载结果仍由宿主交付。
func (page *extensionsPage) displayStatus(status extension.Status) extension.Status {
	if status.Development.Directory == "" || status.Release.Directory == "" {
		return status
	}
	job := page.host.progress.Get()[status.Selected().PackageName]

	if job == nil {
		return status
	}
	if target := job.operation.switchTarget(); target != "" {
		status.Source = target
		status.HasLoadError = false
	}
	return status
}

// results 只按本地资料筛选排序，市场资料缺失时排在已知数据之后。
func (page *extensionsPage) results() []extension.Status {
	if page.host == nil {
		return nil
	}
	query := strings.ToLower(strings.TrimSpace(page.query.Get()))
	order := page.order.Get()
	known := page.host.listings
	sortLast := page.sortLast.Get()
	var matches, added []extension.Status

	for _, status := range page.host.statuses.Get() {
		status = page.displayStatus(status)
		pkg := status.Selected()
		maintainer := known[pkg.PackageName].Maintainer.Username

		if strings.Contains(strings.ToLower(pkg.Name), query) || strings.Contains(pkg.ID, query) || strings.Contains(pkg.PackageName, query) ||
			strings.Contains(strings.ToLower(pkg.Description), query) || (maintainer != "" && strings.Contains("@"+strings.ToLower(maintainer), query)) {
			if slices.Contains(sortLast, pkg.PackageName) {
				added = append(added, status)
			} else {
				matches = append(matches, status)
			}
		}
	}
	slices.SortStableFunc(matches, func(left, right extension.Status) int {
		first, second := left.Selected(), right.Selected()

		if order != sortByName {
			firstListing, hasFirst := known[first.PackageName]
			secondListing, hasSecond := known[second.PackageName]

			switch {
			case hasFirst && !hasSecond:
				return -1
			case !hasFirst && hasSecond:
				return 1
			case order == marketplace.MonthlyDownloads && firstListing.Downloads.Monthly != secondListing.Downloads.Monthly:
				return cmp.Compare(secondListing.Downloads.Monthly, firstListing.Downloads.Monthly)
			case order == marketplace.RecentlyUpdated && !firstListing.PublishedAt.Equal(secondListing.PublishedAt):
				return secondListing.PublishedAt.Compare(firstListing.PublishedAt)
			}
		}
		return strings.Compare(strings.ToLower(extensionName(first.Manifest)), strings.ToLower(extensionName(second.Manifest)))
	})
	return append(matches, added...)
}

// extensionWidth 取当前分屏的实际宽度，调整分隔线时只更新尺寸和短文案。
type extensionWidth func() float32

func (width extensionWidth) measure(wide, narrow float32) func() float32 {
	return func() float32 {
		if width() < 520 {
			return narrow
		}
		return wide
	}
}

// mount 两个列表共用工具栏，行内布局按所在分屏的宽度调整。
func (page *extensionsPage) mount() ui.Element {
	root := ui.Column().Focusable().Label(locales.ExtensionsTitle).Style(style.Background(style.Palette.Background), style.Overflow(style.Clip), style.FontSize(12), style.TextColor(style.Palette.Text))
	size := root.Size()
	width := extensionWidth(func() float32 { return size.Get().Width })
	return root.Children(func() {
		page.toolbar()
		ui.DynamicOn(page.isMarket.Get, func(isMarket bool) {
			page.searchBar(isMarket)

			if isMarket {
				page.marketList(width)
				return
			}
			results := ui.NewMemoFunc(page.results, slices.Equal[[]extension.Status])
			ui.Show(func() bool { return len(results.Get()) > 0 }, func() {
				list := ui.List(results, func(status extension.Status) string { return status.Selected().PackageName }, func(status extension.Status, row ui.ListRow) {
					page.row(status, page.host.listings[status.Selected().PackageName], row, width)
				}).RowHeight(extensionRowHeight).RowLabel(func(status extension.Status) string { return extensionName(status.Selected().Manifest) }).Style(style.Grow(1), style.Width(style.Fill))
				list.TrackScroll(page.scroll)
			}, page.empty)
		})
	})
}

// isBusy 加载器串行执行操作，等待时仍可查看列表和搜索。
func (page *extensionsPage) isBusy() bool { return page.host == nil || page.host.isBusy.Get() }

// toolbar 选中标签的下方与搜索框相接，安装入口固定在最右侧。
func (page *extensionsPage) toolbar() {
	pageTabs(locales.ExtensionsInstalled, locales.ExtensionsMarket, page.isMarket, func() {
		ui.Row().Label(locales.ExtensionsAdd).Disabled(page.isBusy).FocusRing(false).Style(
			style.Width(controlHeight), style.Height(style.Fill), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center),
			style.BorderWidth(0, 0, 1, 1), style.BorderColor(style.Palette.Border), style.Cursor(style.CursorPointer), style.Hover(style.Background(style.Palette.SurfaceHover)),
			style.FocusVisible(style.TextColor(style.Palette.Accent)),
		).Children(func() { ui.Icon(iconPlus).Style(style.Width(16), style.Height(16)) }).Menu(func(menu *ui.Menu) {
			menu.Item(locales.ExtensionsInstall()).OnClick(func() { page.install(extension.Release) })
			menu.Item(locales.ExtensionsLoadDevelopment()).OnClick(func() { page.install(extension.Development) })
		})
	})
}

// searchBar 排序与安装入口上下对齐，切换列表和改变排序时输入框宽度不变。
func (page *extensionsPage) searchBar(isMarket bool) {
	query, label := page.query, locales.ExtensionsSearch

	if isMarket {
		query, label = page.market.text, locales.ExtensionsMarketSearch
	}
	input := pageSearch(query, label, page.searchChanged, func() {
		ui.Row().Label(locales.ExtensionsSort).FocusRing(false).Menu(page.sortMenu).Style(
			style.Width(controlHeight), style.Height(style.Fill), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center),
			style.Cursor(style.CursorPointer), style.Hover(style.TextColor(style.Palette.Accent)), style.FocusVisible(style.TextColor(style.Palette.Accent)),
		).Children(func() { ui.Icon(iconExtensionSort).Style(style.Width(16), style.Height(16)) })
	})

	if isMarket {
		// npm 的 text 最多 64 个字符，空格和 keywords:textend-extension 占 27 个。
		input.MaxLength(37)
	}
}

// searchChanged 输入和清空搜索共用同一条更新路径。
func (page *extensionsPage) searchChanged() {
	if page.isMarket.Peek() {
		page.market.reset(page.market.query.Peek().WithText(page.market.text.Peek()))
	} else {
		page.scroll.ScrollTo(0, 0)
	}
}

// empty 列表为空时只更新居中的提示文字，保持提示位置不变。
func (page *extensionsPage) empty() {
	ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Text(func() string {
			if page.isMarket.Get() || strings.TrimSpace(page.query.Get()) != "" {
				return locales.ExtensionsNoMatches()
			}
			return locales.ExtensionsEmpty()
		}).Style(style.FontWeight(600))
	})
}
