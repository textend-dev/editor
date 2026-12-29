package app

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/locales"
)

const settingsInset = 20

// settingsPage 保留两个视图各自的搜索词与滚动位置。设置值跟随配置文件。
type settingsPage struct {
	isExtensions            *ui.Signal[bool]
	application, extensions settingsView
	target                  *ui.Signal[string]
	pending                 *ui.Signal[[]settingsEdit]
	host                    *extensionHost
	groups                  func() []settingGroup
	current                 func() settings.Config
	draft                   func(*extensionSettings) settingsDraft
	commit                  func(*extensionSettings, []settings.Change)
	editServer              func(*extensionSettings, bool)
	confirm                 func(string) bool
}

// settingsDraft 同一版本的配置只解析一次，光标或选区变化不影响正文。
type settingsDraft struct {
	buffer  *editor.Buffer
	version uint64
}

// settingsEdit 在已打开的 JSON 等待写盘时保留控件输入，实际配置仍以保存结果为准。
type settingsEdit struct {
	config  *extensionSettings
	changes []settings.Change
}

type settingsView struct {
	search *ui.Signal[string]
	scroll *ui.ScrollState
}

// openSettings 菜单、快捷键和命令面板共用同一个设置标签页。
func (app *App) openSettings(window *mygo.Window) error {
	if app.session.byPath(app.settings.Path) == nil {
		if err := app.settings.EnsureFile(); err != nil {
			return app.showError(window, locales.ErrorOpenSettings(), err)
		}
	}
	openPage(app, app.newSettingsPage)
	return nil
}

// newSettingsPage 恢复会话时只创建页面状态，显示时再读取当前配置。
func (app *App) newSettingsPage() *settingsPage {
	page := &settingsPage{
		isExtensions: ui.NewSignal(false),
		target:       ui.NewSignal(""),
		application:  settingsView{ui.NewSignal(""), ui.NewScrollState()},
		extensions:   settingsView{ui.NewSignal(""), ui.NewScrollState()},
		host:         app.extensions,
		groups:       app.applicationSettings,
		confirm:      app.confirmRestore,
		pending:      ui.NewSignalFunc([]settingsEdit(nil), nil),
		current: func() settings.Config {
			app.window.revision.Get()
			// 控件显示当前可用的主题，保留配置文件中的选择，忽略命令栏预览。
			config := app.settings.Current()
			config.Theme = app.themes.ByID(config.Theme).ID
			return config
		},
	}
	page.commit = func(config *extensionSettings, changes []settings.Change) {
		app.commitSettings(page, config, changes)
	}
	page.draft = func(config *extensionSettings) settingsDraft {
		app.window.revision.Get()
		doc := app.session.byStoredPath(config.documentPath)

		if doc != nil {
			version := doc.Editor.Version()

			if doc.IsDirty() || slices.ContainsFunc(page.pending.Get(), func(edit settingsEdit) bool { return edit.config == config }) {
				return settingsDraft{doc.Editor.Buffer, version}
			}
		}
		return settingsDraft{}
	}
	page.editServer = func(config *extensionSettings, isEditing bool) {
		// 已打开的 JSON 在后台逐次保存，输入的开始和结束也要与这些写入保持相同的顺序。
		apply := func() error {
			if isEditing {
				config.beforeEdit = config.values.Peek()
			} else {
				previous := config.beforeEdit
				config.beforeEdit = nil
				page.host.refreshServerSettings(config, previous)
			}
			return nil
		}

		if app.session.byPath(config.path) != nil {
			app.session.files.submit(apply)
		} else {
			apply()
		}
	}
	return page
}

// serverInput 输入时照常保存，只有完成一轮编辑才把结果交给服务器。单项恢复直接走 commit。
func (page *settingsPage) serverInput(config *extensionSettings, commit func(any)) (func(any), func()) {
	isEditing := false
	edit := func(next any) {
		if !isEditing {
			isEditing = true
			page.editServer(config, true)
		}
		commit(next)
	}
	finish := func() {
		if isEditing {
			isEditing = false
			page.editServer(config, false)
		}
	}
	return edit, finish
}

// confirmRestore 只确认组级恢复，取消时保留当前值。
func (app *App) confirmRestore(name string) bool {
	result, err := app.dialogs.Confirm(mygo.MessageOptions{
		Parent: app.window.native, Title: locales.SettingsTitle(), Type: mygo.MessageWarning,
		Message: locales.SettingsConfirmRestore(name),
		Buttons: []string{locales.DialogRestoreDefaults(), locales.DialogCancel()}, DefaultButton: 1, CancelButton: 1,
	})
	if err != nil {
		app.showError(nil, locales.ErrorRestoreDefaults(), err)
		return false
	}
	return result.Button == 0
}

// commitSettings 同组修改只保存一次，界面语言单独交给 MyGo 记录。
func (app *App) commitSettings(page *settingsPage, config *extensionSettings, changes []settings.Change) {
	var locale string

	if index := slices.IndexFunc(changes, func(change settings.Change) bool { return change.Path == nil }); index >= 0 {
		locale = changes[index].Value.(string)
		changes = slices.Delete(changes, index, index+1)
	}
	if len(changes) == 0 {
		mygo.App.SetLocale(locale)
		return
	}
	doc, err := app.writeSettings(nil, config, changes, locales.ErrorSaveSettings())

	if err != nil {
		return
	}
	if doc != nil && app.session.files.hasWork() {
		// 保存与收尾按同一队列依次完成。慢速读写期间仍可继续输入，早先的结果不会盖掉新值。
		page.pending.Set(append(page.pending.Peek(), settingsEdit{config: config, changes: changes}))
		app.session.files.submit(func() error {
			edits := page.pending.Peek()
			edits[0] = settingsEdit{}
			page.pending.Set(edits[1:])

			if locale != "" && !doc.IsDirty() {
				mygo.App.SetLocale(locale)
			}
			return nil
		})
		return
	}
	if locale != "" {
		mygo.App.SetLocale(locale)
	}
}

