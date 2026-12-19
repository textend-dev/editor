package app

import (
	"slices"

	"github.com/egoist/mygo"
	"github.com/xueelf/textend/internal/text"
)

// resetCaretBlink 重新设置空白标签的选区，重置光标闪烁。
func resetCaretBlink(doc *text.Document) {
	doc.Editor.SetSelections(doc.Editor.Selections()...)
}

// newFile 创建或复用空白标签，同时重置光标闪烁。
func (app *App) newFile(*mygo.Window) error {
	doc := app.session.New()
	resetCaretBlink(doc)
	return nil
}

// closeActiveTab 关闭当前活动标签。
func (app *App) closeActiveTab(win *mygo.Window) error {
	return app.closeTab(win, app.session.Active())
}

// closeTab 关闭指定标签。无法关闭最后一个空白 Untitled 时重置光标闪烁。
func (app *App) closeTab(win *mygo.Window, doc *text.Document) error {
	if doc == nil {
		return nil
	}
	if !app.canCloseTab(doc) {
		resetCaretBlink(doc)
		return nil
	}
	return app.closeTabBatch(win, []*text.Document{doc})
}

// closeOtherTabs 关闭指定标签以外的所有标签，逐个确认未保存的修改。
func (app *App) closeOtherTabs(win *mygo.Window, target *text.Document) error {
	if target == nil {
		return nil
	}
	toClose := slices.DeleteFunc(app.session.Documents(), func(doc *text.Document) bool {
		return doc == target
	})
	return app.closeTabBatch(win, toClose)
}

// closeTabsBelow 关闭指定标签下方的所有标签，逐个确认未保存的修改。
func (app *App) closeTabsBelow(win *mygo.Window, target *text.Document) error {
	documents := app.session.Documents()
	index := slices.Index(documents, target)
	if index < 0 || index+1 >= len(documents) {
		return nil
	}
	return app.closeTabBatch(win, documents[index+1:])
}

// closeAllTabs 按顺序关闭所有标签，用户取消时立即停止。
func (app *App) closeAllTabs(win *mygo.Window) error {
	documents := app.session.Documents()
	if len(documents) == 1 && documents[0].IsBlankUntitled() {
		resetCaretBlink(documents[0])
		return nil
	}
	return app.closeTabBatch(win, documents)
}

// closeTabBatch 按顺序确认并关闭指定标签，用户取消时立即停止。
func (app *App) closeTabBatch(win *mygo.Window, targets []*text.Document) error {
	for _, doc := range targets {
		if doc == nil {
			continue
		}
		previousActive := app.session.Active()
		if !app.confirmSave(win, doc) {
			return nil
		}
		if err := app.session.Close(doc, previousActive); err != nil {
			return app.showError(win, "Could not Close", err)
		}
		app.unwatchDocument(doc)
	}
	if app.session.Count() == 0 {
		app.session.New()
	}
	return nil
}

// canCloseTab 仅阻止关闭最后一个空白的未命名标签。
func (app *App) canCloseTab(doc *text.Document) bool {
	return doc != nil && (app.session.Count() != 1 || !doc.IsBlankUntitled())
}
