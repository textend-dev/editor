package app

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/language"
	"github.com/textend-dev/editor/internal/text"
	"github.com/textend-dev/editor/internal/theme"
	"github.com/textend-dev/editor/locales"
)

// commandSpec 描述一个命令，带参数的命令只在进入参数层时生成候选。
type commandSpec struct {
	Name      string
	Doc       string
	IsEnabled bool
	Args      func() []paletteItem
	Run       func(*mygo.Window) error
}

// paletteItem 是补全栏中的候选项。Matches 补充显示名称之外的匹配。
type paletteItem struct {
	ID       string
	Label    string
	Doc      string
	IsActive bool
	HasArgs  bool
	Matches  func(string) bool
	Preview  func()
	Run      func(*mygo.Window) error
}

// key 用稳定 ID 区分同名候选，未提供 ID 的命令和参数按显示名称跟踪。
func (item paletteItem) key() string { return cmp.Or(item.ID, item.Label) }

// paletteResolution 保存已排序的补全结果及其所在的命令或参数层。
type paletteResolution struct {
	Items      []paletteItem
	Filter     string
	Command    string
	CommandDoc string
}

// description 返回当前参数层或选中命令的说明。
func (resolution paletteResolution) description(selected int) string {
	switch {
	case resolution.Command != "":
		return resolution.CommandDoc
	case selected >= 0 && selected < len(resolution.Items):
		return resolution.Items[selected].Doc
	case len(resolution.Items) > 0 && resolution.Items[0].Label == resolution.Filter:
		return resolution.Items[0].Doc
	default:
		return ""
	}
}

// paletteContext 保存影响候选或说明的状态，便于跳过与命令无关的界面更新。
type paletteContext struct {
	hasTab              bool
	split               *split
	hasDocument         bool
	hasEditableDocument bool
	binding             *language.Binding
	formatterCount      int
	serverCount         int
	hasDiskPath         bool
	isSaveAsAvailable   bool
	encoding            string
	lineEnding          string
	language            *editor.Language
	theme               theme.Variant
}

// paletteContext 读取当前分屏、焦点文档和已提交的主题。
func (app *App) paletteContext() paletteContext {
	item := app.session.layout.current()
	doc := item.document()
	state := paletteContext{
		hasTab:      item != nil,
		split:       app.session.layout.visible().split,
		hasDocument: doc != nil,
		hasDiskPath: doc != nil && doc.Path != "",
		encoding:    text.EncodingLabel(doc),
		theme:       app.themes.ByID(app.committedThemeID()),
	}
	if doc != nil {
		page := item.content.(*textPage)
		state.hasEditableDocument = !doc.Editor.ReadOnly
		state.binding = page.binding
		state.formatterCount = len(state.binding.Formatters())
		state.serverCount = len(state.binding.Connections())
		state.isSaveAsAvailable = doc.CanSaveAs()
		state.lineEnding = text.LineEndingLabel(doc.Editor.Buffer)
		state.language = page.language()
	}
	return state
}

// localeArgs 按显示名称或语言标识筛选，确认后才切换界面语言。
func (app *App) localeArgs() []paletteItem {
	choices := localeChoices()
	current := i18n.Locale()
	items := make([]paletteItem, 0, len(choices))

	for _, choice := range choices {
		items = append(items, paletteItem{
			Label:    choice.Title,
			IsActive: choice.Value == current,
			Matches: func(filter string) bool {
				return strings.HasPrefix(strings.ToLower(choice.Value), filter)
			},
			Run: func(*mygo.Window) error {
				mygo.App.SetLocale(choice.Value)
				return nil
			},
		})
	}
	return items
}

// themeArgs 构造主题参数候选，并为其绑定预览和提交。
func (app *App) themeArgs(current string) []paletteItem {
	// 命令栏打开时，后台入口仍可能完成主题注册。
	if app.extensions != nil {
		app.extensions.statuses.Get()
	}
	variants := app.themes
	items := make([]paletteItem, 0, len(variants))

	for _, variant := range variants {
		items = append(items, paletteItem{
			ID:       variant.ID,
			Label:    variant.Name,
			IsActive: current == variant.ID,
			Matches:  func(filter string) bool { return strings.Contains(strings.ToLower(variant.ID), filter) },
			Preview:  func() { app.applyThemeVariant(variant.ID) },
			Run: func(window *mygo.Window) error {
				return app.setTheme(window, variant.ID)
			},
		})
	}
	return items
}