// showExtension 清除扩展搜索并定位到所选分组，应用页保持原样。
func (page *settingsPage) showExtension(id string) {
	page.extensions.search.Set("")
	page.isExtensions.Set(true)
	page.target.Set(id)
}

func (*settingsPage) title() string { return locales.SettingsTitle() }

// mount 只在切换视图时重建搜索框，输入时只筛选下方的设置项。
func (page *settingsPage) mount() ui.Element {
	root := ui.Column().Focusable().Label(locales.SettingsTitle).Style(
		style.Background(style.Palette.Background), style.Overflow(style.Clip), style.FontSize(12), style.TextColor(style.Palette.Text))
	size := root.Size()
	width := func() float32 { return size.Get().Width }
	return root.Children(func() {
		pageTabs(locales.SettingsApplication, locales.ExtensionsTitle, page.isExtensions, settingsInset, nil)
		ui.DynamicOn(page.isExtensions.Get, func(isExtensions bool) {
			view := page.application

			if isExtensions {
				view = page.extensions
			}
			pageSearch(view.search, locales.SettingsSearch, settingsInset, func() { view.scroll.ScrollTo(0, 0) }, nil)
			ui.Dynamic(func() {
				query := strings.ToLower(strings.TrimSpace(view.search.Get()))
				groups := ui.NewMemoFunc(func() []settingGroup { return page.visibleGroups(isExtensions, query) }, nil)
				render := func(group settingGroup) { page.renderGroup(group, width, query == "") }
				list := func() {
					if isExtensions {
						// 安装其他扩展时保留正在编辑的控件，切换版本时只重建对应组。
						ui.For(groups, func(group settingGroup) *extensionSettings { return group.config }, render)
						return
					}
					ui.For(groups, func(group settingGroup) string { return cmp.Or(group.parent, group.id) }, render)
				}
				ui.Show(func() bool { return len(groups.Get()) > 0 }, func() {
					ui.ScrollView().TrackScroll(view.scroll).Style(style.Width(style.Fill), style.Grow(1),
						style.Padding(0, settingsInset, 16, settingsInset)).Children(func() {
						divider := style.Rule{Width: 1, Color: style.Palette.Border}
						ui.Column().Dividers(divider).Style(style.Width(style.Fill), style.NoShrink(true), style.Gap(divider.Width)).Children(list)
					})
				}, func() {
					label := locales.SettingsNoMatches

					if query == "" {
						label = locales.SettingsNoExtensions
					}
					ui.Box().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Text(label)
					})
				})
			})
		})
	})
}

// visibleGroups 使用所选扩展版本的声明，搜索时保留原有分组和标题路径。
func (page *settingsPage) visibleGroups(isExtensions bool, query string) []settingGroup {
	var groups []settingGroup

	if !isExtensions {
		// 语言包和主题可以在相邻的扩展页中安装或移除。
		if page.host != nil {
			page.host.statuses.Get()
		}
		groups = page.groups()
	} else if page.host != nil {
		for _, status := range page.host.statuses.Get() {
			pkg := status.Selected()
			config := page.host.settings[pkg.PackageName]

			if config == nil {
				continue
			}
			groups = append(groups, settingGroup{
				id: pkg.ID, title: pkg.Name, fields: config.fields, config: config,
				hasLoadError: status.HasLoadError, isDisabled: !status.IsEnabled,
			})
		}
		slices.SortStableFunc(groups, func(first, second settingGroup) int {
			return strings.Compare(strings.ToLower(first.title), strings.ToLower(second.title))
		})
	}
	for index := range groups {
		groups[index].filter(query)
	}
	return slices.DeleteFunc(groups, func(group settingGroup) bool { return len(group.rows) == 0 })
}

// currentValue 扩展配置无效时，控件仍用声明的默认值展示，不将它作为生效值。
func (page *settingsPage) currentValue(group settingGroup, row settingRow) any {
	path := row.path

	if row.field.Type == settings.Array {
		if items := settingValue(group.arrays(), path); items != nil {
			return items
		}
		return cmp.Or(group.config.value(path), row.field.Default)
	}
	for _, edit := range slices.Backward(page.pending.Get()) {
		if edit.config != group.config {
			continue
		}

		for _, change := range edit.changes {
			if slices.Equal(change.Path, path) {
				return change.Value
			}
		}
	}
	if group.config != nil {
		return cmp.Or(group.config.value(path), row.field.Default)
	}
	if path == nil {
		return cmp.Or(i18n.Locale(), locales.Catalog.Source())
	}
	config := page.current()

	key := strings.Join(path, ".")

	switch key {
	case "theme":
		return config.Theme
	case "editor.lineNumbers":
		return config.Editor.LineNumbers
	case "editor.fontFamily":
		return config.Editor.FontFamily
	case "editor.noScrollPastEnd":
		return config.Editor.NoScrollPastEnd
	case "tabs.position":
		return config.Tabs.Position
	case "tabs.width":
		return config.Tabs.Width
	case "files.hotExit":
		return config.Files.HotExit
	}
	panic("unknown application setting: " + key)
}
