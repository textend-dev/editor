package app

import (
	"math"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/settings"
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

// isSidebarRight 让侧栏和分隔线一起响应标签位置的变化。
func (app *App) isSidebarRight() bool {
	app.window.revision.Get()
	return app.settings.Current().Tabs.Position == "right"
}

// tabSidebar 绘制垂直标签侧栏，位置和宽度由 tabs.position 与 tabs.width 决定。
func (app *App) tabSidebar() {
	preview := ui.NewSignal(0)
	width := func() float32 {
		if value := preview.Get(); value != 0 {
			return float32(value)
		}
		app.window.revision.Get()
		return float32(app.settings.Current().Tabs.Width)
	}
	order := func() int {
		if app.isSidebarRight() {
			return 1
		}
		return 0
	}
	ui.Column().
		Style(style.Order(order), style.Width(width), style.Height(style.Fill), style.NoShrink(true),
			style.Background(style.Palette.Surface)).
		KeepFocus().
		Children(func() {
			app.tabList()
			app.tabAdd()
			app.tabDivider(style.Background(style.Palette.Border))
		})
	app.sidebarGrip(width, preview)
}

// sidebarGrip 在侧栏与正文交界处接收拖动，命中宽度与 MyGo 分屏一致。仅在拖动时限制指针行程。
func (app *App) sidebarGrip(width func() float32, preview *ui.Signal[int]) {
	const grip = 6
	position := func() style.Attr {
		if app.isSidebarRight() {
			return style.Right(width() - grip/2)
		}
		return style.Left(width() - grip/2)
	}
	size := ui.Current().Size()
	var startX float32
	var startWidth int
	ui.Box().KeepFocus().Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0),
		style.Width(grip), style.Dynamic(position), style.ZIndex(2), style.Cursor(style.CursorResizeEW)).
		Draw(func(painter *ui.Painter, bounds ui.Rect) {
			if painter.Hovered() || painter.Pressed() {
				line := bounds.X + grip/2

				if !app.isSidebarRight() {
					line--
				}
				painter.Fill(ui.Rect{X: line, Y: bounds.Y, W: 1, H: bounds.H}, style.Palette.Accent, 0)
			}
		}).
		OnPointer(func(event ui.PointerEvent) {
			if event.Button != 0 {
				return
			}

			switch event.Kind {
			case ui.PointerPress:
				startX, startWidth = event.Window.X, int(width())

				if event.Clicks == 2 {
					preview.Set(app.settings.Defaults().Tabs.Width)
				}
			case ui.PointerMove:
				delta := int(math.Round(float64(event.Window.X - startX)))

				if app.isSidebarRight() {
					delta = -delta
				}
				preview.Set(max(settings.MinTabWidth, min(startWidth+delta, int(size.Get().Width))))
			case ui.PointerCancel:
				preview.Set(0)
			case ui.PointerRelease:
				value := preview.Peek()

				if value == 0 || value == startWidth {
					preview.Set(0)
					return
				}
				changes := []settings.Change{{Path: []string{"tabs", "width"}, Value: value}}
				app.writeSettings(nil, changes, "Could Not Save Settings")

				// 设置文件已在编辑器打开时，等本次保存完成再交回配置驱动布局。
				app.session.files.submit(func() error {
					if preview.Peek() == value {
						preview.Set(0)
					}
					return nil
				})
			}
		})
}

// tabDivider 将侧栏分隔线和每行分屏标识画在同一条边上，不占标签宽度。
func (app *App) tabDivider(background style.Attr) {
	edge := func() style.Attr {
		if app.isSidebarRight() {
			return style.Left(0)
		}
		return style.Right(0)
	}
	ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0),
		style.Width(1), background, style.Dynamic(edge)).PassThrough(true)
}

