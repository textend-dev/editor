package app

import (
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/marketplace"
	"github.com/textend-dev/editor/locales"
)

func (page *extensionsPage) relatedButton(names []string, details ui.Element, width extensionWidth) {
	open := ui.NewSignal(false)

	if !page.isMarket.Peek() {
		// 新装项可能排在当前行前面。浮层关闭后再排序，避免下一次点击落在别的操作上。
		ui.Watch(open.Get, func(isOpen, _ bool) {
			if !isOpen {
				return
			}
			var pending []string

			for _, name := range names {
				if page.installedPackage(name).Source == "" {
					pending = append(pending, name)
				}
			}
			page.sortLast.Set(pending)
			ui.OnCleanup(func() { page.sortLast.Set(nil) })
		})
	}

	button := extensionLink(locales.ExtensionsRelated).Disabled(page.host == nil).KeepFocus().OnClick(func() {
		open.Set(!open.Peek())
	}).Style(style.When(open, style.Underline(true)))

	// 窄分屏内靠整行右缘展开，避免浮层盖住相邻分屏。
	ui.DynamicOn(func() bool { return width() < 426 }, func(narrow bool) {
		anchor := button

		if narrow {
			anchor = details
		}
		ui.Popover(anchor, open, func(panel ui.Element) {
			panel.Label(locales.ExtensionsRelatedTitle).Focusable().FocusRing(false).KeepFocus().AutoFocus().OnFocusLeave(func() { open.Set(false) }).Style(
				style.Width(func() float32 { return min(320, width()-2*pageInset) }), style.MaxHeight(320),
				style.Radius(0), style.Padding(0), style.Gap(0), style.FontSize(12), style.TextColor(style.Palette.Text))
			ui.Row().Style(style.Width(style.Fill), style.Height(controlHeight), style.NoShrink(true), style.Align(style.Center),
				style.PaddingX(pageInset), style.BorderWidth(0, 0, 1, 0), style.BorderColor(style.Palette.Border)).Children(func() {
				ui.Text(locales.ExtensionsRelatedTitle).Style(style.FontWeight(600))
			})
			ui.ScrollView().Style(style.Width(style.Fill), style.Padding(0)).Children(func() {
				page.relatedList(names)
			})
		}, ui.Placement{Align: style.End})
	})
}

// 配套清单没有 npm 搜索统计，只在本页复用，不进入安装列表的排序和更新判断。
func (page *extensionsPage) relatedManifest(name string) extension.Manifest {
	if listing, ok := page.host.listings[name]; ok {
		return listing.Manifest
	}
	return page.market.related[name]
}

func (page *extensionsPage) relatedList(names []string) {
	client := page.market.client
	batch := ui.NewAsyncFunc(func() []string {
		var missing []string

		for _, name := range names {
			if page.relatedManifest(name).PackageName == "" && page.installedPackage(name).Source == "" {
				missing = append(missing, name)
			}
		}
		return missing
	}, func(ctx context.Context, missing []string) (map[string]extension.Manifest, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return marketplace.Related(ctx, client, missing)
	}, slices.Equal)

	for _, name := range names {
		ui.DynamicOn(func() extension.Status { return page.installedPackage(name) }, func(status extension.Status) {
			if status.Source != "" {
				page.relatedRow(status.Selected().Manifest, status)
				return
			}
			loading := func() { relatedPlaceholder(name, locales.ExtensionsLoading, nil) }
			ui.Loading(loading, func() {
				ui.Dynamic(func() {
					var manifests map[string]extension.Manifest

					if pkg := page.relatedManifest(name); pkg.PackageName != "" {
						page.relatedRow(pkg, status)
					} else if batch.Err() != nil {
						relatedPlaceholder(name, locales.ExtensionsRetry, func() { ui.Refresh(batch) })
					} else if ui.IsPending(func() { manifests = batch.Get() }) {
						loading()
					} else if pkg, ok := manifests[name]; ok {
						page.market.related[name] = pkg
						page.relatedRow(pkg, status)
					} else {
						relatedPlaceholder(name, locales.ExtensionsUnavailable, nil)
					}
				})
			})
		})
	}
}

func relatedLine(name, packageName string, content func()) {
	ui.Row().Style(style.Width(style.Fill), style.Height(controlHeight), style.NoShrink(true), style.PaddingX(pageInset),
		style.Align(style.Center), style.Gap(8), style.Hover(style.Background(style.Palette.SurfaceHover))).Children(func() {
		ui.Text(name).Tooltip(packageName).Style(style.SingleLine(true))
		content()
	})
}

func relatedPlaceholder(name string, label func() string, retry func()) {
	relatedLine(name, name, func() {
		ui.Box().Style(style.Grow(1))

		if retry != nil {
			extensionLink(label).OnClick(retry)
		} else {
			ui.Text(label).Style(style.NoShrink(true), style.TextColor(style.Palette.TextMuted))
		}
	})
}

func (page *extensionsPage) relatedRow(pkg extension.Manifest, status extension.Status) {
	relatedLine(extensionName(pkg), pkg.PackageName, func() {
		version := pkg.Version

		if status.Source == extension.Development {
			version = locales.ExtensionsDevelopment()
		}
		ui.Text(version).Style(style.NoShrink(true), style.TextColor(style.Palette.TextMuted))
		ui.Box().Style(style.Grow(1))
		page.rowAction(pkg.PackageName, style.End, false, func(job *extensionJob) {
			switch {
			case job != nil && (job.operation == enableExtension || job.operation == updateRelease || job.operation == uninstallExtension):
				page.operationProgress(job)
			case status.Source == "":
				page.downloadButton(marketplace.Listing{Manifest: pkg}, installRelease, job, nil)
			case status.IsEnabled && !status.HasLoadError:
				ui.Text(locales.ExtensionsEnabled).Style(style.TextColor(style.Palette.TextMuted))
			default:
				label := locales.ExtensionsEnable

				if status.IsEnabled {
					label = locales.DialogReload
				}
				extensionLink(label).Disabled(job != nil).OnClick(func() {
					if status.IsEnabled {
						page.host.run(pkg.PackageName, reloadExtension, reloadAction(pkg.PackageName), page.report)
					} else {
						page.host.enable(pkg.PackageName, page.report)
					}
				})
			}
		})
	})
}
