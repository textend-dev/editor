package app

import (
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/locales"
)

const (
	tabExpandedMin    = 3 * controlHeight
	editorMinWidth    = 150
	tabIconSize       = 14
	tabEdgeFadeWidth  = 16
	tabHoverFadeWidth = 56
)

// sidebarWidth 缩窗时只限制实际占用的宽度，放大后仍按设置展开。
func sidebarWidth(width int, available float32) int {
	return max(tabExpandedMin, min(width, int(available)-editorMinWidth))
}

// isSidebarRight 让侧栏和分隔线一起响应标签位置的变化。
func (app *App) isSidebarRight() bool {
	app.window.revision.Get()
	return app.settings.Current().Tabs.Position == "right"
}

// tabSidebar 只有固定和折叠会改变编辑区宽度。悬停和搜索共用原列表，向内覆盖编辑区。
func (app *App) tabSidebar() {
	bar := &tabBar{
		isPeeking:       ui.NewSignal(false),
		isSearchFocused: ui.NewSignal(false),
		query:           ui.NewSignal(""),
		selected:        ui.NewSignal(-1),
		hovered:         ui.NewSignal[*tab](nil),
		scroll:          ui.NewScrollState(),
	}
	app.window.sidebar = bar
	isPinned := func() bool {
		app.window.revision.Get()
		return !app.session.layout.isCollapsed
	}
	bar.isExpanded = ui.NewMemo(func() bool {
		return isPinned() || bar.isPeeking.Get() || bar.isSearching()
	})
	bar.isFiltered = ui.NewMemo(func() bool { return bar.searchTerm() != "" })
	bar.chosen = ui.NewSelector(bar.selected)
	bar.items = ui.NewMemoFunc(func() []*tab { return app.tabMatches(bar.searchTerm()) }, slices.Equal)
	ctx := ui.Current()
	size := ctx.Size()
	preview := ui.NewSignal(0)
	width := func() float32 {
		value := preview.Get()

		if value == 0 {
			app.window.revision.Get()
			value = app.settings.Current().Tabs.Width
		}
		return float32(sidebarWidth(value, size.Get().Width))
	}
	bar.slotWidth = func() float32 {
		if isPinned() {
			return width()
		}
		return controlHeight
	}
	edge := func() style.Attr {
		if app.isSidebarRight() {
			return style.Right(0)
		}
		return style.Left(0)
	}
	ui.Box().Style(style.Order(func() int {
		if app.isSidebarRight() {
			return 1
		}
		return 0
	}), style.Width(bar.slotWidth), style.NoShrink(true))
	active := ctx.WindowActive()
	ui.Watch(func() bool { return active.Get() && bar.hovered.Get() != nil }, func(over, _ bool) {
		if over && !bar.isExpanded.Peek() {
			ui.OnCleanup(ctx.After(200*time.Millisecond, func() { bar.isPeeking.Set(true) }))
		}
	})
	ui.Watch(active.Get, func(on, _ bool) {
		if !on {
			bar.isPeeking.Set(false)
		}
	})
	bar.panel = ui.Column().Style(style.Position(style.Absolute), style.Dynamic(edge), style.Top(0), style.Bottom(0),
		style.Width(func() float32 {
			if bar.isExpanded.Get() {
				return width()
			}
			return controlHeight
		}), style.ZIndex(1), style.Background(style.Palette.Surface), style.Shadow(func() style.BoxShadow {
			if !isPinned() && bar.isExpanded.Get() {
				return style.BoxShadow{Y: 2, Blur: 16, Color: style.RGBA(0, 0, 0, 0.08)}
			}
			return style.BoxShadow{}
		})).
		OnHover(func(over bool) {
			if !over {
				bar.isPeeking.Set(false)
			}
		}).
		Children(func() {
			app.tabSearch(bar, isPinned)
			app.tabList(bar)
			app.tabAdd(bar)
			app.tabDivider(style.Background(style.Palette.Border))
		})
	ui.Show(isPinned, func() { app.sidebarGrip(width, preview) })
}

