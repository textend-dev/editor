package app

import (
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	// tabRowHeight 是侧栏每一行的高度。
	tabRowHeight = 30
	// tabCloseSize 是关闭按钮的 30×30 命中区。
	tabCloseSize = 30
	// tabIconSize 是关闭按钮和 New Tab 图标的一致尺寸。
	tabIconSize = 14
	// tabLabelPadding 是标签文字的左侧内边距。
	tabLabelPadding = 8
	// tabEdgeFadeWidth 是默认状态下右缘的背景渐隐宽度。
	tabEdgeFadeWidth = 16
	// tabHoverFadeWidth 是悬停或选中时右缘的背景渐隐宽度。
	tabHoverFadeWidth = 56
)

var (
	iconPlus  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" d="M12 5v14M5 12h14"/></svg>`))
	iconClose = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" d="M6 6l12 12M18 6L6 18"/></svg>`))
)

// tabSidebar 绘制垂直标签侧栏，位置和宽度由 tabs.position 与 tabs.width 决定。
func (app *App) tabSidebar() {
	width := func() float32 {
		app.documentRevision.Get()
		return float32(app.settings.Current().Tabs.Width)
	}
	isRight := func() bool {
		app.documentRevision.Get()
		return app.settings.Current().Tabs.Position == "right"
	}
	order := func() int {
		if isRight() {
			return 1
		}
		return 0
	}
	dividerEdge := func() style.Attr {
		if isRight() {
			return style.Left(0)
		}
		return style.Right(0)
	}
	ui.Column().
		Style(style.Order(order), style.Width(width), style.Height(style.Fill), style.NoShrink(true),
			style.Background(style.Palette.Surface)).
		KeepFocus().
		Children(func() {
			app.tabList()
			app.tabAdd()
			ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0),
				style.Width(1), style.Background(style.Palette.Border), style.Dynamic(dividerEdge)).
				PassThrough(true)
		})
}

// tabList 绘制纵向滚动、支持拖拽重排的标签列表。活动标签变化时自动滚进视口。
func (app *App) tabList() {
	items := func() []*tab {
		app.documentRevision.Get()
		return app.session.layout.tabs()
	}
	list := ui.List(items, func(item *tab) *tab { return item }, app.tabRow).
		RowHeight(tabRowHeight).
		Reorder(func(indices []int, before int) { app.session.reorder(items()[indices[0]], before) }).
		Style(style.Grow(1), style.Width(style.Fill)).
		KeepFocus()
	list.Scrollbars(false)

	ui.Watch(func() *tab {
		app.documentRevision.Get()
		return app.session.layout.current()
	}, func(item, _ *tab) {
		if index := slices.Index(app.session.layout.tabs(), item); index >= 0 {
			list.ScrollTo(index, 0)
		}
	})
}

