package app

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/netimage"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/marketplace"
	"github.com/textend-dev/editor/locales"
)

func extensionLink(label func() string) ui.Element {
	return ui.Text(label).Role(ui.RoleButton).Focusable().FocusRing(false).Style(
		style.NoShrink(true), style.NoWrap(true), style.TextColor(style.Palette.Accent), style.Cursor(style.CursorPointer),
		style.Hover(style.Underline(true)), style.FocusVisible(style.Underline(true)))
}

// statusButton 将箭头锚定在右端。失败只改变状态文字，不覆盖扩展简介。
func statusButton(status extension.Status, menu func(*ui.Menu), isBusy func() bool) {
	label := locales.ExtensionsDisabled
	color := style.Palette.TextMuted

	if status.HasLoadError {
		label, color = locales.ExtensionsFailed, style.Palette.Danger
	} else if status.IsEnabled {
		label, color = locales.ExtensionsEnabled, style.Palette.Text
	}
	isOpen := ui.NewSignal(false)
	button := ui.Row().Label(label).Disabled(isBusy).FocusRing(false).PopoverMenuButton(menu, ui.PopoverMenuButtonOptions{
		Open: isOpen, Placement: ui.Placement{Align: style.End},
	})
	button.Style(style.Align(style.Center), style.Gap(4), style.Cursor(style.CursorPointer)).Children(func() {
		ui.Text(label).Style(style.TextColor(color), style.Underline(func() bool { return isOpen.Get() || button.FocusVisible() }), style.Hover(style.Underline(true)))
		dropdownChevron(isOpen.Get)
	})
}

// row 两个列表共用三行布局和包级进度，管理菜单只属于 Installed。
func (page *extensionsPage) row(status extension.Status, listing marketplace.Listing, row ui.ListRow, width extensionWidth) {
	isMarket := page.isMarket.Peek()
	isBusy := func() bool {
		job := page.host.progress.Get()[status.Selected().PackageName]
		return job != nil && (!status.IsEnabled || !job.canInterrupt())
	}
	menu := func(menu *ui.Menu) {
		if !isBusy() {
			page.actions(menu, status)
		}
	}
	container := ui.Column()
	pkg := listing.Manifest

	if !isMarket {
		pkg = status.Selected().Manifest
		container.PopoverMenu(menu)
	}
	if status.Source != "" && !status.IsEnabled && !status.HasLoadError {
		container.Style(style.TextColor(func() style.Color {
			if page.isEnabling(pkg.PackageName) {
				return style.Palette.Text
			}
			return style.Palette.TextMuted
		}))
	}
	container.Style(
		style.Width(style.Fill), style.Height(extensionRowHeight), style.PaddingX(extensionInset),
		style.Justify(style.Center), style.Gap(4), style.Hover(style.Background(style.Palette.SurfaceHover)),
		style.BorderWidth(1, 0, 0, 0), style.BorderColor(func() style.Color {
			if row.Index() == 0 {
				return style.Transparent
			}
			return style.Palette.Border
		}),
	).Children(func() {
		page.heading(pkg, status, listing, width)
		ui.Text(pkg.Description).TooltipTruncated().Style(style.Width(style.Fill), style.Height(18), style.SingleLine(true))
		related := pkg.Related()
		details := ui.Row().Style(style.Width(style.Fill), style.Height(18), style.Align(style.Center), style.Gap(width.measure(16, 10)))
		details.Children(func() {
			listingMeta(listing, width)

			page.rowAction(pkg.PackageName, style.End, len(related) > 0, func(job *extensionJob) {
				if job == nil && len(related) > 0 {
					ui.Row().Style(style.Grow(1)).Children(func() {
						page.relatedButton(related, details, width)
					})
				}

				switch {
				case job != nil && (job.operation == enableExtension || job.operation == uninstallExtension):
					page.operationProgress(job)
				case !isMarket:
					statusButton(status, menu, isBusy)
				case status.Release.Directory != "":
					extensionLink(locales.DialogUninstall).Disabled(job != nil || page.host == nil).OnClick(func() {
						page.remove(status, false)
					}).Style(style.TextColor(style.Palette.TextMuted))
				default:
					page.downloadButton(listing, installRelease, job, width)
				}
			})
		})
	})
}

// isEnabling 启用结束前保留原启用选择，界面只展示进度。
func (page *extensionsPage) isEnabling(packageName string) bool {
	job := page.host.progress.Get()[packageName]
	return job != nil && job.operation == enableExtension
}

