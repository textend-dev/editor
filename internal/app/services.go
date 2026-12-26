package app

import (
	"github.com/egoist/mygo/ui/editor"
)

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