// tabRow 绘制整行标签，文件名样式反映未保存、文件缺失和只读状态。
func (app *App) tabRow(item *tab, listRow ui.ListRow) {
	isHovered := ui.NewSignal(false)
	isActive := func() bool {
		app.documentRevision.Get()
		return item == app.session.layout.current()
	}
	showsClose := func() bool {
		return isHovered.Get() || isActive()
	}
	background := func() style.Color {
		switch {
		case isActive():
			return style.Palette.Background
		case isHovered.Get():
			return style.Palette.SurfaceHover
		default:
			return style.Palette.Surface
		}
	}
	// State.Version 也会在选区变化时通知，按返回的正文版本过滤这些通知。
	// https://github.com/egoist/mygo/blob/beea32641a893b65b0b4091575ce8a3039fbfae2/ui/editor/mount.go#L188-L219
	doc := item.document()
	isDirty := ui.NewMemo(func() bool {
		// 保存或接受磁盘基线时正文版本可能不变，仍需刷新标签。
		app.documentRevision.Get()
		if doc != nil {
			doc.Editor.Version()
		}
		return doc.IsDirty()
	})
	labelColor := func() style.Color {
		switch {
		case isDirty.Get():
			return style.Palette.Accent
		case showsClose():
			return style.Palette.Text
		default:
			return style.Palette.TextMuted
		}
	}
	fadeWidth := func() float32 {
		if showsClose() {
			return tabHoverFadeWidth
		}
		return tabEdgeFadeWidth
	}
	gradient := func() style.Attr {
		return ui.GradientFill(ui.LinearGradient{From: style.Transparent, To: background(), Angle: 90, End: 0.6})
	}
	isReadOnly := func() bool {
		app.documentRevision.Get()
		return item.document() != nil && item.document().Editor.ReadOnly
	}

	ui.Row().Style(style.Height(tabRowHeight), style.Width(style.Fill),
		style.PaddingStart(tabLabelPadding), style.Align(style.Center), style.Overflow(style.Clip),
		style.Cursor(style.CursorPointer), style.Background(background)).
		OnHover(isHovered.Set).
		OnClick(func() { app.selectTab(item) }).
		Tooltip(func() string {
			if isReadOnly() {
				return "Read-only · Permission denied"
			}
			return ""
		}).
		ContextMenu(func(menu *ui.Menu) { app.tabMenu(menu, item, listRow.Index()) }).
		Children(func() {
			ui.Text(func() string {
				app.documentRevision.Get()
				return item.content.title()
			}).Style(style.NoWrap(true), style.Grow(1), style.FontSize(12),
				style.TextColor(labelColor), style.Strikethrough(func() bool {
					app.documentRevision.Get()
					return item.document() != nil && item.document().Missing
				}), style.WavyUnderline(isReadOnly), style.UnderlineOffset(2),
				style.DecorationColor(func() style.Color {
					if isReadOnly() {
						return style.Palette.Text
					}
					return style.Color{}
				}))
			// 渐变和关闭按钮叠在文字上，文字按整行宽度排版。
			ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Right(0),
				style.Width(fadeWidth), style.Height(tabRowHeight), style.Dynamic(gradient)).
				PassThrough(true)
			ui.Show(showsClose, func() { app.tabClose(item) })
		})
}

// tabClose 绘制选中或悬停行的关闭按钮，保留最后一个空白标签的点击反馈。
func (app *App) tabClose(item *tab) {
	canClose := ui.NewMemo(func() bool {
		app.documentRevision.Get()
		if doc := item.document(); doc != nil {
			doc.Editor.Version()
		}
		return app.canCloseTab(item)
	})
	ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Right(0),
		style.Size(tabCloseSize, tabRowHeight), style.Align(style.Center), style.Justify(style.Center),
		style.Cursor(style.CursorPointer), style.Opacity(func() float32 {
			if canClose.Get() {
				return 0.55
			}
			return 0.35
		}), style.Hover(style.Opacity(0.9))).
		Label("Close tab").
		OnClick(func() { _ = app.closeTab(nil, item) }).
		Children(func() {
			ui.Icon(iconClose).Style(style.Size(tabIconSize, tabIconSize),
				style.TextColor(func() style.Color {
					if canClose.Get() {
						return style.Palette.Text
					}
					return style.Palette.TextMuted
				}))
		})
}

// tabMenu 注册右键菜单，并按打开菜单时的标签顺序禁用不可用的操作。
func (app *App) tabMenu(menu *ui.Menu, item *tab, index int) {
	count := app.session.tabCount()
	menu.Item("Close").Shortcut(ui.Cmd, ui.KeyW).OnClick(func() { _ = app.closeTab(nil, item) })
	menu.Item("Close Others").Disabled(count <= 1).OnClick(func() { _ = app.closeOtherTabs(nil, item) })
	menu.Item("Close Below").Disabled(index+1 >= count).OnClick(func() { _ = app.closeTabsBelow(nil, item) })
	menu.Separator()
	menu.Item("Close All").OnClick(func() { _ = app.closeAllTabs(nil) })
}

// tabAdd 绘制固定在侧栏底部的新建标签按钮。
func (app *App) tabAdd() {
	ui.Row().Style(style.Height(tabRowHeight), style.Width(style.Fill), style.NoShrink(true),
		style.PaddingStart(tabLabelPadding), style.Gap(8), style.Align(style.Center),
		style.BorderWidth(1, 0, 0, 0), style.BorderColor(style.Palette.Border),
		style.Cursor(style.CursorPointer), style.TextColor(style.Palette.TextMuted),
		style.Hover(style.Background(style.Palette.SurfaceHover), style.TextColor(style.Palette.Text))).
		Label("New Tab").
		OnClick(func() { _ = app.newFile(nil) }).
		Children(func() {
			ui.Icon(iconPlus).Style(style.Size(tabIconSize, tabIconSize))
			ui.Text("New Tab").Style(style.FontSize(12))
		})
}
