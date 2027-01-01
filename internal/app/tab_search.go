package app

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/locales"
)

// tabBar 只保留本次挂载的交互状态。筛选不改变标签布局或分屏焦点。
type tabBar struct {
	isPeeking       *ui.Signal[bool]
	isSearchFocused *ui.Signal[bool]
	query           *ui.Signal[string]
	selected        *ui.Signal[int]
	chosen          *ui.Selector[int]
	hovered         *ui.Signal[*tab]
	isExpanded      *ui.Memo[bool]
	isFiltered      *ui.Memo[bool]
	items           *ui.Memo[[]*tab]
	slotWidth       func() float32
	panel           ui.Element
	list            *ui.ListElement[*tab, *tab]
	scroll          *ui.ScrollState
	beforeSearch    float32
}

func (tab *tab) searchName() string {
	if doc := tab.document(); doc != nil && doc.Path != "" {
		return doc.Path
	}
	return tab.content.title()
}

// tabSearch 在同一位置切换图钉与清空按钮。FocusBind 让折叠时的首次点击直接聚焦输入框。
func (app *App) tabSearch(bar *tabBar, isPinned func() bool) {
	clear := func() {
		bar.scroll.ScrollTo(0, bar.beforeSearch)
		bar.reset()
		app.window.focusContent()
	}
	key := func(key ui.TextKey) bool {
		if key.Mods != 0 {
			return false
		}
		if key.Key == ui.KeyEscape {
			clear()
			return true
		}
		items := bar.items.Peek()

		if len(items) == 0 {
			return false
		}
		switch key.Key {
		case ui.KeyUp, ui.KeyDown:
			step := 1

			if key.Key == ui.KeyUp {
				step = -1
			}
			advancePickerRow(bar.selected, len(items), step)
			bar.list.ScrollTo(bar.selected.Peek(), 0)
		case ui.KeyEnter:
			if index := bar.selected.Peek(); index >= 0 {
				app.chooseTab(bar, items[index])
			}
		default:
			return false
		}
		return true
	}
	ui.Row().Style(style.Width(style.Fill), style.Height(controlHeight), style.NoShrink(true), style.Align(style.Center),
		style.FocusWithin(style.Background(style.Palette.Background))).Children(func() {
		button := style.Of(style.Size(controlHeight, style.Fill), style.NoShrink(true),
			style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer),
			style.TextColor(style.Palette.TextMuted), style.Hover(style.TextColor(style.Palette.Text), style.Background(style.Palette.SurfaceHover)))
		ui.Box().Style(button).KeepFocus().Tooltip(locales.TabSearch).
			OnClick(func() { bar.isSearchFocused.Set(true) }).Children(func() {
			ui.Icon(iconSearch).Style(style.Size(16, 16), style.TextColor(func() style.Color {
				if bar.isSearchFocused.Get() {
					return style.Palette.Accent
				}
				return style.Palette.TextMuted
			}))
		})
		ui.Show(bar.isExpanded.Get, func() {
			ui.TextInputBase(bar.query).Placeholder(locales.TabSearch).OnChange(bar.searchChanged).OnTextKey(key).
				Label(locales.TabSearch).FocusBind(bar.isSearchFocused, true).TabStop(false).
				OnFocus(func(isFocused bool) {
					if bar.query.Peek() != "" {
						return
					}
					if isFocused {
						bar.beforeSearch = bar.scroll.Y()
					} else {
						bar.selected.Set(-1)
					}
				}).
				Style(style.MinWidth(0), style.Grow(1), style.Height(style.Fill), style.FontSize(12), style.TextColor(style.Palette.Text))
			ui.Show(func() bool { return bar.query.Get() != "" }, func() {
				ui.Box().Style(button).KeepFocus().Label(locales.TabClearSearch).Tooltip(locales.TabClearSearch).
					OnClick(clear).Children(func() { ui.Icon(iconClose).Style(style.Size(16, 16)) })
				ui.Shortcut(0, ui.KeyEscape, clear)
			}, func() {
				label := func() string {
					if isPinned() {
						return locales.TabUnpin()
					}
					return locales.TabPin()
				}
				ui.Box().Style(button).KeepFocus().Label(label).Tooltip(label).OnClick(func() {
					layout := &app.session.layout
					layout.isCollapsed = !layout.isCollapsed
					bar.isPeeking.Set(false)

					if layout.isCollapsed && bar.isSearchFocused.Peek() {
						clear()
					}
					app.invalidateWindow()
				}).Children(func() {
					ui.Icon(iconPin).Style(style.Size(16, 16), style.TextColor(func() style.Color {
						if isPinned() {
							return style.Palette.Accent
						}
						return style.Palette.TextMuted
					}))
				})
			})
		})
		searchDivider().Style(style.When(bar.isSearchFocused.Get, style.Background(style.Palette.Accent)))
	})
}

func (bar *tabBar) searchChanged() {
	if bar.query.Peek() == "" {
		bar.selected.Set(-1)
		bar.scroll.ScrollTo(0, bar.beforeSearch)
		return
	}
	bar.selected.Set(0)
	bar.list.ScrollTo(0, style.Start)
}

func (bar *tabBar) isSearching() bool {
	return bar.isSearchFocused.Get() || bar.query.Get() != ""
}

func (bar *tabBar) searchTerm() string {
	return strings.TrimSpace(bar.query.Get())
}

func (bar *tabBar) reset() {
	bar.selected.Set(-1)
	bar.query.Set("")
	bar.isPeeking.Set(false)
	bar.isSearchFocused.Set(false)
}

func (app *App) chooseTab(bar *tabBar, item *tab) {
	if bar.isSearching() {
		bar.reset()

		// 重新选择当前页不会触发活动标签监听。
		if item == app.session.layout.current() {
			bar.reveal(item)
		}
	}
	app.selectTab(item)
}

func (app *App) tabMatches(query string) []*tab {
	app.window.revision.Get()
	term := strings.ToLower(query)
	var matches []*tab

	for item := range app.session.layout.all {
		if term == "" || strings.Contains(strings.ToLower(item.searchName()), term) {
			matches = append(matches, item)
		}
	}
	return matches
}

// 同名文件省去共有的末级目录，只显示足以区分它们的路径。
func (bar *tabBar) qualifier(item *tab) string {
	doc := item.document()

	if doc == nil || doc.Path == "" {
		return ""
	}
	dir, _, _ := strings.CutLast(doc.Path, string(filepath.Separator))
	suffix := doc.Path[len(dir):] // 连同分隔符匹配完整文件名。
	first, last := len(dir), 0

	for _, other := range bar.items.Get() {
		candidate := other.document()

		if other == item || candidate == nil {
			continue
		}
		peer, sameName := strings.CutSuffix(candidate.Path, suffix)

		if !sameName {
			continue
		}
		// 从末级目录向前找到第一处差异，保留覆盖所有差异的最短区间。
		for path := dir; ; {
			i := strings.LastIndexByte(path, filepath.Separator)
			j := strings.LastIndexByte(peer, filepath.Separator)

			if i < 0 || j < 0 || path[i+1:] != peer[j+1:] {
				first, last = min(first, i+1), max(last, len(path))
				break
			}
			path, peer = path[:i], peer[:j]
		}
	}
	if first > last {
		return ""
	}
	return dir[first:last]
}
