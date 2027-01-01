package app

import (
	"iter"
	"slices"

	"github.com/textend-dev/editor/internal/text"
)

// tab 的身份独立于文件路径、缓冲区和控件挂载。
type tab struct {
	id      string
	content tabContent
}

// document 只返回目标文本页的文档，没有目标或目标为 UI 页时返回 nil。
func (tab *tab) document() *text.Document {
	if tab == nil {
		return nil
	}
	page, ok := tab.content.(*textPage)

	if !ok {
		return nil
	}
	return page.doc
}

// tabLayout 按侧栏顺序保存各组，活动组决定窗口显示的布局。
type tabLayout struct {
	isCollapsed bool
	groups      []*tabGroup
	active      *tabGroup
}

// tabGroup 只在分屏时记录组内焦点，切换到后台后仍然保留。
type tabGroup struct {
	root    pane
	focused *tab
}

// pane 是可比较的挂载键。叶子只有 tab，分支只有 split。
type pane struct {
	tab   *tab
	split *split
}

// split 的 first 是上方或左侧的子区域，调整比例时保留分支引用。
type split struct {
	first, second pane
	isVertical    bool
	firstPercent  float32
}

// walk 先访问上方或左侧的标签，调用方可在找到目标后提前停止。
func (root pane) walk(yield func(*tab) bool) bool {
	if root.tab != nil {
		return yield(root.tab)
	}
	return root.split.first.walk(yield) && root.split.second.walk(yield)
}

// all 提供单个组的叶子顺序，查找相邻标签时不跨到别组。
func (group *tabGroup) all(yield func(*tab) bool) {
	group.root.walk(yield)
}

// all 按侧栏顺序枚举所有标签，包括后台分屏和 UI 页。
func (layout *tabLayout) all(yield func(*tab) bool) {
	for _, group := range layout.groups {
		if !group.root.walk(yield) {
			return
		}
	}
}

// tabs 提供操作开始时的顺序快照，便于逐个关闭标签。
func (layout *tabLayout) tabs() []*tab {
	return slices.Collect(layout.all)
}

func (root pane) contains(target *tab) bool {
	if root.tab != nil {
		return root.tab == target
	}
	return root.split.first.contains(target) || root.split.second.contains(target)
}

// groupFor 查找目标所在的组，已关闭的标签没有所属组。
func (layout *tabLayout) groupFor(target *tab) *tabGroup {
	for _, group := range layout.groups {
		if group.root.contains(target) {
			return group
		}
	}
	return nil
}

// current 返回独立标签或分屏上次聚焦的标签。
func (group *tabGroup) current() *tab {
	if group == nil {
		return nil
	}
	if group.root.tab != nil {
		return group.root.tab
	}
	return group.focused
}

// current 给菜单、快捷键和状态栏提供同一个默认目标。
func (layout *tabLayout) current() *tab {
	return layout.active.current()
}

// visible 只在可见区域的结构变化时改变挂载键。
func (layout *tabLayout) visible() pane {
	if layout.active == nil {
		return pane{}
	}
	return layout.active.root
}

// add 将新标签作为独立项追加并聚焦。
func (layout *tabLayout) add(item *tab) {
	layout.active = &tabGroup{root: pane{tab: item}}
	layout.groups = append(layout.groups, layout.active)
}

// activate 切换显示组或组内焦点，保持布局树不变。
func (layout *tabLayout) activate(target *tab) bool {
	if layout.current() == target {
		return false
	}
	group := layout.groupFor(target)

	if group == nil {
		return false
	}
	layout.active = group

	if group.root.split != nil {
		group.focused = target
	}
	return true
}

// reorder 以组为单位插到指定位置，保留各组的布局和焦点。
func (layout *tabLayout) reorder(item *tab, before int) bool {
	group := layout.groupFor(item)
	index := slices.Index(layout.groups, group)

	if index < 0 || before == index || before == index+1 {
		return false
	}
	if index < before {
		before--
	}
	layout.groups = slices.Delete(layout.groups, index, index+1)
	layout.groups = slices.Insert(layout.groups, before, group)
	return true
}

