package app

import (
	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/internal/text"
)

// open 在测试中载入文档，不注册窗口监听和最近文件记录。
func (session *session) open(path string) (*text.Document, error) {
	target, err := fileio.ResolveTarget(path)

	if err != nil {
		return nil, err
	}
	if doc := session.byTarget(target); doc != nil {
		session.activate(doc)
		return doc, nil
	}
	content, err := text.Read(target, "")

	if err != nil {
		return nil, err
	}
	return session.attach(content, session.activeDoc()), nil
}

func restoreTestDocument(session *session, content text.Content, id string) (*text.Document, error) {
	item := &tab{id: id}
	session.layout.add(item)
	doc, err := session.restoreDocument(content, item)
	session.notify()
	return doc, err
}
