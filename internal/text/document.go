// Package text 管理单份正文、编码和磁盘基线。
package text

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"os"

	"github.com/egoist/mygo/ui/editor"
)

// Stamp 记录磁盘文件最后同步时的修改时间、大小、正文摘要和 BOM。
type Stamp struct {
	ModTime int64
	Size    int64
	Hash    [32]byte
	HasBOM  bool
}

// NewStamp 由文件信息、解码后的文本和磁盘 BOM 构造 Stamp。
func NewStamp(info os.FileInfo, text string, hasBOM bool) Stamp {
	return newStamp(info, []byte(text), hasBOM)
}

// newStamp 同时支持从保存缓冲区和从磁盘解码得到的正文。
func newStamp(info os.FileInfo, text []byte, hasBOM bool) Stamp {
	var modTime, size int64

	if info != nil {
		modTime = info.ModTime().UnixNano()
		size = info.Size()
	}
	return Stamp{
		ModTime: modTime,
		Size:    size,
		Hash:    sha256.Sum256(text),
		HasBOM:  hasBOM,
	}
}

// SaveBOMAfter 同步磁盘 BOM，同时保留与原磁盘 BOM 不同的显式保存预设。
func (stamp Stamp) SaveBOMAfter(latest Stamp, saveWithBOM bool) bool {
	if saveWithBOM != stamp.HasBOM {
		return saveWithBOM
	}
	return latest.HasBOM
}

// SameTimeAndSize 比较文件的修改时间和大小，不读取正文。
func (stamp Stamp) SameTimeAndSize(info os.FileInfo) bool {
	if info == nil {
		return false
	}
	return stamp.ModTime == info.ModTime().UnixNano() && stamp.Size == info.Size()
}

// MatchesText 流式比较快照与磁盘正文，包含逐行行尾。BOM 单独核对。
func (stamp Stamp) MatchesText(snapshot editor.Snapshot) bool {
	hash := sha256.New()
	// 复用 WriteTo 写出 LF 文本块时所需的字节缓存。
	writer := bufio.NewWriter(hash)
	_, _ = snapshot.WriteTo(writer)
	_ = writer.Flush()
	var digest [sha256.Size]byte
	return bytes.Equal(stamp.Hash[:], hash.Sum(digest[:0]))
}

// Document 持有一个已打开标签的文件身份与编辑器状态。
// Editor.Buffer 是正文，切换标签时沿用同一份状态。Untitled 的 Path 为空。
type Document struct {
	Path   string
	Editor *editor.State
	// Encoding 和 BOM 是保存预设。磁盘文件是否含 BOM 由 Stamp.HasBOM 记录。
	Encoding string
	BOM      bool
	// Stamp 是上次从磁盘读取、保存或接受外部更改时的文件指纹。
	Stamp Stamp
	// ReloadVersion 仅在载入正文或接受外部修改时变化。普通编辑和保存不使排队中的快照失效。
	ReloadVersion uint64
	// IsMarkedDirty 记录会话草稿或外部冲突留下的未保存状态。常规编辑由 Buffer.Modified 判断。
	IsMarkedDirty bool
	Missing       bool
	// DiskChangePending 表示磁盘版本与未保存正文冲突，等待用户处理。
	DiskChangePending bool
	// HasPendingAccessWarning 表示尚未告知用户文件缺失或权限不足。
	HasPendingAccessWarning bool

	// 只记录上次与磁盘不符的正文和基线版本。新缓冲区的版本可以为零，首次 Load 后 ReloadVersion 从 1 开始。
	checkedVersion  uint64
	checkedBaseline uint64
}

// SetLanguage 只更新当前缓冲区的语言和编辑选项。关闭折叠标记之前先展开正文。
func (doc *Document) SetLanguage(mode *editor.Language) {
	state := doc.Editor

	if mode == nil && state.Buffer.Language() != nil {
		state.Run(editor.UnfoldAll)
	}
	state.Buffer.SetLanguage(mode)
	state.NoFolding = mode == nil
	state.NoIndentGuides = mode == nil
	state.KeepFoldMarkers = mode != nil
	state.Refresh()
}

