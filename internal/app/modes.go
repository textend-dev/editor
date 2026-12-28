package app

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/language"
)

// modeKey 在扩展重新注册后仍能标识同一个模式。空值代表手选纯文本。
type modeKey struct {
	extensionID string
	modeID      string
}

// languageName 只显示模式的原名，未绑定语言时使用编辑器的纯文本名称。
func languageName(mode *editor.Language) string {
	if mode == nil {
		return "Plain Text"
	}
	return mode.Name
}

// languageArgs 为状态栏和命令面板构造相同的候选。只有重名项需要标出来源。
func (app *App) languageArgs(current *editor.Language) []paletteItem {
	type choice struct {
		key  modeKey
		mode *editor.Language
	}
	choices := []choice{{}}
	counts := map[string]int{languageName(nil): 1}

	for extensionID, mode := range app.modes {
		choices = append(choices, choice{modeKey{extensionID, mode.ID}, mode.Language})
		counts[mode.Language.Name]++
	}
	slices.SortStableFunc(choices[1:], func(left, right choice) int {
		return cmp.Or(strings.Compare(left.mode.Name, right.mode.Name), strings.Compare(left.key.extensionID, right.key.extensionID))
	})
	items := make([]paletteItem, 0, len(choices))

	for _, option := range choices {
		name := languageName(option.mode)
		key := option.key
		var id string

		if option.mode != nil {
			id = key.extensionID + "/" + key.modeID

			if counts[name] > 1 {
				name += " (" + id + ")"
			}
		}
		items = append(items, paletteItem{
			ID:       id,
			Label:    name,
			IsActive: current == option.mode,
			Matches: func(filter string) bool {
				return strings.Contains(strings.ToLower(key.modeID), filter)
			},
			Run: func(*mygo.Window) error {
				app.selectLanguage(key)
				return nil
			},
		})
	}
	return items
}

// sameLanguageChoices 忽略每次生成的回调，按顺序比较模式身份、显示名称和当前选择。
func sameLanguageChoices(left, right []paletteItem) bool {
	return slices.EqualFunc(left, right, func(a, b paletteItem) bool {
		return a.ID == b.ID && a.Label == b.Label && a.IsActive == b.IsActive
	})
}

// selectLanguage 只记住当前标签的选择，不改变文件关联或其他同名文档。
func (app *App) selectLanguage(key modeKey) {
	page := app.session.layout.current().content.(*textPage)
	page.manualMode = &key

	if app.bindLanguage(page) {
		app.invalidateWindow()
	}
}

// modes 从主线程收到的扩展快照中枚举提供方和模式，不另存语言列表。
func (app *App) modes(yield func(string, language.Mode) bool) {
	if app.extensions == nil {
		return
	}
	for _, status := range app.extensions.statuses.Get() {
		for _, mode := range status.Languages() {
			if !yield(status.Selected().ID, mode) {
				return
			}
		}
	}
}

// fileLanguage 只匹配实际文件名。无路径的文档不使用 Untitled 作为匹配依据。
func (app *App) fileLanguage(path string) language.Mode {
	if path == "" {
		return language.Mode{}
	}
	return language.Match(filepath.Base(path), app.modes)
}

// resolveLanguage 保留仍可用的手选模式。模式被撤销时清除选择，重新按文件名匹配。
func (app *App) resolveLanguage(page *textPage) language.Mode {
	if key := page.manualMode; key != nil {
		if *key == (modeKey{}) {
			return language.Mode{}
		}
		for owner, mode := range app.modes {
			if owner == key.extensionID && mode.ID == key.modeID {
				return mode
			}
		}
		page.manualMode = nil
	}
	return app.fileLanguage(page.doc.Path)
}

// bindLanguage 按实例比较规则，重载同名模式时也要切换到新的分词器。
func (app *App) bindLanguage(page *textPage) bool {
	mode := app.resolveLanguage(page)

	isModeChanged := page.language() != mode.Language
	previous := page.binding.Connections()
	app.bindServers(page, mode)

	if isModeChanged {
		page.doc.SetLanguage(mode.Language)
	}
	return isModeChanged || !slices.Equal(previous, page.binding.Connections())
}

// refreshModes 对所有文本页重新匹配，焦点文档的语言变化时同步状态栏。
func (app *App) refreshModes() {
	active := app.session.layout.current()

	for item := range app.session.layout.all {
		page, ok := item.content.(*textPage)

		if !ok {
			continue
		}
		if app.bindLanguage(page) && item == active {
			app.invalidateWindow()
		}
	}
}
