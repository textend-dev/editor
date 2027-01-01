// Package hotexit 将标签元数据保存在 index.gob，草稿正文单独写入 drafts 目录。
package hotexit

import (
	"bytes"
	"crypto/rand"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/internal/text"
)

// State 是恢复一次启动所需的全部标签元数据（不含正文字符串）。
type State struct {
	// Active 是活动组在 Groups 中的下标。
	Active        int
	TabsCollapsed bool
	Groups        []Group
	Tabs          []Tab
}

// Group 记录一棵布局树。只有分屏组合需要单独保存组内焦点。
type Group struct {
	Root      Pane
	FocusedID string
}

// Pane 保存叶子的标签 ID 或一个分支，二者互斥。
type Pane struct {
	TabID string
	Split *Split
}

// Split 记录两个子区域的排列方式、顺序及上方或左侧所占的百分比。
type Split struct {
	First, Second Pane
	IsVertical    bool
	FirstPercent  float32
}

// Tab 用 TabID 关联布局。文本页保存 Text 和可选的 DraftID，界面页只保存 Page 标识。
type Tab struct {
	TabID   string
	Text    *Text
	Page    string
	DraftID string
	// WriteDraft 在 Save 时将缓冲区快照流式写入草稿文件，gob 会跳过函数字段。
	WriteDraft func(w io.Writer) error
}

// Text 保留文本页的文件信息、磁盘基线和编辑器视图。
type Text struct {
	Path       string
	Dirty      bool
	Encoding   string
	BOM        bool
	Stamp      text.Stamp
	Selections []Selection
	ScrollX    float32
	ScrollY    float64
}

// Selection 是一个光标/选区，使用 LF 文本的字节偏移。
type Selection struct {
	Anchor int
	Head   int
}

// Store 管理会话目录（含 index.gob 和 drafts/ 子目录）。
type Store struct {
	Dir string
}

// NewStore 返回指定目录的会话存储。
func NewStore(dir string) *Store {
	return &Store{Dir: dir}
}

func (store *Store) indexPath() string {
	return filepath.Join(store.Dir, "index.gob")
}

func (store *Store) draftsDir() string {
	return filepath.Join(store.Dir, "drafts")
}

func (store *Store) draftPath(id string) string {
	return filepath.Join(store.draftsDir(), filepath.Base(id))
}

// Load 读取会话索引。索引不存在时返回 nil, nil。
func (store *Store) Load() (*State, error) {
	data, _, err := fileio.ReadRegular(store.indexPath())

	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("session: read index: %w", err)
	}

	var state State

	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&state); err != nil {
		return nil, fmt.Errorf("session: decode index: %w", err)
	}
	return &state, nil
}

// ReadDraft 读取指定 DraftID 的原始草稿文本。
// 如果其他进程替换索引并清理旧草稿，读取会报错，调用方应中止此次恢复。
func (store *Store) ReadDraft(draftID string) (string, error) {
	if draftID == "" {
		return "", nil
	}
	data, _, err := fileio.ReadRegular(store.draftPath(draftID))

	if err != nil {
		return "", fmt.Errorf("session: read draft %q: %w", draftID, err)
	}
	return string(data), nil
}

// Save 流式写入草稿并原子更新 index.gob，再清理先前索引引用的草稿。
func (store *Store) Save(state State) error {
	state.Tabs = slices.Clone(state.Tabs)
	draftsDir := store.draftsDir()

	if err := os.MkdirAll(draftsDir, 0o700); err != nil {
		return fmt.Errorf("session: create %q: %w", draftsDir, err)
	}

	// 索引成功提交前，旧索引引用的草稿必须完整保留。
	writtenDrafts := make([]string, 0, len(state.Tabs))
	isCommitted := false

	defer func() {
		if !isCommitted {
			for _, id := range writtenDrafts {
				_ = os.Remove(store.draftPath(id))
			}
		}
	}()

	for i := range state.Tabs {
		tab := &state.Tabs[i]

		if tab.WriteDraft != nil {
			tab.DraftID = rand.Text()
			target := store.draftPath(tab.DraftID)

			if err := fileio.Write(target, 0o600, tab.WriteDraft); err != nil {
				return fmt.Errorf("session: write draft %q: %w", tab.DraftID, err)
			}
			writtenDrafts = append(writtenDrafts, tab.DraftID)
		} else {
			tab.DraftID = ""
		}
	}

	previous, err := store.Load()

	if err != nil {
		return err
	}
	if err := fileio.Write(store.indexPath(), 0o600, func(w io.Writer) error {
		return gob.NewEncoder(w).Encode(&state)
	}); err != nil {
		return fmt.Errorf("session: write index: %w", err)
	}
	isCommitted = true
	store.removeDrafts(previous)
	return nil
}

// Clear 删除会话索引，再清理其草稿和已空的目录。
func (store *Store) Clear() error {
	previous, err := store.Load()

	if err != nil {
		return err
	}
	// 删除索引失败时，原会话仍需使用这些草稿。
	if err := os.Remove(store.indexPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("session: clear %q: %w", store.Dir, err)
	}
	store.removeDrafts(previous)

	for _, directory := range []string{store.draftsDir(), store.Dir} {
		if info, err := os.Lstat(directory); err == nil && info.IsDir() {
			_ = os.Remove(directory)
		}
	}
	return nil
}

// removeDrafts 只清理已替换的索引所引用的草稿，保留其他写入者的文件。
func (store *Store) removeDrafts(previous *State) {
	if previous == nil {
		return
	}
	for _, tab := range previous.Tabs {
		id := tab.DraftID

		if id != "." && filepath.IsLocal(id) && filepath.Base(id) == id {
			_ = os.Remove(store.draftPath(id))
		}
	}
}
