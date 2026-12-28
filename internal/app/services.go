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

// bindServers 从模式所属的同一次注册快照读取服务器，其他扩展的同名模式不参与匹配。
func (app *App) bindServers(page *textPage, current *editor.Language) {
	if current != nil && page.doc.Path != "" && app.extensions != nil {
		for _, status := range app.extensions.statuses.Get() {
			if len(status.Servers()) == 0 {
				continue
			}

			for _, mode := range status.Languages() {
				if mode.Language == current {
					pkg := status.Selected()
					config := app.extensions.settings[pkg.PackageName]
					page.binding = app.session.services.Bind(page.binding, page.doc.Editor, page.doc.Path, pkg.ID, mode, status.Servers(), config.serverConfig)
					return
				}
			}
		}
	}
	page.binding.Close()
	page.binding = nil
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