func (app *App) encodingArgs(current string, isSave bool) []paletteItem {
	encodings := text.Encodings()
	items := make([]paletteItem, 0, len(encodings))

	for _, encoding := range encodings {
		items = append(items, paletteItem{
			Label:    encoding.ID,
			IsActive: encoding.ID == current,
			Matches:  func(filter string) bool { return matchesEncoding(encoding, filter) },
			Run: func(window *mygo.Window) error {
				return app.applyEncoding(window, isSave, encoding.ID)
			},
		})
	}
	return items
}

// eolArgs 构造行尾参数候选，Mixed 状态下没有生效的目标项。
func (app *App) eolArgs(current string) []paletteItem {
	items := make([]paletteItem, 0, len(eolOptions))

	for _, option := range eolOptions {
		items = append(items, paletteItem{
			Label:    option.Label,
			Doc:      option.Description,
			IsActive: option.Label == current,
			Run: func(*mygo.Window) error {
				app.applyLineEnding(app.session.activeDoc(), option.Ending)
				return nil
			},
		})
	}
	return items
}

// serverCommand 只有多个可选连接时才进入参数层。连接数相同也可能有服务器被替换。
func (app *App) serverCommand(name, description string, count int, list func() []*language.Connection, run func(*language.Connection)) commandSpec {
	command := commandSpec{Name: name, Doc: description, IsEnabled: count > 0}

	if count == 1 {
		command.Run = func(*mygo.Window) error {
			run(list()[0])
			return nil
		}
	} else if count > 1 {
		command.Args = func() []paletteItem {
			app.window.revision.Get()
			servers := list()
			items := make([]paletteItem, 0, len(servers))

			for _, server := range servers {
				items = append(items, paletteItem{
					ID:    server.ExtensionID(),
					Label: serverLabel(server, servers),
					Run: func(*mygo.Window) error {
						run(server)
						return nil
					},
				})
			}
			return items
		}
	}
	return command
}

// commandSpecs 返回按字母顺序排列的命令定义。
func (app *App) commandSpecs(state paletteContext) []commandSpec {
	return []commandSpec{
		{
			Name:      "check-updates",
			Doc:       locales.CommandCheckUpdates(),
			IsEnabled: true,
			Run:       app.checkForUpdates,
		},
		{
			Name:      "close-all",
			Doc:       locales.CommandCloseAll(),
			IsEnabled: state.hasTab,
			Run:       app.closeAllTabs,
		},
		{
			Name:      "close-below",
			Doc:       locales.CommandCloseBelow(),
			IsEnabled: state.hasTab,
			Run: func(window *mygo.Window) error {
				return app.closeTabsBelow(window, app.session.layout.current())
			},
		},
		{
			Name:      "close-others",
			Doc:       locales.CommandCloseOthers(),
			IsEnabled: state.hasTab,
			Run: func(window *mygo.Window) error {
				return app.closeOtherTabs(window, app.session.layout.current())
			},
		},
		{
			Name:      "close-tab",
			Doc:       locales.CommandCloseTab(ui.ShortcutText(ui.Cmd, ui.KeyW)),
			IsEnabled: state.hasTab,
			Run:       app.closeActiveTab,
		},
		{
			Name:      "detect-encoding",
			Doc:       locales.CommandDetectEncoding(),
			IsEnabled: state.hasEditableDocument && state.hasDiskPath,
			Run:       app.detectActiveEncoding,
		},
		{
			Name:      "extensions",
			Doc:       locales.CommandExtensions(),
			IsEnabled: true,
			Run:       app.openExtensions,
		},
		{
			Name:      "find",
			Doc:       locales.CommandFind(ui.ShortcutText(ui.Cmd, ui.KeyF)),
			IsEnabled: state.hasDocument,
			Run:       app.runEditorCommand(editor.Find),
		},
		app.serverCommand("format-document", locales.CommandFormatDocument(),
			state.formatterCount, state.binding.Formatters, state.binding.Format),
		{
			Name:      "language",
			Doc:       locales.CommandLanguage(languageName(state.language)),
			IsEnabled: state.hasDocument,
			Args:      func() []paletteItem { return app.languageArgs(state.language) },
		},
		{
			Name:      "line-ending",
			Doc:       locales.CommandLineEnding(state.lineEnding),
			IsEnabled: state.hasEditableDocument,
			Args:      func() []paletteItem { return app.eolArgs(state.lineEnding) },
		},
		{
			Name:      "locale",
			Doc:       locales.CommandLocale(),
			IsEnabled: true,
			Args:      app.localeArgs,
		},
		{
			Name:      "new-file",
			Doc:       locales.CommandNewFile(ui.ShortcutText(ui.Cmd, ui.KeyN)),
			IsEnabled: true,
			Run:       app.newFile,
		},
		{
			Name:      "open-file",
			Doc:       locales.CommandOpenFile(ui.ShortcutText(ui.Cmd, ui.KeyO)),
			IsEnabled: true,
			Run:       app.openFile,
		},
		{
			Name:      "open-settings",
			Doc:       locales.CommandOpenSettings(ui.ShortcutText(ui.Cmd, ui.KeyComma)),
			IsEnabled: true,
			Run:       app.openSettings,
		},
		{
			Name:      "remove-from-split",
			Doc:       locales.CommandRemoveFromSplit(),
			IsEnabled: state.split.hasNestedSplit(),
			Run: func(*mygo.Window) error {
				app.session.detach(app.session.layout.current())
				return nil
			},
		},
		{
			Name:      "reopen-encoding",
			Doc:       locales.CommandReopenEncoding(state.encoding),
			IsEnabled: state.hasEditableDocument,
			Args:      func() []paletteItem { return app.encodingArgs(state.encoding, false) },
		},
		{
			Name:      "replace",
			Doc:       locales.CommandReplace(ui.ShortcutText(ui.Cmd|ui.Alt, ui.KeyF)),
			IsEnabled: state.hasEditableDocument,
			Run:       app.runEditorCommand(editor.FindReplace),
		},
		app.serverCommand("restart-language-server", locales.CommandRestartLanguageServer(),
			state.serverCount, state.binding.Connections, (*language.Connection).Restart),
		{
			Name:      "save",
			Doc:       locales.CommandSave(ui.ShortcutText(ui.Cmd, ui.KeyS)),
			IsEnabled: state.hasEditableDocument,
			Run:       app.saveActive,
		},
		{
			Name:      "save-as",
			Doc:       locales.CommandSaveAs(ui.ShortcutText(ui.Cmd|ui.Shift, ui.KeyS)),
			IsEnabled: state.isSaveAsAvailable,
			Run:       app.saveActiveAs,
		},
		{
			Name:      "save-encoding",
			Doc:       locales.CommandSaveEncoding(),
			IsEnabled: state.hasEditableDocument,
			Args:      func() []paletteItem { return app.encodingArgs(state.encoding, true) },
		},
		{
			Name:      "theme",
			Doc:       locales.CommandTheme(state.theme.Name),
			IsEnabled: true,
			Args:      func() []paletteItem { return app.themeArgs(state.theme.ID) },
		},
		{
			Name:      "unsplit",
			Doc:       locales.CommandUnsplit(),
			IsEnabled: state.split != nil,
			Run: func(*mygo.Window) error {
				app.session.unsplit(app.session.layout.current())
				return nil
			},
		},
	}
}

