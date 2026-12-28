package app

import (
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/language"
	"github.com/textend-dev/editor/internal/text"
	"github.com/textend-dev/editor/locales"
)

// language 选择菜单总是比较扩展注册的模式，折叠范围变化不会取消选中。
func (page *textPage) language() *editor.Language {
	if page.binding != nil {
		return page.binding.Language()
	}
	return page.doc.Editor.Buffer.Language()
}

func (app *App) bindServers(page *textPage, mode language.Mode) {
	var providers []language.Provider

	if mode.Language != nil && page.doc.Path != "" {
		for _, status := range app.extensions.statuses.Get() {
			servers := status.Servers()

			if len(servers) == 0 {
				continue
			}
			pkg := status.Selected()
			providers = append(providers, language.Provider{
				ExtensionID: pkg.ID, Servers: servers, Config: app.extensions.settings[pkg.PackageName].serverConfig,
			})
		}
	}
	page.binding = app.session.services.Bind(page.binding, page.doc.Editor, page.doc.Path, mode, providers...)
}

// isEditorVisible 分屏中未获得焦点的编辑器也需要接收跨文件诊断。
func (session *session) isEditorVisible(state *editor.State) bool {
	if group := session.layout.active; group != nil {
		for item := range group.all {
			if doc := item.document(); doc != nil && doc.Editor == state {
				return true
			}
		}
	}
	return false
}

// activeBinding 只读取当前焦点标签上的语言服务，不因打开命令面板切换目标。
func (app *App) activeBinding() *language.Binding {
	if item := app.session.layout.current(); item != nil {
		if page, ok := item.content.(*textPage); ok {
			return page.binding
		}
	}
	return nil
}

// documentServers 状态栏和命令面板共用当前文档的有序连接。
func (app *App) documentServers() []*language.Connection { return app.activeBinding().Connections() }

// goToDefinition 复用应用打开文件的路径解析、标签选择和文件监听。
func (app *App) goToDefinition(target language.Location) {
	path, err := resolveFilePath(target.URI, "")

	if err != nil {
		_ = app.showError(app.window.native, locales.ErrorOpen(), err)
		return
	}
	_ = app.openAt(app.window.native, path, locales.ErrorOpen(), func(doc *text.Document) {
		snapshot := doc.Editor.Buffer.Snapshot()
		offset := target.Offset(snapshot)
		doc.Editor.Select(offset, offset)
		doc.Editor.ScrollTo(snapshot.LineOf(offset))
	})
}
