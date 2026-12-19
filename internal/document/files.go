package document

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/egoist/mygo/ui/editor"
	"github.com/xueelf/textend/internal/fileio"
)

// ErrNoPath 表示文档还没有保存路径。
var ErrNoPath = errors.New("document: no save path")

// ErrFileAccessDenied 表示文件权限不足，未进入普通保存的写入阶段。
var ErrFileAccessDenied = fmt.Errorf("file access denied: %w", os.ErrPermission)

// RestoreState 是从会话恢复文本页所需的内容与磁盘基线。
type RestoreState struct {
	TabID string
	Path  string
	// Text 是调用方已准备好的缓冲区文本，包含逐行行尾。
	Text              string
	Encoding          string
	BOM               bool
	Dirty             bool
	Missing           bool
	AccessLocked      bool
	Stamp             FileStamp
	DiskChangePending bool
}

// Read 读取已解析的路径。指定编码时按用户选择解码，否则检测编码。
func Read(path, encoding string) (RestoreState, error) {
	data, info, err := fileio.ReadRegular(path)

	if err != nil {
		return RestoreState{}, fmt.Errorf("document: open %q: %w", path, err)
	}
	state := RestoreState{Path: path}
	var diskBOM bool

	if encoding == "" {
		state.Text, state.Encoding, state.BOM = decodeDocument(data)
		diskBOM = state.BOM
	} else {
		format, ok := FindEncoding(encoding)

		if !ok {
			return RestoreState{}, fmt.Errorf("document: unsupported encoding %q", encoding)
		}
		state.Text, diskBOM, err = decodeWith(format, data)

		if err != nil {
			return RestoreState{}, err
		}
		state.Encoding, state.BOM = format.preset()
		// UTF-8 有独立的 BOM 选项，重开 UTF-16 时保留原文件的 BOM。
		state.BOM = state.BOM || (diskBOM && format.ID != "UTF-8")
	}
	state.Stamp = NewFileStamp(info, state.Text, diskBOM)
	_, accessErr := fileio.CheckAccess(path)
	state.AccessLocked = errors.Is(accessErr, os.ErrPermission)
	return state, nil
}

// Load 将已解码的文件或草稿交给当前编辑器，保留已挂载的 State。
func (doc *Document) Load(state RestoreState) {
	doc.Path = state.Path
	doc.DisplayName = "Untitled"

	if state.Path != "" {
		doc.DisplayName = filepath.Base(state.Path)
	}
	doc.Editor.Buffer = editor.NewBuffer(state.Text)
	doc.setDiskBaseline(state.Stamp, state.Encoding, state.BOM)
	doc.IsMarkedDirty = state.Dirty
	doc.Missing = state.Missing
	doc.DiskChangePending = state.DiskChangePending
	doc.Editor.ReadOnly = state.AccessLocked
	doc.HasPendingFileReadWarning = state.AccessLocked
	doc.Editor.Refresh()
}

// ReopenWithEncoding 重读原文件并清空编辑历史。编码为空时重新检测。
func (doc *Document) ReopenWithEncoding(encodingID string) error {
	if doc.Path == "" {
		return ErrNoPath
	}
	if doc.Editor.ReadOnly {
		return fmt.Errorf("document: reopen %q: %w", doc.Path, os.ErrPermission)
	}
	state, err := Read(doc.Path, encodingID)

	if err != nil {
		return err
	}
	doc.Editor.Buffer.Reset(state.Text)
	doc.setDiskBaseline(state.Stamp, state.Encoding, state.BOM)
	doc.Editor.Refresh()
	return nil
}

// saveEncoding 未指定转换编码时沿用当前文档的编码和 BOM。
func (doc *Document) saveEncoding(encodingID string) (string, bool, error) {
	if encodingID == "" {
		return doc.Encoding, doc.BOM, nil
	}
	info, ok := FindEncoding(encodingID)

	if !ok {
		return "", false, fmt.Errorf("document: unsupported encoding %q", encodingID)
	}
	encodingID, hasBOM := info.preset()
	return encodingID, hasBOM, nil
}

