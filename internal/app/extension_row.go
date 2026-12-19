package app

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/locales"
)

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
	ui.Row().Label(label).Disabled(isBusy).PopoverMenuButton(menu, ui.PopoverMenuButtonOptions{
		Open: isOpen, Placement: ui.Placement{Align: style.End},
	}).Style(style.Align(style.Center), style.Gap(4), style.Cursor(style.CursorPointer)).Children(func() {
		ui.Text(label).Style(style.TextColor(color), style.Underline(isOpen), style.Hover(style.Underline(true)))
		dropdownChevron(isOpen.Get)
	})
}

// row 按扩展状态显示管理菜单和进度。
func (page *extensionsPage) row(status extension.Status, row ui.ListRow, width extensionWidth) {
	isBusy := func() bool {
		job := page.host.progress.Get()[status.Selected().PackageName]
		return job != nil && (!status.IsEnabled || !job.canInterrupt())
	}
	menu := func(menu *ui.Menu) {
		if !isBusy() {
			page.actions(menu, status)
		}
	}
	container := ui.Row()
	pkg := status.Selected().Manifest
	container.PopoverMenu(menu)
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
		style.Hover(style.Background(style.Palette.SurfaceHover)),
	).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Justify(style.Center), style.Gap(4),
			style.BorderWidth(1, 0, 0, 0), style.BorderColor(func() style.Color {
				if row.Index() == 0 {
					return style.Transparent
				}
				return style.Palette.Border
			}),
		).Children(func() {
			page.heading(pkg, status, width)
			ui.Text(pkg.Description).TooltipTruncated().Style(style.Width(style.Fill), style.Height(18), style.SingleLine(true))
			ui.Row().Style(style.Width(style.Fill), style.Height(18), style.Align(style.Center), style.Gap(width.measure(16, 10))).Children(func() {
				ui.Box().Style(style.Grow(1))

				page.rowAction(pkg.PackageName, style.End, func(job *extensionJob) {
					switch {
					case job != nil && job.operation == enableExtension:
						page.operationProgress(job, locales.ExtensionsEnabling)
					case job != nil && job.operation == uninstallExtension:
						ui.Text(locales.ExtensionsUninstalling).Style(style.NoShrink(true), style.TextColor(style.Palette.TextMuted))
					default:
						statusButton(status, menu, isBusy)
					}
				})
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
func (page *extensionsPage) rowAction(packageName string, align style.Alignment, render func(*extensionJob)) {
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

		return cancel + measure(locales.ExtensionsEnabling())
	}
	ui.Row().Style(style.MinWidth(width), style.NoShrink(true), style.Justify(align), style.Align(style.Center)).Children(func() {
		ui.DynamicOn(current, render)
	})
}

// operationProgress 启用期间可随时取消。
func (page *extensionsPage) operationProgress(job *extensionJob, label func() string) {
	ui.Row().Style(style.NoShrink(true), style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Text(locales.DialogCancel).OnClick(func() {
			page.host.cancelJob(job)
		}).Style(style.NoShrink(true), style.NoWrap(true), style.TextColor(style.Palette.Accent),
			style.Cursor(style.CursorPointer), style.Hover(style.Underline(true)))
		ui.Text(label).Style(style.TextColor(style.Palette.TextMuted), style.NoWrap(true))
	})
}

// heading 选中开发版时划掉已安装的正式版版本号。
func (page *extensionsPage) heading(pkg extension.Manifest, status extension.Status, width extensionWidth) {
	version := status.Release.Version
	isDevelopment := status.Source == extension.Development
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
		})
	})
}
