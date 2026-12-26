package text

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/fileio"
)

// Content 保存新建、打开或恢复文档时载入的正文、格式与磁盘基线。
type Content struct {
	Path string
	// Text 是调用方已准备好的缓冲区文本，包含逐行行尾。
	Text              string
	Encoding          string
	BOM               bool
	Dirty             bool
	Missing           bool
	AccessLocked      bool
	Stamp             Stamp
	DiskChangePending bool
}

// Read 在后台读取已解析的路径。指定编码时按用户选择解码，否则检测编码。
func Read(path, encoding string) (Content, error) {
	data, info, err := fileio.ReadRegular(path)

	if err != nil {
		return Content{}, fmt.Errorf("document: open %q: %w", path, err)
	}
	content := Content{Path: path}
	var diskHasBOM bool

	if encoding == "" {
		content.Text, content.Encoding, content.BOM = decodeAuto(data)
		diskHasBOM = content.BOM
	} else {
		format, ok := FindEncoding(encoding)

		if !ok {
			return Content{}, fmt.Errorf("document: unsupported encoding %q", encoding)
		}
		content.Text, diskHasBOM, err = decodeWith(format, data)

		if err != nil {
			return Content{}, err
		}
		content.Encoding, content.BOM = format.preset()
		// UTF-8 有独立的 BOM 选项，重开 UTF-16 时保留原文件的 BOM。
		content.BOM = content.BOM || (diskHasBOM && format.ID != "UTF-8")
	}
	content.Stamp = NewStamp(info, content.Text, diskHasBOM)
	_, accessErr := fileio.CheckAccess(path)
	content.AccessLocked = errors.Is(accessErr, os.ErrPermission)
	return content, nil
}

// DisplayName 让标签和文件对话框始终使用当前路径的文件名。
func (doc *Document) DisplayName() string {
	if doc.Path == "" {
		return "Untitled"
	}
	return filepath.Base(doc.Path)
}

// Load 将已解码的文件或草稿交给当前编辑器，保留已挂载的 State。
func (doc *Document) Load(content Content, mode *editor.Language) {
	doc.ReloadVersion++
	doc.Path = content.Path
	doc.Editor.Buffer = editor.NewBuffer(content.Text)
	doc.setDiskBaseline(content.Stamp, content.Encoding, content.BOM)
	doc.IsMarkedDirty = content.Dirty
	doc.Missing = content.Missing
	doc.DiskChangePending = content.DiskChangePending
	doc.Editor.ReadOnly = content.AccessLocked
	doc.HasPendingAccessWarning = content.AccessLocked
	doc.SetLanguage(mode)
}

// ResetEncoding 按选定编码重开当前文件并清空撤销记录。
func (doc *Document) ResetEncoding(content Content) {
	doc.ReloadVersion++
	doc.Editor.Buffer.Reset(content.Text)
	doc.setDiskBaseline(content.Stamp, content.Encoding, content.BOM)
	doc.Editor.Refresh()
}

// Snapshot 保存用户发起写入时的正文和格式，后台编码无需访问编辑器。
type Snapshot struct {
	Text     editor.Snapshot
	Encoding string
	BOM      bool
}

// PrepareSave 为提交时的正文选择格式，普通保存沿用前一次成功保存的编码与 BOM。
func (doc *Document) PrepareSave(text editor.Snapshot, encoding string) (Snapshot, error) {
	snapshot := Snapshot{Text: text, Encoding: doc.Encoding, BOM: doc.BOM}

	if encoding != "" {
		format, ok := FindEncoding(encoding)

		if !ok {
			return Snapshot{}, fmt.Errorf("document: unsupported encoding %q", encoding)
		}
		snapshot.Encoding, snapshot.BOM = format.preset()
	}
	return snapshot, nil
}

// Write 按逐行行尾编码并使用同一份正文计算保存基线。
// Big5、CP932 有些字符对应多种字节写法，编辑后重新编码全文可能改变未改字符的写法。
// Buffer.OnEdit 能提供编辑和撤销范围，原始字节的保留仍需单独处理。
// https://github.com/egoist/mygo/blob/v1.0.0-beta.16/ui/editor/onedit.go#L11-L31
func (snapshot Snapshot) Write(path string, isSaveAs bool, expected os.FileInfo) (Stamp, error) {
	var text bytes.Buffer
	text.Grow(snapshot.Text.Len() + snapshot.Text.LineCount() - 1)

	if _, err := snapshot.Text.WriteTo(&text); err != nil {
		return Stamp{}, fmt.Errorf("document: encode: %w", err)
	}
	data, err := encodeText(text.Bytes(), snapshot.Encoding, snapshot.BOM)

	if err != nil {
		return Stamp{}, err
	}
	info, err := fileio.Save(path, data, isSaveAs, expected)

	if err != nil {
		return Stamp{}, fmt.Errorf("document: save %q: %w", path, err)
	}
	return newStamp(info, text.Bytes(), snapshot.BOM), nil
}

// Commit 更新已写版本的基线。后台写入期间的编辑和撤销仍属于当前草稿。
func (doc *Document) Commit(path string, snapshot Snapshot, stamp Stamp) {
	doc.Path = path
	doc.setDiskBaseline(stamp, snapshot.Encoding, snapshot.BOM)
	doc.SetAccessLocked(false)
	doc.Editor.Buffer.MarkSavedAt(snapshot.Text)
}
