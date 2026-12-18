package extension

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/xueelf/textend/internal/atomicfile"
)

const indexFile = "index.gob"

// indexEntry 仅保存不能从正式版目录和清单还原的用户选择，扩展 ID 是索引的键。
type indexEntry struct {
	Source               Source
	IsEnabled            bool
	DevelopmentDirectory string
}

// Open 从本地索引和清单恢复安装记录，不执行 Lua。索引损坏时保留原文件并返回 nil。
func Open(directory string) (*Loader, error) {
	if directory == "" {
		return nil, errors.New("open extensions: missing directory")
	}
	directory, err := filepath.Abs(directory)

	if err != nil {
		return nil, fmt.Errorf("locate extensions: %w", err)
	}
	index, err := readIndex(filepath.Join(directory, indexFile))

	if err != nil {
		return nil, err
	}
	files, err := os.ReadDir(directory)

	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("scan extensions: %w", err)
	}

	loader := &Loader{directory: directory, entries: make(map[string]*entry, len(index))}

	for id, record := range index {
		loader.restore(id, record)
	}
	for _, file := range files {
		id := file.Name()

		if file.IsDir() && idPattern.MatchString(id) && index[id].Source != Release {
			loader.discoverRelease(id)
		}
	}
	return loader, nil
}

// restore 从已校验的索引恢复关联。目录暂时不可用时仍保留用户选择。
func (loader *Loader) restore(id string, record indexEntry) {
	current := loader.register(id, Installation{Source: record.Source, IsEnabled: record.IsEnabled})

	if record.Source == Release {
		current.Release = Package{Directory: filepath.Join(loader.directory, id), Manifest: Manifest{ID: id}}
	}
	if record.DevelopmentDirectory != "" {
		current.Development = Package{Directory: record.DevelopmentDirectory, Manifest: Manifest{ID: id}}
	}

	for _, source := range []Source{Release, Development} {
		target := current.origin(source)

		if target.Directory == "" {
			continue
		}
		root, manifest, err := openPackage(target.Directory, source, id)

		if err == nil {
			target.Manifest = manifest
			root.Close()
		}
	}
}

// LoadEnabled 在启动时串行执行已启用的入口。执行前重新打开所选目录并核对清单。
// 单个入口失败不阻止后续加载，退出时由调用方取消并在返回后关闭加载器。
func (loader *Loader) LoadEnabled(ctx context.Context) error {
	var failures []error

	for _, id := range loader.ids() {
		if ctx.Err() != nil {
			break
		}
		current := loader.entries[id]

		if !current.IsEnabled {
			continue
		}
		if err := current.load(ctx, id); err != nil {
			failures = append(failures, fmt.Errorf("restore extension %q: %w", id, err))
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.Join(failures...)
}

// discoverRelease 补全开发版对应的正式版。单独发现的有效扩展默认禁用。
func (loader *Loader) discoverRelease(id string) {
	directory := filepath.Join(loader.directory, id)
	root, manifest, err := openPackage(directory, Release, id)

	if err != nil {
		return
	}
	root.Close()
	current := loader.entries[id]

	if current == nil {
		current = loader.register(id, Installation{Source: Release})
	}
	current.Release = Package{Directory: directory, Manifest: manifest}
}

// readIndex 在执行任何入口前校验全部记录，避免用恢复了一部分的数据覆盖原索引。
func readIndex(path string) (map[string]indexEntry, error) {
	data, _, err := atomicfile.ReadRegular(path)

	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read extension index: %w", err)
	}
	var index map[string]indexEntry

	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&index); err != nil {
		return nil, fmt.Errorf("decode extension index: %w", err)
	}
	for id, record := range index {
		if !idPattern.MatchString(id) {
			return nil, fmt.Errorf("extension index: invalid id %q", id)
		}
		if record.DevelopmentDirectory != "" && !filepath.IsAbs(record.DevelopmentDirectory) {
			return nil, fmt.Errorf("extension index: %q requires an absolute development path", id)
		}
		if record.Source != Release && (record.Source != Development || record.DevelopmentDirectory == "") {
			return nil, fmt.Errorf("extension index: invalid source %q for %q", record.Source, id)
		}
	}
	return index, nil
}

// saveIndex 原子替换索引，next 为 nil 时移除该 ID。
func (loader *Loader) saveIndex(id string, next *Installation) error {
	index := make(map[string]indexEntry, len(loader.entries))

	for key, current := range loader.entries {
		if key != id {
			index[key] = current.indexEntry()
		}
	}
	if next != nil {
		index[id] = next.indexEntry()
	}

	if err := os.MkdirAll(loader.directory, 0700); err != nil {
		return fmt.Errorf("create extensions directory: %w", err)
	}
	path := filepath.Join(loader.directory, indexFile)

	if err := atomicfile.Write(path, 0600, func(writer io.Writer) error {
		return gob.NewEncoder(writer).Encode(index)
	}); err != nil {
		return fmt.Errorf("write extension index: %w", err)
	}
	return nil
}

// indexEntry 排除清单、图标和本次运行的加载结果。
func (installation *Installation) indexEntry() indexEntry {
	return indexEntry{
		Source:               installation.Source,
		IsEnabled:            installation.IsEnabled,
		DevelopmentDirectory: installation.Development.Directory,
	}
}