// tabList 绘制纵向滚动、支持拖拽重排的标签列表。活动标签变化时自动滚进视口。
func (app *App) tabList() {
	items := func() []*tab {
		app.window.revision.Get()
		return app.session.layout.tabs()
	}
	hovered := ui.NewSignal[*tab](nil)
	var list *ui.ListElement[*tab, *tab]
	list = ui.List(items, func(item *tab) *tab { return item }, func(item *tab, row ui.ListRow) {
		// 沿侧栏竖直拖出列表时，仍可把标签放到开头或末尾。
		app.tabRow(item, row, hovered).Drag(item).OnDragMissed(func(at ui.Point) {
			bounds := list.Bounds()

			if at.X < bounds.X || at.X >= bounds.X+bounds.W {
				return
			}
			if at.Y < bounds.Y {
				app.session.reorder(item, 0)
			} else if at.Y >= bounds.Y+bounds.H {
				app.session.reorder(item, len(app.session.layout.groups))
			}
		})
	}).
		RowHeight(tabRowHeight).
		Style(style.Grow(1), style.Width(style.Fill), style.ZIndex(1)).
		KeepFocus()
	list.Scrollbars(false)
	app.sidebarDrop(list)

	ui.Watch(func() *tab {
		app.window.revision.Get()
		return app.session.layout.current()
	}, func(item, _ *tab) {
		if index := slices.Index(app.session.layout.tabs(), item); index >= 0 {
			list.ScrollTo(index, 0)
		}
	})
}

// tabRow 返回可拖动的标签内容，侧栏分隔线和分屏标识留在列表行上。
func (app *App) tabRow(item *tab, listRow ui.ListRow, hovered *ui.Signal[*tab]) ui.Element {
	doc := item.document()
	group := ui.NewMemo(func() *tabGroup {
		app.window.revision.Get()
		return app.session.layout.groupFor(item)
	})
	isFocused := func() bool {
		app.window.revision.Get()
		return item == app.session.layout.current()
	}
	showsClose := func() bool {
		return hovered.Get() == item || isFocused()
	}
	isActive := func() bool {
		app.window.revision.Get()
		return group.Get() == app.session.layout.active
	}
	background := func() style.Color {
		if isActive() {
			return style.Palette.Background
		}
		if owner := group.Get(); owner != nil && owner.root.contains(hovered.Get()) {
			return style.Palette.SurfaceHover
		}
		return style.Palette.Surface
	}
	divider := func() style.Color {
		app.window.revision.Get()

		if owner := group.Get(); owner == nil || owner.root.split == nil {
			return style.Palette.Border
		}
		if isActive() {
			return style.Palette.Accent
		}
		colors := app.window.theme.UI
		return colors.TextMuted.Mix(colors.Surface, 0.4)
	}
	// State.Version 也会在选区变化时通知，按返回的正文版本过滤这些通知。
	// https://github.com/egoist/mygo/blob/beea32641a893b65b0b4091575ce8a3039fbfae2/ui/editor/mount.go#L188-L219
	bufferVersion := ui.NewMemo(func() uint64 {
		if doc != nil {
			return doc.Editor.Version()
		}
		return 0
	})
	isDirty := ui.NewMemo(func() bool {
		// 保存或接受磁盘基线时正文版本可能不变，仍需刷新标签。
		app.window.revision.Get()
		bufferVersion.Get()
		return doc.IsDirty()
	})
	labelColor := func() style.Color {
		switch {
		case isDirty.Get():
			return style.Palette.Accent
		case hovered.Get() == item && isActive() && !isFocused():
			colors := app.window.theme.UI
			return colors.Text.Mix(colors.TextMuted, 0.5)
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
		app.window.revision.Get()
		return doc != nil && doc.Editor.ReadOnly
	}

	content := ui.Row().Style(style.Height(tabRowHeight), style.Width(style.Fill),
		style.PaddingStart(tabLabelPadding), style.Align(style.Center), style.Overflow(style.Clip),
		style.Cursor(style.CursorPointer), style.Background(background)).
		OnHover(func(isHovered bool) {
			if isHovered {
				hovered.Set(item)
			} else if hovered.Peek() == item {
				hovered.Set(nil)
			}
		}).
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
				app.window.revision.Get()
				return item.content.title()
			}).Style(style.NoWrap(true), style.Grow(1), style.FontSize(12),
				style.TextColor(labelColor), style.Strikethrough(func() bool {
					app.window.revision.Get()
					return doc != nil && doc.Missing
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
	app.tabDivider(style.Background(divider))
	return content
}

// tabClose 绘制选中或悬停行的关闭按钮，保留最后一个空白标签的点击反馈。
func (app *App) tabClose(item *tab) {
	canClose := ui.NewMemo(func() bool {
		app.window.revision.Get()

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

	if branch := app.session.layout.groupFor(item).root.split; branch != nil {
		menu.Separator()

		if branch.hasNestedSplit() {
			menu.Item("Remove from Split").OnClick(func() { app.session.detach(item) })
		}
		menu.Item("Unsplit").OnClick(func() { app.session.unsplit(item) })
	}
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