// replace 只复制修改路径上的分支。删除叶子时由另一侧子树接替原父区域。
func (root pane) replace(target *tab, replacement pane) pane {
	if root.tab == target {
		return replacement
	}
	if root.split == nil {
		return root
	}
	first := root.split.first.replace(target, replacement)

	if first != root.split.first {
		if first == (pane{}) {
			return root.split.second
		}
		branch := *root.split
		branch.first = first
		return pane{split: &branch}
	}
	second := root.split.second.replace(target, replacement)

	if second == root.split.second {
		return root
	}
	if second == (pane{}) {
		return root.split.first
	}
	branch := *root.split
	branch.second = second
	return pane{split: &branch}
}

// firstTab 返回本区域在侧栏的首个标签。
func (root pane) firstTab() *tab {
	for root.split != nil {
		root = root.split.first
	}
	return root.tab
}

// neighbor 取指定顺序中的下一项，末项被移除时取上一项。
func neighbor(items iter.Seq[*tab], target *tab) *tab {
	var previous *tab
	isFound := false

	for item := range items {
		if isFound {
			return item
		}
		if item == target {
			isFound = true
		} else {
			previous = item
		}
	}
	return previous
}

// remove 从分屏中移出标签。接替的区域由树决定，焦点按组内侧栏顺序选择。
func (group *tabGroup) remove(target *tab) {
	root := group.root.replace(target, pane{})

	if root.tab != nil {
		group.focused = nil
	} else if group.focused == target {
		group.focused = neighbor(group.all, target)
	}
	group.root = root
}

// remove 移动和关闭共用移除操作，由调用方决定下一个活动组。
func (layout *tabLayout) remove(group *tabGroup, target *tab) {
	if group.root.split != nil {
		group.remove(target)
		return
	}
	index := slices.Index(layout.groups, group)
	layout.groups = slices.Delete(layout.groups, index, index+1)
}

// close 关闭独立标签时按侧栏顺序选中邻居，分屏内的关闭只改变该组。
func (layout *tabLayout) close(target *tab) bool {
	group := layout.groupFor(target)

	if group == nil {
		return false
	}
	if group == layout.active && group.root.tab != nil {
		next := neighbor(layout.all, target)
		layout.active = nil
		layout.activate(next)
	}
	layout.remove(group, target)
	return true
}

// splitEdge 表示松手时目标区域的哪一条边。
type splitEdge uint8

const (
	noSplit splitEdge = iota
	splitLeft
	splitRight
	splitTop
	splitBottom
)

// split 只移动被拖动的标签，平分目标叶子，并将焦点交给新区域。
func (layout *tabLayout) split(item, target *tab, edge splitEdge) bool {
	source, group := layout.groupFor(item), layout.groupFor(target)

	if source == nil || group == nil || item == target || edge == noSplit {
		return false
	}
	layout.remove(source, item)
	branch := &split{
		first:        pane{tab: target},
		second:       pane{tab: item},
		isVertical:   edge == splitTop || edge == splitBottom,
		firstPercent: 50,
	}

	if edge == splitLeft || edge == splitTop {
		branch.first, branch.second = branch.second, branch.first
	}
	group.root = group.root.replace(target, pane{split: branch})
	layout.active = group
	group.focused = item
	return true
}

// detach 将首个标签留在原组前，其余移到组后。当前标签不变。
func (layout *tabLayout) detach(target *tab) bool {
	group := layout.groupFor(target)

	if group == nil || group.root.split == nil {
		return false
	}
	index := slices.Index(layout.groups, group)

	if group.root.firstTab() != target {
		index++
	}
	isActive := layout.current() == target
	group.remove(target)
	single := &tabGroup{root: pane{tab: target}}
	layout.groups = slices.Insert(layout.groups, index, single)

	if isActive {
		layout.active = single
	}
	return true
}

// unsplit 按原顺序展开整个分屏，原焦点标签单独显示。
func (layout *tabLayout) unsplit(target *tab) bool {
	group := layout.groupFor(target)

	if group == nil || group.root.split == nil {
		return false
	}
	index := slices.Index(layout.groups, group)
	var singles []*tabGroup

	for item := range group.all {
		single := &tabGroup{root: pane{tab: item}}
		singles = append(singles, single)

		if layout.active == group && group.focused == item {
			layout.active = single
		}
	}
	layout.groups = slices.Replace(layout.groups, index, index+1, singles...)
	return true
}
