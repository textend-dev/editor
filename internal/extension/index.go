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

	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/internal/theme"
)

const indexFile = "index.gob"

// indexEntry 保存用户选择和首屏需要的注册信息，译文与配色始终从所选来源读取。
type indexEntry struct {
	Source               Source
	IsEnabled            bool
	DevelopmentDirectory string
	LocalePaths          map[string]string
	Themes               []theme.Definition
}

// Open 按完整 npm 包名恢复安装记录，读取本地清单，不执行入口。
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
	loader := &Loader{
		directory: directory,
		contexts:  contexts{sources: make(map[string]contextSource), views: make(map[*background]map[string]*contextView)},
		run:       runBackground,
		entries:   make(map[string]*entry, len(index)),
		loading:   make(map[string]context.CancelFunc),
	}

	for packageName, record := range index {
		loader.restore(packageName, record)

		if record.IsEnabled {
			loader.loading[packageName] = nil
			loader.contexts.sources[packageName] = contextSource{enabled: true}
		}
	}
	if err := loader.scanReleases(""); err != nil {
		return nil, err
	}
	return loader, nil
}

// scanReleases 只检查安装根目录与官方作用域，不进入扩展源码或依赖目录。
func (loader *Loader) scanReleases(prefix string) error {
	files, err := os.ReadDir(filepath.Join(loader.directory, prefix))

	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("scan extensions: %w", err)
	}
	for _, file := range files {
		if !file.IsDir() {
			continue
		}
		packageName := prefix + file.Name()

		if packageName == "@textend" {
			if err := loader.scanReleases(packageName + "/"); err != nil {
				return err
			}
			continue
		}
		if !validPackageName(packageName) {
			continue
		}
		if current := loader.entries[packageName]; current == nil || current.Source != Release {
			loader.discoverRelease(packageName)
		}
	}
	return nil
}

// restore 从已校验的索引恢复关联。目录暂时不可用时仍保留用户选择。
func (loader *Loader) restore(packageName string, record indexEntry) {
	current := loader.register(packageName, Installation{Source: record.Source, IsEnabled: record.IsEnabled})

	if record.IsEnabled && (len(record.LocalePaths) != 0 || len(record.Themes) != 0) {
		current.resources = &resources{localePaths: record.LocalePaths, definitions: record.Themes}
	}
	identity := Manifest{PackageName: packageName}

	if record.Source == Release {
		current.Release = Package{Directory: filepath.Join(loader.directory, packageName), Manifest: identity}
	}
	if record.DevelopmentDirectory != "" {
		current.Development = Package{Directory: record.DevelopmentDirectory, Manifest: identity}
	}

	for _, source := range []Source{Release, Development} {
		target := current.origin(source)

		if target.Directory == "" {
			continue
		}
		root, manifest, err := loader.openManifest(target.Directory, source, packageName)

		if err == nil {
			target.Manifest = manifest
			root.Close()
		}
	}
}

// StartEnabled 并发执行已启用的入口。submit 只负责投递，宿主在管理队列中调用 Commit。
// 返回实际启动的入口数，每个入口完成后调用一次 submit。
func (loader *Loader) StartEnabled(ctx context.Context, submit func(*Activation)) int {
	count := 0
	for _, name := range loader.packageNames() {
		if ctx.Err() != nil {
			break
		}
		current := loader.entries[name]
		if !current.IsEnabled {
			continue
		}
		task, run := loader.prepare(ctx, current, true)
		if task == nil {
			continue
		}
		count++
		current.startup = task
		task.done = make(chan struct{})
		go func() {
			run()
			close(task.done)
			submit(task)
		}()
	}
	return count
}

// discoverRelease 补全开发版对应的正式版。单独发现的有效扩展默认禁用。
func (loader *Loader) discoverRelease(packageName string) {
	directory := filepath.Join(loader.directory, packageName)
	root, manifest, err := loader.openPackage(directory, Release, packageName)

	if err != nil {
		return
	}
	root.Close()
	current := loader.entries[packageName]

	if current == nil {
		current = loader.register(packageName, Installation{Source: Release})
	}
	current.Release = Package{Directory: directory, Manifest: manifest}
}

// readIndex 校验全部记录，避免部分恢复后覆盖原索引。
func readIndex(path string) (map[string]indexEntry, error) {
	data, _, err := fileio.ReadRegular(path)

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
	for packageName, record := range index {
		if !validPackageName(packageName) {
			return nil, fmt.Errorf("extension index: invalid package name %q", packageName)
		}
		if record.DevelopmentDirectory != "" && !filepath.IsAbs(record.DevelopmentDirectory) {
			return nil, fmt.Errorf("extension index: %q requires an absolute development path", packageName)
		}
		if record.Source != Release && (record.Source != Development || record.DevelopmentDirectory == "") {
			return nil, fmt.Errorf("extension index: invalid source %q for %q", record.Source, packageName)
		}
	}
	return index, nil
}

// saveIndex 原子替换索引，next 为 nil 时移除该记录。
func (loader *Loader) saveIndex(packageName string, next *Installation) error {
	index := make(map[string]indexEntry, len(loader.entries))

	for name, current := range loader.entries {
		if name != packageName {
			index[name] = current.indexEntry(current.Installation)
		}
	}
	if next != nil {
		index[packageName] = loader.entries[packageName].indexEntry(*next)
	}

	if err := os.MkdirAll(loader.directory, 0700); err != nil {
		return fmt.Errorf("create extensions directory: %w", err)
	}
	path := filepath.Join(loader.directory, indexFile)

	if err := fileio.Write(path, 0600, func(writer io.Writer) error {
		return gob.NewEncoder(writer).Encode(index)
	}); err != nil {
		return fmt.Errorf("write extension index: %w", err)
	}
	return nil
}

// indexEntry 禁用或切换来源后不沿用旧实例的注册记录。
func (current *entry) indexEntry(installation Installation) indexEntry {
	record := indexEntry{
		Source:               installation.Source,
		IsEnabled:            installation.IsEnabled,
		DevelopmentDirectory: installation.Development.Directory,
	}

	if installation.IsEnabled && current.Source == installation.Source && current.resources != nil {
		record.LocalePaths = current.resources.localePaths
		record.Themes = current.resources.definitions
	}
	return record
}
