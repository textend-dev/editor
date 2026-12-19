package app

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/xueelf/textend/internal/fileio"
	"github.com/xueelf/textend/internal/text"
)

var errDocumentNotOpen = errors.New("document is not open")

// session 管理窗口内已打开的文档和活动项。
type session struct{ *documents }

// documents 在主线程上管理已打开的文档、标签顺序和活动文档。
type documents struct {
	documents []*text.Document
	active    *text.Document
	changed   func()
	newEditor func() *editor.State
}

// newDocuments 创建文档服务，由 newEditor 为每个标签提供独立的编辑器状态。
func newDocuments(newEditor func() *editor.State) *documents {
	return &documents{newEditor: newEditor}
}

// New 优先激活已有的空白未命名标签，找不到时再新建。
func (s *documents) New() *text.Document {

	if doc := s.blankDocument(); doc != nil {
		wasActive := s.active == doc
		s.active = doc
		if !wasActive {
			s.notify()
		}
		return doc
	}

	doc := s.newDocument(text.Content{TabID: rand.Text(), Encoding: "UTF-8"})
	s.documents = append(s.documents, doc)
	s.active = doc

	s.notify()
	return doc
}

// newDocument 为指定标签创建独立的编辑器状态。
func (s *documents) newDocument(content text.Content) *text.Document {
	doc := &text.Document{TabID: content.TabID, Editor: s.newEditor()}
	doc.Load(content)
	return doc
}

// Open 打开并激活文档。优先聚焦已有标签，否则复用当前的空白未命名标签。
func (s *documents) Open(path string) (*text.Document, error) {
	canonical, err := canonicalPath(path)
	if err != nil {
		return nil, err
	}

	if doc := s.documentAtPath(canonical); doc != nil {
		s.Activate(doc)
		return doc, nil
	}

	content, err := text.Read(canonical, "")

	if err != nil {
		return nil, err
	}
	doc := s.active

	if doc.IsBlankUntitled() {
		doc.Load(content)
	} else {
		content.TabID = rand.Text()
		doc = s.newDocument(content)
		s.documents = append(s.documents, doc)
		s.active = doc
	}

	s.notify()
	return doc, nil
}

// Reset 清空所有标签，不创建新的空白标签。
func (s *documents) Reset() {
	s.documents = nil
	s.active = nil
	s.notify()
}

// Restore 恢复一个标签。路径冲突时中止恢复，避免合并标签后丢失其中一份草稿。
func (s *documents) Restore(content text.Content) (*text.Document, error) {
	if content.Path != "" {
		path, err := canonicalPath(content.Path)

		if err != nil {
			return nil, err
		}
		if s.documentAtPath(path) != nil {
			return nil, fmt.Errorf("document: cannot restore %q: multiple tabs refer to %q", content.Path, path)
		}
		content.Path = path
	}

	doc := s.newDocument(content)
	s.documents = append(s.documents, doc)
	s.active = doc

	s.notify()
	return doc, nil
}

// Reorder 把选中的标签移动到原列表中下标 to 的位置之前。
func (s *documents) Reorder(rows []int, to int) {
	if len(rows) == 0 || to < 0 || to > len(s.documents) {
		return
	}
	for _, row := range rows {
		if row < 0 || row >= len(s.documents) {
			return
		}
	}
	s.documents = ui.MoveItems(s.documents, rows, to)
	s.notify()
}

// Active 返回当前文档，没有活动标签时返回 nil。
func (s *documents) Active() *text.Document {
	return s.active
}

// Count 返回打开的标签数，无需复制整个文档列表。
func (s *documents) Count() int {
	return len(s.documents)
}

// Documents 返回按当前标签顺序排列的文档快照。
func (s *documents) Documents() []*text.Document {
	return slices.Clone(s.documents)
}

// Contains 报告 doc 是否仍属于打开的文档列表。
func (s *documents) Contains(doc *text.Document) bool {
	return slices.Contains(s.documents, doc)
}

// ByPath 查找指定路径已打开的文档；未打开时返回 nil。
func (s *documents) ByPath(path string) *text.Document {
	canonical, err := canonicalPath(path)
	if err != nil {
		return nil
	}
	return s.documentAtPath(canonical)
}

// documentAtPath 查找路径及其在文件系统中的别名。
func (s *documents) documentAtPath(path string) *text.Document {
	for _, doc := range s.documents {
		if doc.Path != "" && fileio.SameTarget(doc.Path, path) {
			return doc
		}
	}
	return nil
}

// canonicalPath 解析标签的文件路径。无法读取的文件仍可按原绝对路径恢复。
func canonicalPath(path string) (string, error) {
	resolved, err := fileio.ResolveTarget(path)
	if resolved != "" {
		return resolved, nil
	}
	return "", fmt.Errorf("document: path %q: %w", path, err)
}

// Activate 激活文档。忽略已关闭的文档。
func (s *documents) Activate(doc *text.Document) {
	if s.active == doc || !slices.Contains(s.documents, doc) {
		return
	}
	s.active = doc
	s.notify()
}

// Close 关闭标签后，恢复此前的活动标签。若该标签已关闭，优先选择原位置的下一个标签。
func (s *documents) Close(doc, previousActive *text.Document) error {
	index := slices.Index(s.documents, doc)
	if index < 0 {
		return errDocumentNotOpen
	}

	wasActive := s.active == doc
	s.documents = slices.Delete(s.documents, index, index+1)
	if wasActive {
		switch {
		case len(s.documents) == 0:
			s.active = nil
		case slices.Contains(s.documents, previousActive):
			s.active = previousActive
		default:
			s.active = s.documents[min(index, len(s.documents)-1)]
		}
	}

	s.notify()
	return nil
}

// blankDocument 返回第一个空白 Untitled。
func (s *documents) blankDocument() *text.Document {
	for _, doc := range s.documents {
		if doc.IsBlankUntitled() {
			return doc
		}
	}
	return nil
}

// notify 在布局和焦点确定后通知窗口。
func (s *documents) notify() {
	if s.changed != nil {
		s.changed()
	}
}

// Save 只写回会话中仍打开的文档。
func (s *documents) Save(doc *text.Document, encodingID string) error {
	if !s.Contains(doc) {
		return errDocumentNotOpen
	}
	if err := doc.Save(encodingID); err != nil {
		return err
	}
	s.notify()
	return nil
}

// SaveAs 遇到另一个已打开的目标时只聚焦该标签，保留原草稿。
func (s *documents) SaveAs(doc *text.Document, path, encodingID string) (*text.Document, bool, error) {
	if !s.Contains(doc) {
		return nil, false, errDocumentNotOpen
	}
	canonical, err := fileio.ResolveTarget(path)

	if err != nil {
		return nil, false, fmt.Errorf("document: save %q: %w", path, err)
	}
	existing := s.documentAtPath(canonical)

	if existing != nil && existing != doc {
		s.Activate(existing)
		return existing, true, nil
	}
	if existing == doc {
		canonical = doc.Path
	}
	if err := doc.SaveAs(canonical, encodingID); err != nil {
		return nil, false, err
	}
	s.notify()
	return doc, false, nil
}