// sidebarGrip 在侧栏与正文交界处接收拖动，命中宽度与 MyGo 分屏一致。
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
		// 拖到手柄时就地结束，避免被列表外的松手逻辑当作移到首尾。
		OnDrop(func(*tab, ui.Point) {}).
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
				preview.Set(sidebarWidth(startWidth+delta, size.Get().Width))
			case ui.PointerCancel:
				preview.Set(0)
			case ui.PointerRelease:
				value := preview.Peek()

				if value == 0 || value == startWidth {
					preview.Set(0)
					return
				}
				changes := []settings.Change{{Path: []string{"tabs", "width"}, Value: value}}
				app.writeSettings(nil, nil, changes, locales.ErrorSaveSettings())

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
func (app *App) tabList(bar *tabBar) {
	bar.list = ui.List(bar.items.Get, func(item *tab) *tab { return item }, func(item *tab, row ui.ListRow) {
		app.tabRow(bar, item, row).Drag(item).OnDragMissed(func(at ui.Point) {
			bounds := bar.list.Bounds()

			if bar.isFiltered.Peek() || at.X < bounds.X || at.X >= bounds.X+bounds.W {
				return
			}
			if at.Y < bounds.Y {
				app.session.reorder(item, 0)
			} else if at.Y >= bounds.Y+bounds.H {
				app.session.reorder(item, len(app.session.layout.groups))
			}
		})
	}).
		RowHeight(controlHeight).
		Style(style.Grow(1), style.Width(style.Fill), style.ZIndex(1)).
		KeepFocus()
	bar.list.Scrollbars(false).TrackScroll(bar.scroll)
	app.sidebarDrop(bar)
	ui.Show(func() bool { return len(bar.items.Get()) == 0 }, func() {
		ui.Box().Style(style.Position(style.Absolute), style.Top(controlHeight), style.Bottom(controlHeight),
			style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).PassThrough(true).Children(func() {
			ui.Text(locales.TabNoMatches).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
		})
	})
	type results struct {
		query string
		items []*tab
	}
	ui.WatchFunc(func() results {
		return results{bar.query.Get(), bar.items.Get()}
	}, func(current, previous results) {
		index := bar.selected.Peek()

		// 修改搜索词时由 searchChanged 选首项。仅结果变化时跟随原标签。
		if current.query != previous.query || index < 0 || index >= len(previous.items) {
			return
		}
		next := slices.Index(current.items, previous.items[index])

		if next < 0 {
			next = max(0, min(index, len(current.items)-1))
		}
		bar.selected.Set(next)
	}, nil)
	type selection struct {
		item *tab
		root pane
	}
	layout := &app.session.layout
	ui.Watch(func() selection {
		app.window.revision.Get()
		return selection{layout.current(), layout.visible()}
	}, func(current, previous selection) {
		if current.item == previous.item {
			return
		}
		// 关闭原标签或在当前组内重新分屏时，焦点变化不结束搜索。
		if bar.isSearching() && previous.item != nil {
			if group := layout.groupFor(previous.item); group != nil && (group != layout.active || previous.root == current.root) {
				bar.reset()
			}
		}
		if bar.query.Peek() == "" {
			bar.reveal(current.item)
		}
	})
}

func (bar *tabBar) reveal(item *tab) {
	if index := slices.Index(bar.items.Peek(), item); index >= 0 {
		bar.list.ScrollTo(index, 0)
	}
}

