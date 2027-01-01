package app

import (
	"fmt"
	"slices"

	"github.com/textend-dev/editor/internal/hotexit"
)

// saveGroups 按顶层顺序记录全部布局及各自的焦点。
func (layout *tabLayout) saveGroups() hotexit.State {
	state := hotexit.State{
		TabsCollapsed: layout.isCollapsed,
		Active:        slices.Index(layout.groups, layout.active),
		Groups:        make([]hotexit.Group, len(layout.groups)),
	}

	for index, group := range layout.groups {
		saved := &state.Groups[index]
		saved.Root = group.root.save()

		if group.focused != nil {
			saved.FocusedID = group.focused.id
		}
	}
	return state
}

// save 仅在叶子中记录标签 ID，正文和编辑状态由标签内容单独保存。
func (root pane) save() hotexit.Pane {
	if root.tab != nil {
		return hotexit.Pane{TabID: root.tab.id}
	}
	branch := root.split
	return hotexit.Pane{Split: &hotexit.Split{
		First:        branch.first.save(),
		Second:       branch.second.save(),
		IsVertical:   branch.isVertical,
		FirstPercent: branch.firstPercent,
	}}
}

// restoreLayout 用索引中声明的标签 ID 还原各组，确保每个标签恰好占一个叶子。
func restoreLayout(state *hotexit.State, tabs map[string]*tab) (tabLayout, error) {
	if state.Active < 0 || state.Active >= len(state.Groups) {
		return tabLayout{}, fmt.Errorf("session: invalid active group %d", state.Active)
	}
	layout := tabLayout{isCollapsed: state.TabsCollapsed, groups: make([]*tabGroup, len(state.Groups))}

	for index, saved := range state.Groups {
		root, err := restorePane(saved.Root, tabs)

		if err != nil {
			return tabLayout{}, fmt.Errorf("session: group %d: %w", index+1, err)
		}
		group := &tabGroup{root: root}

		if root.split != nil {
			group.focused = tabs[saved.FocusedID]

			if !root.contains(group.focused) {
				return tabLayout{}, fmt.Errorf("session: invalid focus %q in group %d", saved.FocusedID, index+1)
			}
		} else if saved.FocusedID != "" {
			return tabLayout{}, fmt.Errorf("session: unexpected focus %q for standalone tab %q", saved.FocusedID, root.tab.id)
		}
		layout.groups[index] = group
	}

	for id, item := range tabs {
		if item == nil {
			return tabLayout{}, fmt.Errorf("session: tab %q missing from layout", id)
		}
	}
	layout.active = layout.groups[state.Active]
	return layout, nil
}

// restorePane 在首次遇到叶子时创建标签，拒绝未声明或重复使用的 ID。
func restorePane(saved hotexit.Pane, tabs map[string]*tab) (pane, error) {
	branch := saved.Split

	if branch == nil {
		if item, ok := tabs[saved.TabID]; !ok || item != nil {
			return pane{}, fmt.Errorf("unknown or repeated tab %q", saved.TabID)
		}
		item := &tab{id: saved.TabID}
		tabs[saved.TabID] = item
		return pane{tab: item}, nil
	}
	if saved.TabID != "" || !(branch.FirstPercent > 0 && branch.FirstPercent < 100) {
		return pane{}, fmt.Errorf("invalid split for tab %q with ratio %g", saved.TabID, branch.FirstPercent)
	}

	first, err := restorePane(branch.First, tabs)

	if err != nil {
		return pane{}, err
	}
	second, err := restorePane(branch.Second, tabs)

	if err != nil {
		return pane{}, err
	}
	return pane{split: &split{
		first:        first,
		second:       second,
		isVertical:   branch.IsVertical,
		firstPercent: branch.FirstPercent,
	}}, nil
}
