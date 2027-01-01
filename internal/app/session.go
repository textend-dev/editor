package app

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/internal/language"
	"github.com/textend-dev/editor/internal/text"
)

var errDocumentNotOpen = errors.New("document is not open")

// session 的布局是标签顺序、分屏关系和当前焦点的唯一来源。
type session struct {
	layout       tabLayout
	services     language.Services
	watcher      fileWatcher
	loadDocument func(*text.Document, text.Content)
	changed      func()
	files        fileQueue
}

// tabContent 的生命周期跟随标签。布局变化或页面自身依赖变化时可重新挂载。
type tabContent interface {
	title() string
	mount() ui.Element
}

type textPage struct {
	doc           *text.Document
	binding       *language.Binding
	modeID        string   // 当前生效的语言模式，未绑定模式时为空。
	manualMode    *modeKey // nil 表示按文件名自动匹配。
	pendingSaveAs int      // 未命名文档从开始选址到保存结束的另存请求数。
}

func (page *textPage) title() string { return documentTitle(page.doc) }

// notify 在布局和焦点确定后通知窗口。
func (session *session) notify() {
	if session.changed != nil {
		session.changed()
	}
}

// activeDoc 返回焦点文档，焦点在界面页时返回 nil。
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

func (session *session) contains(doc *text.Document) bool { return session.tabFor(doc) != nil }

func (session *session) byPath(path string) *text.Document {
	target, _ := fileio.ResolveTarget(path)
	return session.byTarget(target)
}

// byTarget 登记的路径未命中时，文件或父目录可能已被替换为软链接。
func (session *session) byTarget(path string) *text.Document {
	if doc := session.byStoredPath(path); doc != nil || path == "" {
		return doc
	}
	target, err := os.Stat(path)

	if err != nil {
		return nil
	}

	for item := range session.layout.all {
		doc := item.document()

		if doc == nil || doc.Path == "" {
			continue
		}
		info, err := os.Stat(doc.Path)

		// 硬链接也会命中 SameFile，只有解析到同一目录项才复用标签。
		if err == nil && os.SameFile(info, target) && fileio.ResolvesTo(doc.Path, path) {
			return doc
		}
	}
	return nil
}

// byStoredPath 设置页刷新和会话恢复只比较已解析的路径，避免逐个检查标签是否变成软链接。
func (session *session) byStoredPath(path string) *text.Document {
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

// releaseServers 释放所有标签的订阅，退出时再等待后台进程收尾。
func (session *session) releaseServers() {
	for item := range session.layout.all {
		if page, ok := item.content.(*textPage); ok {
			page.binding.Close()
			page.binding = nil
		}
	}
}

// reset 放弃当前布局，同时释放全部文件订阅。
func (session *session) reset() {
	session.releaseServers()
	session.watcher.close()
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
	item := session.layout.current()
	doc := item.document()

	if doc != blank || !doc.IsBlankUntitled() || item.content.(*textPage).pendingSaveAs != 0 {
		doc = &text.Document{}
		session.layout.add(&tab{id: rand.Text(), content: &textPage{doc: doc}})
	} else {
		item.content.(*textPage).manualMode = nil
	}
	session.loadDocument(doc, content)
	session.notify()
	return doc
}

// restoreDocument 填入布局已分配的标签，重复路径保留两份原始草稿并中止恢复。
func (session *session) restoreDocument(content text.Content, target *tab) (*text.Document, error) {
	if content.Path != "" {
		path, err := fileio.ResolveTarget(content.Path)

		if path == "" {
			return nil, err
		}
		if session.byStoredPath(path) != nil {
			return nil, fmt.Errorf("document: cannot restore %q: multiple tabs refer to %q", content.Path, path)
		}
		content.Path = path
	}
	doc := &text.Document{}
	session.loadDocument(doc, content)
	target.content = &textPage{doc: doc}
	return doc, nil
}