// Save 按指定编码写回原路径，保留未修改文件的原始字节。
func (doc *Document) Save(encodingID string) error {
	if doc.Path == "" {
		return ErrNoPath
	}
	isExplicitConversion := encodingID != ""
	encodingID, hasBOM, err := doc.saveEncoding(encodingID)

	if err != nil {
		return err
	}
	if doc.Editor.ReadOnly {
		return fmt.Errorf("cannot save over %q: %w", doc.Path, ErrFileAccessDenied)
	}
	_, accessErr := fileio.CheckAccess(doc.Path)

	if errors.Is(accessErr, os.ErrPermission) {
		return fmt.Errorf("%w: %w", ErrFileAccessDenied, accessErr)
	}
	target, err := fileio.ResolveTarget(doc.Path)

	if err != nil {
		return fmt.Errorf("document: save %q: %w", doc.Path, err)
	}
	// 无正文或 BOM 变更时保留磁盘字节，避免把合法的重复编码转成另一组字节。
	if !isExplicitConversion && accessErr == nil && hasBOM == doc.Stamp.HasBOM && !doc.IsDirty() {
		return nil
	}
	stamp, err := writeDocument(doc.Editor.Buffer, target, encodingID, hasBOM, fileio.WriteBytes)

	if err != nil {
		return err
	}
	doc.markSaved(stamp, encodingID, hasBOM)
	return nil
}

// SaveAs 在另存成功后更新文件身份和保存基线。
func (doc *Document) SaveAs(path, encodingID string) error {
	encodingID, hasBOM, err := doc.saveEncoding(encodingID)

	if err != nil {
		return err
	}
	if !doc.CanSaveAs() {
		return fmt.Errorf("cannot save %q because its contents are unavailable: %w", doc.Path, os.ErrPermission)
	}
	writeFile := fileio.WriteBytes
	// 只对权限仍受限的原路径采用新文件权限。保存窗口打开期间权限可能已经恢复。
	if path == doc.Path {
		if _, err := fileio.CheckAccess(path); errors.Is(err, os.ErrPermission) {
			writeFile = fileio.WriteNewFileBytes
		}
	}
	stamp, err := writeDocument(doc.Editor.Buffer, path, encodingID, hasBOM, writeFile)

	if err != nil {
		return err
	}

	doc.Path = path
	doc.DisplayName = filepath.Base(path)
	doc.markSaved(stamp, encodingID, hasBOM)
	doc.SetAccessLocked(false)
	return nil
}

// writeDocument 使用同一份包含逐行行尾的正文写盘并计算基线。
// Big5、CP932 有些字符对应多种字节写法。编辑后保存会重新编码全文，未改字符的字节写法也可能改变。
// 等 MyGo 公开实际编辑和撤销范围后，才能识别未改部分并保留其原始字节。
// https://github.com/egoist/mygo/blob/beea32641a893b65b0b4091575ce8a3039fbfae2/ui/editor/buffer.go#L856-L881
func writeDocument(buffer *editor.Buffer, path, encodingID string, hasBOM bool, writeFile func(string, []byte) error) (FileStamp, error) {
	snapshot := buffer.Snapshot()
	var text bytes.Buffer
	text.Grow(snapshot.Len() + snapshot.LineCount() - 1)

	if _, err := snapshot.WriteTo(&text); err != nil {
		return FileStamp{}, fmt.Errorf("document: encode: %w", err)
	}
	data, err := encodeText(text.Bytes(), encodingID, hasBOM)

	if err != nil {
		return FileStamp{}, err
	}
	if err := writeFile(path, data); err != nil {
		return FileStamp{}, fmt.Errorf("document: save %q: %w", path, err)
	}
	info, _ := os.Stat(path)
	return newFileStamp(info, text.Bytes(), hasBOM), nil
}