// tabRow 返回可拖动的标签内容，侧栏分隔线和分屏标识留在列表行上。
func (app *App) tabRow(bar *tabBar, item *tab, listRow ui.ListRow) ui.Element {
	hovered := bar.hovered
	clearHover := func() {
		if hovered.Peek() == item {
			hovered.Set(nil)
		}
	}
	// 行被关闭或过滤掉时，MyGo 不会向已卸载的行发送 OnHover(false)。
	ui.OnCleanup(clearHover)
	isChosen := func() bool { return bar.chosen.Is(listRow.Index()) }
	doc := item.document()
	group := ui.NewMemo(func() *tabGroup {
		app.window.revision.Get()
		return app.session.layout.groupFor(item)
	})
	isFocused := func() bool {
		app.window.revision.Get()
		return item == app.session.layout.current()
	}
	isFocusedOrHovered := func() bool {
		return hovered.Get() == item || isFocused()
	}
	showsClose := func() bool {
		return !bar.isFiltered.Get() && isFocusedOrHovered()
	}
	isActive := func() bool {
		app.window.revision.Get()
		return group.Get() == app.session.layout.active
	}
	background := func() style.Color {
		if isActive() {
			return style.Palette.Background
		}
		if isChosen() {
			return style.Palette.SurfaceHover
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
		case isFocusedOrHovered():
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

	content := ui.Row().Style(style.Height(controlHeight), style.Width(style.Fill),
		style.Align(style.Center), style.Overflow(style.Clip),
		style.Cursor(style.CursorPointer), style.Background(background)).
		OnHover(func(isHovered bool) {
			if isHovered {
				hovered.Set(item)
			} else {
				clearHover()
			}
		}).
		OnPress(func(down bool) {
			if down && !bar.isExpanded.Peek() {
				hovered.Set(nil)
			}
		}).
		OnClick(func() { app.chooseTab(bar, item) }).
		Tooltip(func() string {
			if isReadOnly() {
				return locales.TabReadOnly()
			}
			return item.searchName()
		}).
		ContextMenu(func(menu *ui.Menu) {
			if !bar.isFiltered.Peek() {
				app.tabMenu(menu, item, listRow.Index())
			}
		}).
		Children(func() {
			ui.Icon(func() *ui.SVG {
				app.window.revision.Get()
				return item.icon()
			}).Style(style.Size(controlHeight, 16), style.NoShrink(true), style.TextColor(labelColor))
			ui.Show(bar.isExpanded.Get, func() {
				ui.Text(func() string {
					app.window.revision.Get()
					return item.content.title()
				}).Style(style.NoWrap(true), style.NoShrink(true), style.FontSize(12),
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
				ui.Text(func() string {
					if !bar.isFiltered.Get() {
						return ""
					}
					// 另存为可能改变重名关系，但搜索结果仍是原来的一组标签。
					app.window.revision.Get()
					return bar.qualifier(item)
				}).Style(style.MarginStart(6), style.NoWrap(true), style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				// 渐变和关闭按钮叠在文字上，文字按整行宽度排版。
				ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Right(0),
					style.Width(fadeWidth), style.Height(controlHeight), style.Dynamic(gradient)).
					PassThrough(true)
				ui.Show(showsClose, func() { app.tabClose(item) })
			})
			ui.Show(isChosen, func() {
				ui.Box().Style(style.Position(style.Absolute), style.Width(2), style.Height(controlHeight), style.Left(0), style.Background(style.Palette.Accent)).PassThrough(true)
			})
		})
	// MyGo 的高亮只遍历当前控件的文字，列表内的可点击行各自绑定。
	content.HighlightText(&ui.TextHighlight{
		Terms: func() []string { return []string{bar.searchTerm()} },
		Color: style.Palette.Accent.Alpha(0.18),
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
		style.Size(controlHeight, controlHeight), style.Align(style.Center), style.Justify(style.Center),
		style.Cursor(style.CursorPointer), style.Opacity(func() float32 {
			if canClose.Get() {
				return 0.55
			}
			return 0.35
		}), style.Hover(style.Opacity(0.9))).
		Label(locales.MenuCloseTab).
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
	menu.Item(locales.TabClose()).Shortcut(ui.Cmd, ui.KeyW).OnClick(func() { _ = app.closeTab(nil, item) })
	menu.Item(locales.TabCloseOthers()).Disabled(count <= 1).OnClick(func() { _ = app.closeOtherTabs(nil, item) })
	menu.Item(locales.TabCloseBelow()).Disabled(index+1 >= count).OnClick(func() { _ = app.closeTabsBelow(nil, item) })
	menu.Separator()
	menu.Item(locales.TabCloseAll()).OnClick(func() { _ = app.closeAllTabs(nil) })

	if branch := app.session.layout.groupFor(item).root.split; branch != nil {
		menu.Separator()

		if branch.hasNestedSplit() {
			menu.Item(locales.TabRemoveFromSplit()).OnClick(func() { app.session.detach(item) })
		}
		menu.Item(locales.TabUnsplit()).OnClick(func() { app.session.unsplit(item) })
	}
}

func (app *App) tabAdd(bar *tabBar) {
	ui.Row().KeepFocus().Style(style.Height(controlHeight), style.Width(style.Fill), style.NoShrink(true),
		style.Align(style.Center),
		style.BorderWidth(1, 0, 0, 0), style.BorderColor(style.Palette.Border),
		style.Cursor(style.CursorPointer), style.TextColor(style.Palette.TextMuted),
		style.Hover(style.Background(style.Palette.SurfaceHover), style.TextColor(style.Palette.Text))).
		Label(locales.MenuNewTab).
		OnClick(func() { _ = app.newFile(nil) }).
		Children(func() {
			ui.Icon(iconPlus).Style(style.Size(controlHeight, 16), style.NoShrink(true))
			ui.Show(bar.isExpanded.Get, func() { ui.Text(locales.MenuNewTab).Style(style.FontSize(12)) })
		})
}
