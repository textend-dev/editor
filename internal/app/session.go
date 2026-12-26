package app

import (
	"crypto/rand"
	"errors"
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/internal/text"
)

var errDocumentNotOpen = errors.New("document is not open")

// session 的布局是标签顺序、分屏关系和当前焦点的唯一来源。
type session struct {
	layout    tabLayout
	newEditor func() *editor.State
	changed   func()
}

// tabContent 的挂载仅在可见布局变化时执行，内容的生命周期跟随标签。
type tabContent interface {
	title() string
	mount() ui.Element
}

type textPage struct{ doc *text.Document }

// title 返回文件名或未命名文档的标题。
func (page *textPage) title() string { return page.doc.DisplayName }

// notify 在布局和焦点确定后通知窗口。
func (session *session) notify() {
	if session.changed != nil {
		session.changed()
	}
}

// activeDoc 仅返回当前焦点标签的文本内容。
func (session *session) activeDoc() *text.Document { return session.layout.current().document() }

// tabCount 统计全部标签，包括没有文档的页面。
func (session *session) tabCount() int {
	count := 0

	for range session.layout.all {
		count++
	}
	return count
}

// documents 取得操作开始时的文档顺序，忽略界面页。
func (session *session) documents() []*text.Document {
	var docs []*text.Document

	for item := range session.layout.all {
		if doc := item.document(); doc != nil {
			docs = append(docs, doc)
		}
	}
	return docs
}

// tabFor 查找文档所属的标签。
func (session *session) tabFor(doc *text.Document) *tab {
	if doc != nil {
		for item := range session.layout.all {
			if item.document() == doc {
				return item
			}
		}
	}
	return nil
}

// contains 判断文档是否仍在会话中。
func (session *session) contains(doc *text.Document) bool { return session.tabFor(doc) != nil }

// byPath 按路径查找，解析后的路径直接交给 byTarget。
func (session *session) byPath(path string) *text.Document {
	target, _ := fileio.ResolveTarget(path)
	return session.byTarget(target)
}

// byTarget 在布局中比较已解析的目标，不另存路径索引。
func (session *session) byTarget(path string) *text.Document {
	if path != "" {
		for item := range session.layout.all {
			if doc := item.document(); doc != nil && doc.Path != "" && fileio.SameTarget(doc.Path, path) {
				return doc
			}
		}
	}
	return nil
}

// focus 聚焦标签，同时恢复所在组合。
func (session *session) focus(item *tab) {
	if session.layout.activate(item) {
		session.notify()
	}
}

// activate 聚焦仍打开的文档。
func (session *session) activate(doc *text.Document) { session.focus(session.tabFor(doc)) }

// reorder 调整侧栏顺序，不切换焦点。
func (session *session) reorder(item *tab, before int) {
	if session.layout.reorder(item, before) {
		session.notify()
	}
}

// reset 放弃当前布局。
func (session *session) reset() {
	session.layout = tabLayout{}
	session.notify()
}

// openUntitled 优先聚焦已经打开的空白标签。
func (session *session) openUntitled() *text.Document {
	for item := range session.layout.all {
		if doc := item.document(); doc.IsBlankUntitled() {
			session.focus(item)
			return doc
		}
	}
	return session.attach(text.Content{Encoding: "UTF-8"}, nil)
}

// attach 为新文件复用当前空白页，其他情况创建一个稳定的标签。
func (session *session) attach(content text.Content, blank *text.Document) *text.Document {
	doc := session.activeDoc()

	if doc != blank || !doc.IsBlankUntitled() {
		doc = &text.Document{Editor: session.newEditor()}
		session.layout.add(&tab{id: rand.Text(), content: &textPage{doc}})
	}
	doc.Load(content)
	session.notify()
	return doc
}

// restoreDocument 填入布局已分配的标签，重复路径保留两份原始草稿并中止恢复。
func (session *session) restoreDocument(content text.Content, target *tab) (*text.Document, error) {
	if content.Path != "" {
		path, err := canonicalPath(content.Path)

		if err != nil {
			return nil, err
		}
		if session.byTarget(path) != nil {
			return nil, fmt.Errorf("document: cannot restore %q: multiple tabs refer to %q", content.Path, path)
		}
		content.Path = path
	}
	doc := &text.Document{Editor: session.newEditor()}
	doc.Load(content)
	target.content = &textPage{doc}
	return doc, nil
}

// canonicalPath 解析文档路径。无法读取的文件仍可按原绝对路径恢复。
func canonicalPath(path string) (string, error) {
	resolved, err := fileio.ResolveTarget(path)

	if resolved != "" {
		return resolved, nil
	}
	return "", fmt.Errorf("document: path %q: %w", path, err)
}

// open 激活已有的文档，或将读取的文件装入当前空白页或新标签。
func (session *session) open(path string) (*text.Document, error) {
	canonical, err := canonicalPath(path)

	if err != nil {
		return nil, err
	}
	if doc := session.byTarget(canonical); doc != nil {
		session.activate(doc)
		return doc, nil
	}
	content, err := text.Read(canonical, "")

	if err != nil {
		return nil, err
	}
	return session.attach(content, session.activeDoc()), nil
}

// save 只写回会话中仍打开的文档。
func (session *session) save(doc *text.Document, encodingID string) error {
	if !session.contains(doc) {
		return errDocumentNotOpen
	}
	if err := doc.Save(encodingID); err != nil {
		return err
	}
	session.notify()
	return nil
}

// saveAs 遇到另一个已打开的目标时只聚焦该标签，保留原草稿。
func (session *session) saveAs(doc *text.Document, path, encodingID string) (*text.Document, bool, error) {
	if !session.contains(doc) {
		return nil, false, errDocumentNotOpen
	}
	canonical, err := fileio.ResolveTarget(path)

	if err != nil {
		return nil, false, fmt.Errorf("document: save %q: %w", path, err)
	}
	existing := session.byTarget(canonical)

	if existing != nil && existing != doc {
		session.activate(existing)
		return existing, true, nil
	}
	if existing == doc {
		canonical = doc.Path
	}
	if err := doc.SaveAs(canonical, encodingID); err != nil {
		return nil, false, err
	}
	session.notify()
	return doc, false, nil
}