// resolvePalette 返回命令或参数补全，前缀匹配排在子串匹配之前。
func (app *App) resolvePalette(query string, state paletteContext) paletteResolution {
	raw := strings.TrimPrefix(query, ">")
	specs := app.commandSpecs(state)

	if command, args, hasArgs := strings.Cut(raw, " "); hasArgs {
		name := strings.ToLower(strings.TrimSpace(command))

		for _, spec := range specs {
			if spec.IsEnabled && spec.Args != nil && spec.Name == name {
				return paletteResolution{
					Items:      matchPaletteItems(spec.Args(), strings.ToLower(strings.TrimSpace(args))),
					Command:    spec.Name,
					CommandDoc: spec.Doc,
				}
			}
		}
	}

	items := make([]paletteItem, 0, len(specs))

	for _, spec := range specs {
		if spec.IsEnabled {
			items = append(items, paletteItem{
				Label:   spec.Name,
				Doc:     spec.Doc,
				HasArgs: spec.Args != nil,
				Run:     spec.Run,
			})
		}
	}
	filter := strings.ToLower(strings.TrimSpace(raw))
	return paletteResolution{Items: matchPaletteItems(items, filter), Filter: filter}
}

// matchPaletteItems 优先列出完整名称，再按前缀、子串和其他匹配分组，组内保留原序。
func matchPaletteItems(items []paletteItem, filter string) []paletteItem {
	if filter == "" {
		return items
	}
	var exact, prefixes, substrings, additionalMatches []paletteItem

	for _, item := range items {
		label := strings.ToLower(item.Label)

		switch {
		case label == filter:
			exact = append(exact, item)
		case strings.HasPrefix(label, filter):
			prefixes = append(prefixes, item)
		case strings.Contains(label, filter):
			substrings = append(substrings, item)
		case item.Matches != nil && item.Matches(filter):
			additionalMatches = append(additionalMatches, item)
		}
	}
	return slices.Concat(exact, prefixes, substrings, additionalMatches)
}

func (app *App) runEditorCommand(command editor.Command) func(*mygo.Window) error {
	return func(*mygo.Window) error {
		if doc := app.session.activeDoc(); doc != nil {
			doc.Editor.Run(command)
		}
		return nil
	}
}
