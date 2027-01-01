package app

import (
	"crypto/rand"
	"slices"

	"github.com/egoist/mygo"
	"github.com/textend-dev/editor/internal/text"
)

// openPage 打开唯一的内置页面，已有页面时恢复它所在的分屏和焦点。
func openPage[Page tabContent](app *App, create func() Page) Page {
	app.closeOverlay()

	if app.window.native == nil && mygo.App.IsReady() {
		app.focusWindow()
	}

	for item := range app.session.layout.all {
		if page, ok := item.content.(Page); ok {
			app.selectTab(item)
			return page
		}
	}
	page := create()
	app.session.layout.add(&tab{id: rand.Text(), content: page})
	app.session.notify()
	return page
}

// resetCaretBlink 重新设置空白标签的选区，重置光标闪烁。
func resetCaretBlink(doc *text.Document) {
	doc.Editor.SetSelections(doc.Editor.Selections()...)
}

// newFile 创建或复用空白标签，同时重置光标闪烁。
func (app *App) newFile(*mygo.Window) error {
	if bar := app.window.sidebar; bar != nil {
		bar.reset()
	}
	current := app.session.activeDoc()
	doc := app.session.openUntitled()

	if doc == current {
		app.window.focusContent()
	}
	resetCaretBlink(doc)
	return nil
}

func (app *App) closeActiveTab(window *mygo.Window) error {
	return app.closeTab(window, app.session.layout.current())
}

func (app *App) closeTab(window *mygo.Window, target *tab) error {
	if target == nil {
		return nil
	}
	return app.closeTabBatch(window, []*tab{target})
}

func (app *App) closeOtherTabs(window *mygo.Window, target *tab) error {
	if target == nil {
		return nil
	}
	return app.closeTabBatch(window, slices.DeleteFunc(app.session.layout.tabs(), func(item *tab) bool { return item == target }))
}

// closeTabsBelow 按当前侧栏顺序关闭目标以下的标签。
func (app *App) closeTabsBelow(window *mygo.Window, target *tab) error {
	items := app.session.layout.tabs()
	index := slices.Index(items, target)

	if index < 0 || index+1 >= len(items) {
		return nil
	}
	return app.closeTabBatch(window, items[index+1:])
}

// closeAllTabs 关闭全部标签后仍保留一个空白页。
func (app *App) closeAllTabs(window *mygo.Window) error {
	return app.closeTabBatch(window, app.session.layout.tabs())
}

// closeTabBatch 按传入顺序关闭。取消或保存失败时停止，已关闭的标签不再恢复。
func (app *App) closeTabBatch(window *mygo.Window, targets []*tab) error {
	app.session.files.flush()
	layout := &app.session.layout

	// 首次保存期间撤销到空白，仍须等保存结果确定路径后才能判断是否允许关闭。
	if len(targets) == 1 && !app.canCloseTab(targets[0]) {
		resetCaretBlink(targets[0].document())
		return nil
	}
	for _, item := range targets {
		previous := layout.current()
		doc := item.document()

		if !app.confirmSave(window, doc) {
			return nil
		}
		if !layout.close(item) {
			continue
		}
		if previous != item {
			layout.activate(previous)
		}
		if doc != nil {
			item.content.(*textPage).binding.Close()
			app.session.watcher.remove(doc)
		}
		app.session.notify()
	}
	if len(layout.groups) == 0 {
		app.ensureTab()
	}
	return nil
}

// canCloseTab 仅阻止关闭最后一个空白的未命名标签。
func (app *App) canCloseTab(item *tab) bool {
	return item != nil && (app.session.tabCount() != 1 || !item.document().IsBlankUntitled())
}
