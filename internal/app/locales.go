package app

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/locales"
)

// localePacks 只记录每个扩展提供的语言，卸载后即使目录已删除也能撤销译文。
type localePacks struct {
	catalog *i18n.Catalog
	tags    map[string][]string
}

type localeFiles struct {
	fs.FS
	catalog *i18n.Catalog
}

// ReadFile 在 MyGo 首次读取该语言时转换键名，保留原始值供它逐条解析和回退。
func (files localeFiles) ReadFile(name string) ([]byte, error) {
	data, err := fs.ReadFile(files.FS, name)

	if err != nil {
		return nil, err
	}
	var messages map[string]jsontext.Value

	if err := json.Unmarshal(data, &messages); err != nil {
		return nil, err
	}
	mapped := make(map[string]jsontext.Value, len(messages))

	for key, value := range messages {
		if _, _, ok := files.catalog.Message(files.catalog.Source(), key); ok {
			mapped[key] = value
		} else if native := nativeMessageKey(key); native != "" {
			mapped[native] = value
		}
	}
	return json.Marshal(mapped)
}

// MyGo 的应用菜单键自带 menu 前缀，其他控件的键不含 Textend 的模块名。
func nativeMessageKey(key string) string {
	for _, module := range []string{"menu", "editor", "findBar", "text", "fileDialog", "split"} {
		suffix, ok := strings.CutPrefix(key, module)

		if !ok || suffix == "" || suffix[0] < 'A' || suffix[0] > 'Z' {
			continue
		}
		if module == "menu" {
			return "mygo." + key
		}
		return "mygo." + strings.ToLower(suffix[:1]) + suffix[1:]
	}
	return ""
}

// load 只恢复首屏使用的语言。其余语言等各自的入口主动注册。
func (packs *localePacks) load(catalog *i18n.Catalog, statuses []extension.Status, saved string) error {
	packs.catalog = catalog
	packs.tags = make(map[string][]string)

	for _, status := range statuses {
		files, err := status.ReadDisplayLanguage(saved)

		if err != nil {
			return err
		}
		if files != nil {
			return packs.refresh(status.Selected().PackageName, files)
		}
	}
	return nil
}

// close 退出时只释放实例提供的译文，保留 MyGo 已保存的用户选择。
func (packs *localePacks) close() {
	for _, tags := range packs.tags {
		packs.catalog.Remove(tags...)
	}
	clear(packs.tags)
}

// refreshAll 启动时按本次注册更新语言归属，最后才撤销无人提供的首屏译文。
func (packs *localePacks) refreshAll(statuses []extension.Status) error {
	var remaining []string

	for _, tags := range packs.tags {
		remaining = append(remaining, tags...)
	}
	clear(packs.tags)
	var err error

	for _, status := range statuses {
		files := status.DisplayLanguages()

		if files == nil {
			continue
		}
		var setErr error
		remaining, setErr = packs.replace(status.Selected().PackageName, files, remaining)

		if setErr != nil {
			err = errors.Join(err, setErr)
		}
	}
	return errors.Join(err, packs.remove(remaining))
}

// refresh 单包操作只能替换或撤销该扩展自己的译文。
func (packs *localePacks) refresh(packageName string, languages fs.FS) error {
	previous := packs.tags[packageName]
	delete(packs.tags, packageName)
	remaining, err := packs.replace(packageName, languages, previous)
	return errors.Join(err, packs.remove(remaining))
}

// replace 原位更新译文，返回尚未被本次注册替换的旧语言。
func (packs *localePacks) replace(packageName string, languages fs.FS, previous []string) ([]string, error) {
	if languages == nil {
		return previous, nil
	}
	tags, err := fs.Glob(languages, "*.json")

	if err != nil || len(tags) == 0 {
		return previous, err
	}
	installed := packs.catalog.Languages()

	for index, filename := range tags {
		tag := strings.TrimSuffix(filename, ".json")

		if slices.Contains(installed, tag) && !slices.Contains(previous, tag) {
			return previous, fmt.Errorf("display language %q is already installed", tag)
		}
		tags[index] = tag
	}
	if err := packs.catalog.Set(localeFiles{languages, packs.catalog}); err != nil {
		return previous, err
	}
	packs.tags[packageName] = tags
	return slices.DeleteFunc(previous, func(tag string) bool {
		return slices.Contains(tags, tag)
	}), nil
}

// remove 只在当前语言确实不可用时将 MyGo 保存的选择改为英语。
func (packs *localePacks) remove(tags []string) error {
	if len(tags) == 0 {
		return nil
	}
	if err := packs.catalog.Remove(tags...); err != nil {
		return err
	}
	if mygo.App.IsReady() && slices.Contains(tags, mygo.App.ChosenLocale()) {
		mygo.App.SetLocale(packs.catalog.Source())
	}
	return nil
}

// startupLocale 首次启动和语言包不可用时使用内置英语。
func startupLocale(catalog *i18n.Catalog, saved string) string {
	if slices.Contains(catalog.Languages(), saved) {
		return saved
	}
	return catalog.Source()
}

// localeChoices 让菜单、命令面板和设置共用语言标识与本名。
func localeChoices() []settings.Choice {
	tags := locales.Catalog.Languages()
	choices := make([]settings.Choice, 0, len(tags))

	for _, tag := range tags {
		choices = append(choices, settings.Choice{Value: tag, Title: i18n.Autonym(tag)})
	}
	return choices
}

// localeMenu 标记当前界面语言，选择后保留原编辑器状态。
func (app *App) localeMenu() *mygo.MenuItem {
	menu := &mygo.MenuItem{ID: "locale", Label: locales.MenuLanguage()}
	current := i18n.Locale()

	for _, choice := range localeChoices() {
		menu.Submenu = append(menu.Submenu, &mygo.MenuItem{
			Label:   choice.Title,
			Type:    mygo.MenuItemRadio,
			Checked: current == choice.Value,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				app.closeOverlay()
				mygo.App.SetLocale(choice.Value)
			},
		})
	}
	return menu
}