// rowAction 按当前语言预留取消和进度文字的宽度。只有该包的任务变化时才更换按钮。
func (page *extensionsPage) rowAction(packageName string, align style.Alignment, hasRelated bool, render func(*extensionJob)) {
	current := func() *extensionJob {
		if page.host == nil {
			return nil
		}
		return page.host.progress.Get()[packageName]
	}
	width := func() float32 {
		font := style.FontSize(12)
		measure := func(text string) float32 { return ui.ShapeText(text, font, 0).Width }
		cancel := measure(locales.DialogCancel()) + 8

		if align == style.Start {
			return cancel + measure(locales.ExtensionsUpdating())
		}
		progress := cancel + max(measure(locales.ExtensionsInstalling()), measure(locales.ExtensionsEnabling()))

		if hasRelated {
			// 状态菜单在文字右侧留出 4px 间距和 12px 箭头。
			status := max(measure(locales.ExtensionsFailed()), measure(locales.ExtensionsEnabled()), measure(locales.ExtensionsDisabled())) + 16
			return max(progress, measure(locales.ExtensionsRelated())+8+status)
		}
		return progress
	}
	ui.Row().Style(style.MinWidth(width), style.NoShrink(true), style.Justify(align), style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.DynamicOn(current, render)
	})
}

// operationProgress 启用期间可随时取消。安装和更新开始写盘后隐藏取消入口，保留原位。
func (page *extensionsPage) operationProgress(job *extensionJob) {
	label := locales.ExtensionsInstalling

	switch job.operation {
	case enableExtension:
		label = locales.ExtensionsEnabling
	case updateRelease:
		label = locales.ExtensionsUpdating
	case uninstallExtension:
		ui.Text(locales.ExtensionsUninstalling).Style(style.NoShrink(true), style.TextColor(style.Palette.TextMuted))
		return
	}
	ui.Row().Style(style.NoShrink(true), style.Align(style.Center), style.Gap(8)).Children(func() {
		isLocked := func() bool {
			page.host.progress.Get()
			return job.cancel == nil
		}
		extensionLink(locales.DialogCancel).Disabled(isLocked).AccessHidden(isLocked).OnClick(func() {
			page.host.cancelJob(job)
		}).Style(style.Opacity(func() float32 {
			if isLocked() {
				return 0
			}
			return 1
		}))
		ui.Text(label).Style(style.TextColor(style.Palette.TextMuted), style.NoWrap(true))
	})
}

// downloadButton 两个列表按同一包名显示下载和写盘进度。
func (page *extensionsPage) downloadButton(listing marketplace.Listing, operation extensionOperation, job *extensionJob, width extensionWidth) {
	if job != nil && job.operation == operation {
		page.operationProgress(job)
		return
	}
	label := locales.ExtensionsInstallRelease

	if operation == updateRelease {
		label = func() string {
			if width() < 390 {
				return locales.ExtensionsUpdate()
			}
			return locales.ExtensionsUpdateTo(listing.Version)
		}
	}
	button := extensionLink(label).Disabled(job != nil || page.host == nil).OnClick(func() {
		page.host.download(page.market.client, listing, operation, page.report)
	})

	if operation == updateRelease {
		button.Tooltip(locales.ExtensionsUpdateTo(listing.Version))
	}
}