// SetEncodingPreset 设置选择器选中的编码及其 BOM 预设，不读取或写入文件。
func (doc *Document) SetEncodingPreset(info EncodingInfo) {
	doc.Encoding, doc.BOM = info.preset()
}

// SyncDiskStamp 接受最新的磁盘指纹并同步保存用的 BOM。
func (doc *Document) SyncDiskStamp(stamp Stamp) {
	if doc.Stamp.Hash != stamp.Hash {
		doc.ReloadVersion++
	}
	doc.BOM = doc.Stamp.SaveBOMAfter(stamp, doc.BOM)
	doc.Stamp = stamp
}

// setDiskBaseline 更新已同步的磁盘基线和编码。
func (doc *Document) setDiskBaseline(stamp Stamp, encodingID string, hasBOM bool) {
	doc.Stamp = stamp
	doc.Encoding = encodingID
	doc.BOM = hasBOM
	doc.IsMarkedDirty = false
	doc.Missing = false
	doc.DiskChangePending = false
	doc.HasPendingAccessWarning = false
}

// SetAccessLocked 切换文件的权限锁定状态，保留原有缓冲区、选区和视图。
func (doc *Document) SetAccessLocked(isAccessLocked bool) {
	if doc.Editor.ReadOnly == isAccessLocked {
		return
	}
	// MyGo ReadOnly 只禁止修改正文，聚焦时光标仍可移动并闪烁。
	// 等上游支持后，保留锁定前的选区，并在原位置显示常亮光标。键盘和鼠标都不能移动它。
	// https://github.com/egoist/mygo/blob/beea32641a893b65b0b4091575ce8a3039fbfae2/ui/editor/state.go#L54-L55
	// https://github.com/egoist/mygo/blob/beea32641a893b65b0b4091575ce8a3039fbfae2/ui/editor/mount.go#L1003-L1029
	doc.Editor.ReadOnly = isAccessLocked
	doc.HasPendingAccessWarning = isAccessLocked
	doc.Editor.Refresh()
}

// CanSaveAs 判断文档能否另存。只读标签必须有可用正文，避免把读取失败当作空文件。
func (doc *Document) CanSaveAs() bool {
	return !doc.Editor.ReadOnly || doc.HasFileContents()
}

// HasFileContents 报告标签是否有读取过的正文或未保存的编辑，包含确实为空的正文。
func (doc *Document) HasFileContents() bool {
	return doc.Stamp.Hash != ([32]byte{}) || doc.IsDirty()
}

// IsDirty 检查未保存的修改。正文和逐行行尾与磁盘一致时，清除草稿或冲突留下的修改标记。
func (doc *Document) IsDirty() bool {
	if doc == nil || doc.Editor == nil || doc.Editor.Buffer == nil {
		return false
	}
	buffer := doc.Editor.Buffer

	if !doc.IsMarkedDirty {
		return buffer.Modified()
	}
	if doc.Path == "" {
		return !doc.IsBlankUntitled()
	}
	snapshot := buffer.Snapshot()

	if doc.checkedBaseline != 0 && doc.checkedBaseline == doc.ReloadVersion && doc.checkedVersion == snapshot.Version() {
		return true
	}
	if !doc.Stamp.MatchesText(snapshot) {
		doc.checkedVersion = snapshot.Version()
		doc.checkedBaseline = doc.ReloadVersion
		return true
	}
	buffer.MarkSaved()
	doc.IsMarkedDirty = false
	return false
}

// IsBlankUntitled 判断文档是否无路径且正文为空。输入后删空仍可复用，保留撤销历史。
func (doc *Document) IsBlankUntitled() bool {
	return doc != nil && doc.Path == "" && doc.Editor != nil && doc.Editor.Buffer != nil && doc.Editor.Buffer.Len() == 0
}
