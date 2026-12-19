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
	"github.com/textend-dev/editor/locales"
)

const (
	extensionInset     = 8
	extensionRowHeight = 80
)

// extensionsPage 只保留标签页内的交互状态，安装和运行状态由宿主提供。
type extensionsPage struct {
	host    *extensionHost
	query   *ui.Signal[string]
	scroll  *ui.ScrollState
	install func(extension.Source)
	actions func(*ui.Menu, extension.Status)
	visit   func(string)
}

// openExtensions 复用已打开的页面及其分屏，保留空白文档和未保存的内容。
func (app *App) openExtensions(*mygo.Window) error {
	openPage(app, app.newExtensionsPage)
	return nil
}

// newExtensionsPage 新建和恢复标签时共用，页面挂载时再读取最新状态。
func (app *App) newExtensionsPage() *extensionsPage {
	return &extensionsPage{
		host:  app.extensions,
		query: ui.NewSignal(""), scroll: ui.NewScrollState(),
		install: app.installExtension, actions: app.extensionMenu, visit: app.visitRepository,
	}
}

func (*extensionsPage) title() string { return locales.ExtensionsTitle() }

// counts 本地计数不随筛选改变。
func (page *extensionsPage) counts() string {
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

// displayStatus 切换时列表立即选中目标版本，加载结果仍由宿主交付。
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

// results 按本地资料筛选并按名称排序。
func (page *extensionsPage) results() []extension.Status {
	if page.host == nil {
		return nil
	}
	query := strings.ToLower(strings.TrimSpace(page.query.Get()))
	var matches []extension.Status

	for _, status := range page.host.statuses.Get() {
		status = page.displayStatus(status)
		pkg := status.Selected()

		if strings.Contains(strings.ToLower(pkg.Name), query) || strings.Contains(pkg.ID, query) || strings.Contains(pkg.PackageName, query) ||
			strings.Contains(strings.ToLower(pkg.Description), query) {
			matches = append(matches, status)
		}
	}
	slices.SortStableFunc(matches, func(left, right extension.Status) int {
		first, second := left.Selected(), right.Selected()

		return strings.Compare(strings.ToLower(extensionName(first.Manifest)), strings.ToLower(extensionName(second.Manifest)))
	})
	return matches
}

// extensionWidth 取当前分屏的实际宽度，调整分隔线时只更新尺寸和短文案。
type extensionWidth func() float32

// measure 与原型共用 520px 的紧凑布局分界。
func (width extensionWidth) measure(wide, narrow float32) func() float32 {
	return func() float32 {
		if width() < 520 {
			return narrow
		}
		return wide
	}
}

// mount 行内布局按所在分屏的宽度调整。
func (page *extensionsPage) mount() ui.Element {
	root := ui.Column().Focusable().Label(locales.ExtensionsTitle).Style(style.Background(style.Palette.Background), style.Overflow(style.Clip), style.FontSize(12), style.TextColor(style.Palette.Text))
	size := root.Size()
	width := extensionWidth(func() float32 { return size.Get().Width })
	return root.Children(func() {
		page.toolbar()
		pageSearch(page.query, locales.ExtensionsSearch, extensionInset, func() { page.scroll.ScrollTo(0, 0) }, nil)
		results := ui.NewMemoFunc(page.results, slices.Equal[[]extension.Status])
		ui.Show(func() bool { return len(results.Get()) > 0 }, func() {
			list := ui.List(results, func(status extension.Status) string { return status.Selected().PackageName }, func(status extension.Status, row ui.ListRow) {
				page.row(status, row, width)
			}).RowHeight(extensionRowHeight).RowLabel(func(status extension.Status) string { return extensionName(status.Selected().Manifest) }).Style(style.Grow(1), style.Width(style.Fill))
			list.TrackScroll(page.scroll)
		}, page.empty)
	})
}

// isBusy 加载器串行执行操作，等待时仍可查看列表和搜索。
func (page *extensionsPage) isBusy() bool { return page.host == nil || page.host.isBusy.Get() }

// toolbar 选中标签的下方与搜索框相接，安装入口固定在最右侧。
func (page *extensionsPage) toolbar() {
	pageTabs(locales.ExtensionsInstalled, extensionInset, func() {
		ui.Row().Label(locales.ExtensionsAdd).Disabled(page.isBusy).Style(
			style.Width(tabRowHeight), style.Height(style.Fill), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center),
			style.BorderWidth(0, 0, 1, 1), style.BorderColor(style.Palette.Border), style.Cursor(style.CursorPointer), style.Hover(style.Background(style.Palette.SurfaceHover)),
		).Children(func() { ui.Icon(iconPlus).Style(style.Width(16), style.Height(16)) }).Menu(func(menu *ui.Menu) {
			menu.Item(locales.ExtensionsInstall()).OnClick(func() { page.install(extension.Release) })
			menu.Item(locales.ExtensionsLoadDevelopment()).OnClick(func() { page.install(extension.Development) })
		})
	})
}

// empty 列表为空时只更新居中的提示文字，保持提示位置不变。
func (page *extensionsPage) empty() {
	ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Text(func() string {
			if strings.TrimSpace(page.query.Get()) != "" {
				return locales.ExtensionsNoMatches()
			}
			return locales.ExtensionsEmpty()
		}).Style(style.FontWeight(600))
	})
}
