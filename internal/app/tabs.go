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
func (a *App) closeActiveTab(win *mygo.Window) error {
	return a.closeTab(win, a.documents.Active())
}

// closeTab 关闭指定标签。无法关闭最后一个空白 Untitled 时重置光标闪烁。
func (a *App) closeTab(win *mygo.Window, doc *text.Document) error {
	if doc == nil {
		return nil
	}
	if !a.canCloseTab(doc) {
		resetCaretBlink(doc)
		return nil
	}
	return a.closeTabBatch(win, []*text.Document{doc})
}

// closeOtherTabs 关闭指定标签以外的所有标签，逐个确认未保存的修改。
func (a *App) closeOtherTabs(win *mygo.Window, target *text.Document) error {
	if target == nil {
		return nil
	}
	toClose := slices.DeleteFunc(a.documents.Documents(), func(doc *text.Document) bool {
		return doc == target
	})
	return a.closeTabBatch(win, toClose)
}

// closeTabsBelow 关闭指定标签下方的所有标签，逐个确认未保存的修改。
func (a *App) closeTabsBelow(win *mygo.Window, target *text.Document) error {
	documents := a.documents.Documents()
	index := slices.Index(documents, target)
	if index < 0 || index+1 >= len(documents) {
		return nil
	}
	return a.closeTabBatch(win, documents[index+1:])
}

// closeAllTabs 按顺序关闭所有标签，用户取消时立即停止。
func (a *App) closeAllTabs(win *mygo.Window) error {
	documents := a.documents.Documents()
	if len(documents) == 1 && documents[0].IsBlankUntitled() {
		resetCaretBlink(documents[0])
		return nil
	}
	return a.closeTabBatch(win, documents)
}

// closeTabBatch 按顺序确认并关闭指定标签，用户取消时立即停止。
func (a *App) closeTabBatch(win *mygo.Window, targets []*text.Document) error {
	for _, doc := range targets {
		if doc == nil {
			continue
		}
		previousActive := a.documents.Active()
		if !a.confirmDirtyTab(win, doc) {
			return nil
		}
		if err := a.documents.Close(doc, previousActive); err != nil {
			return a.showError(win, "Could not Close", err)
		}
		a.unwatchDocument(doc)
	}
	if a.documents.Count() == 0 {
		a.session.New()
	}
	return nil
}

// canCloseTab 仅阻止关闭最后一个空白的未命名标签。
func (a *App) canCloseTab(doc *text.Document) bool {
	return doc != nil && (a.documents.Count() != 1 || !doc.IsBlankUntitled())
}