// heading 选中开发版时不提示更新。市场始终显示该包的已发布版本。
func (page *extensionsPage) heading(pkg extension.Manifest, status extension.Status, listing marketplace.Listing, width extensionWidth) {
	isMarket := page.isMarket.Peek()
	version := status.Release.Version
	isDevelopment := !isMarket && status.Source == extension.Development
	hasUpdate := status.CanUpdate(listing.Manifest)

	if isMarket && status.Source != extension.Release {
		version = listing.Version
	}
	ui.Row().Style(style.Width(style.Fill), style.Height(18), style.Align(style.Center), style.Gap(width.measure(16, 10)), style.Overflow(style.Clip)).Children(func() {
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(func() float32 {
			if width() < 350 {
				return 4
			}
			if width() < 520 {
				return 6
			}
			return 8
		}), style.Overflow(style.Clip)).Children(func() {
			name := ui.Text(extensionName(pkg)).TooltipTruncated().Style(style.FontSize(14), style.FontWeight(600), style.SingleLine(true))

			if pkg.Repository != "" {
				name.OnClick(func() { page.visit(pkg.Repository) }).Style(style.Cursor(style.CursorPointer), style.Hover(style.Underline(true)))
			}
			if version != "" {
				ui.Text(version).Style(style.NoShrink(true), style.TextColor(style.Palette.TextMuted), style.Strikethrough(isDevelopment))
			}
			if isDevelopment {
				ui.Text(locales.ExtensionsDevelopment).Style(style.NoShrink(true), style.FontWeight(500), style.TextColor(style.Palette.Text))
			}
			if isMarket && status.Source == extension.Release && (status.HasLoadError || !status.IsEnabled) {
				ui.Show(func() bool { return !page.isEnabling(pkg.PackageName) }, func() {
					if status.HasLoadError {
						ui.Text(locales.ExtensionsFailed).TooltipTruncated().Style(style.SingleLine(true), style.TextColor(style.Palette.Danger))
					} else {
						ui.Text(locales.ExtensionsDisabled).TooltipTruncated().Style(style.SingleLine(true), style.TextColor(style.Palette.TextMuted))
					}
				})
			}
			if hasUpdate {
				page.rowAction(pkg.PackageName, style.Start, false, func(job *extensionJob) {
					page.downloadButton(listing, updateRelease, job, width)
				})
			}
		})

		if listing.PackageName != "" {
			locale := i18n.Locale()
			number := func(value int64) string { return i18n.FormatNumber(locale, value, i18n.NumberOptions{}) }
			monthly := number(listing.Downloads.Monthly)
			stats := locales.ExtensionsDownloadStats(monthly, number(listing.Downloads.Weekly), number(listing.Dependents))
			ui.Row().Tooltip(stats).Style(style.NoShrink(true), style.Gap(4), style.Align(style.Center), style.TextColor(style.Palette.TextMuted)).Children(func() {
				ui.Text(monthly)
				ui.Icon(iconExtensionDownload).Style(style.Width(14), style.Height(14))
			})
		}
	})
}

// listingMeta 两个列表都使用 npm 返回的首位维护人和发布时间，较窄的分屏缩短日期。
func listingMeta(listing marketplace.Listing, width extensionWidth) {
	ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(width.measure(8, 6)), style.Align(style.Center), style.TextColor(style.Palette.TextMuted), style.Overflow(style.Clip)).Children(func() {
		owner := listing.Maintainer

		if owner.Username != "" {
			ui.Row().Tooltip("@"+owner.Username).Style(style.MinWidth(0), style.Gap(4), style.Align(style.Center)).Children(func() {
				maintainerAvatar(owner)
				ui.Text(owner.Username).Style(style.SingleLine(true))
			})
		}
		if listing.PublishedAt.IsZero() {
			return
		}
		if owner.Username != "" {
			ui.Text("·")
		}
		published := listing.PublishedAt.Local()
		days := int(time.Since(published).Hours() / 24)
		ui.Text(func() string {
			if width() < 520 {
				return i18n.FormatRelativeTime(i18n.Locale(), -float64(days), i18n.RelativeDay, i18n.RelativeTimeOptions{Auto: true, Style: i18n.RelativeNarrow})
			}
			return locales.ExtensionsUpdated(i18n.FormatRelativeTime(i18n.Locale(), -float64(days), i18n.RelativeDay, i18n.RelativeTimeOptions{Auto: true}))
		}).Tooltip(locales.ExtensionsReleaseDate(listing.Version, published.Format(time.DateOnly))).Style(style.NoShrink(true))
	})
}

// maintainerAvatar 仅发送规范化邮箱的摘要，头像到达前由 MyGo 绘制姓名首字母。
func maintainerAvatar(owner marketplace.Maintainer) {
	var avatar ui.Reader[ui.ImageSource]

	if email := strings.TrimSpace(owner.Email); email != "" {
		hash := sha256.Sum256([]byte(strings.ToLower(email)))
		avatar = netimage.Load(fmt.Sprintf("https://gravatar.com/avatar/%x?s=48&d=identicon", hash))
	}
	ui.Dynamic(func() {
		var photo *ui.Bitmap

		if avatar != nil {
			photo, _ = avatar.Get().(*ui.Bitmap)
		}
		ui.Avatar(owner.Username, photo).Style(style.Width(16), style.Height(16), style.Radius(8))
	})
}
