package app

import (
	"errors"
	"io/fs"
	"os/exec"
	"slices"
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/language"
	"github.com/textend-dev/editor/locales"
)

// serverLabel 同一文档的多个服务器可能使用相同的启动命令。
func serverLabel(server *language.Connection, servers []*language.Connection) string {
	name := server.Name()

	for _, other := range servers {
		if other != server && other.Name() == name {
			return name + " (" + server.Section() + ")"
		}
	}
	return name
}

// serverIssue 只保存影响当前提示的内容，移动光标时不重建浮层。
type serverIssue struct {
	server       *language.Connection
	name         string
	reason       string
	hasCrashed   bool
	isRestarting bool
}

// serverIssues 只列出焦点文档需要用户处理的异常。
func (app *App) serverIssues() []serverIssue {
	app.window.revision.Get()
	servers := app.documentServers()
	var issues []serverIssue

	for _, server := range servers {
		err := server.Failure()

		if err == nil {
			continue
		}
		issue := serverIssue{
			server: server, name: serverLabel(server, servers),
			hasCrashed: server.Crashed(), isRestarting: server.Restarting(),
		}

		switch {
		case issue.hasCrashed:
			issue.reason = locales.ServerCrashLimit()
		case errors.Is(err, exec.ErrNotFound), errors.Is(err, fs.ErrNotExist):
			issue.reason = locales.ServerNotFound()
		default:
			issue.reason = err.Error()
		}
		issues = append(issues, issue)
	}
	return issues
}

// serverSummary 只在所有异常项都在重试时替换错误摘要。
func serverSummary(issues []serverIssue, isBusy bool) string {
	switch {
	case len(issues) == 0:
		return ""
	case isBusy && len(issues) > 1:
		return locales.ServerRestartingMany()
	case isBusy:
		return locales.ServerRestartingOne(issues[0].name)
	case len(issues) > 1:
		return locales.ServerFailures(strconv.Itoa(len(issues)))
	case issues[0].hasCrashed:
		return locales.ServerStopped(issues[0].name)
	default:
		return locales.ServerFailed(issues[0].name)
	}
}

// serverStatus 使用右侧状态项剩下的空间。放不下省略号时只显示警告图标。
func (app *App) serverStatus() {
	const iconWidth = 14
	const gap = 6
	const buttonWidth = 2*tabLabelPadding + iconWidth
	slot := ui.Row().Style(style.Width(0), style.Grow(1), style.MinWidth(buttonWidth), style.Height(style.Fill))
	size := slot.Size()
	issues := ui.NewMemoFunc(app.serverIssues, slices.Equal)
	hasIssues := func() bool { return len(issues.Get()) != 0 }
	isOpen := func() bool { return app.window.overlay.Get() == overlayServers }
	ui.Watch(hasIssues, func(isVisible, _ bool) {
		if !isVisible && app.window.overlay.Peek() == overlayServers {
			app.closeOverlay()
		}
	})
	slot.Children(func() {
		ui.Show(hasIssues, func() {
			minWidth := float32(buttonWidth + gap + pickerLabelWidth("…"))
			isBusy := func() bool {
				return !slices.ContainsFunc(issues.Get(), func(issue serverIssue) bool { return !issue.isRestarting })
			}
			label := func() string { return serverSummary(issues.Get(), isBusy()) }
			button := ui.Row().Role(ui.RoleButton).Label(label).Tooltip(label).OnClick(func() {
				app.toggleStatusPicker(overlayServers)
			}).Style(
				style.Height(style.Fill), style.Align(style.Center), style.PaddingX(tabLabelPadding), style.Gap(gap),
				style.Cursor(style.CursorPointer), style.TextColor(style.Palette.Danger), style.FontSize(12),
				style.When(isBusy, style.TextColor(style.Palette.TextMuted)),
				style.Hover(style.Background(style.Palette.SurfaceHover)),
				style.When(isOpen, style.Background(style.Palette.Background)),
			).Children(func() {
				ui.Icon(iconWarning).Style(style.Size(iconWidth, iconWidth), style.NoShrink(true))
				ui.Show(func() bool { return size.Get().Width >= minWidth }, func() {
					ui.Text(label).Style(style.SingleLine(true))
				})
			})
			ui.Show(isOpen, func() {
				app.attachPicker(button, locales.ServerErrors, 288, func(panel ui.Element) {
					app.renderServerIssues(panel, issues.Get)
				})
			})
		})
	})
}

// renderServerIssues 更新当前浮层的内容，部分服务器恢复后仍可操作其余异常项。
func (app *App) renderServerIssues(panel ui.Element, issues func() []serverIssue) {
	panel.Focusable().AutoFocus().Style(style.FontSize(12), style.TextColor(style.Palette.Text), style.LineHeight(1.5)).Children(func() {
		ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(240), style.Padding(0)).Children(func() {
			ui.Dynamic(func() {
				for index, issue := range issues() {
					if index > 0 {
						ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(style.Palette.Border))
					}
					app.serverIssueRow(issue)
				}
			})
		})
	})
}

// serverIssueRow 重启作用于该连接，打开设置时使用同一注册项的配置路径。
func (app *App) serverIssueRow(issue serverIssue) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(8), style.NoShrink(true)).Children(func() {
		ui.Text(issue.name).Style(style.FontWeight(600))
		ui.Text(issue.reason).Style(style.TextColor(style.Palette.TextMuted), style.Margin(4, 0, 8, 0))
		ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween)).Children(func() {
			link := style.Of(style.TextColor(style.Palette.Accent), style.Cursor(style.CursorPointer), style.Hover(style.Underline(true)))

			if issue.isRestarting {
				ui.Text(locales.ServerRestarting).Style(style.TextColor(style.Palette.TextMuted))
			} else {
				ui.Text(locales.ServerRestart).OnClick(issue.server.Restart).Style(link)
			}
			ui.Text(locales.MenuSettings).OnClick(func() {
				app.closeOverlay()
				openPage(app, app.newSettingsPage).showExtension(issue.server.ExtensionID() + "." + issue.server.Section())
			}).Style(link)
		})
	})
}
