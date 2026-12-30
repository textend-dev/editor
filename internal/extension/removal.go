package extension

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Unlink 解除开发目录关联，保留源码和配置。有正式版时沿用原启用选择。
func (loader *Loader) Unlink(ctx context.Context, packageName string) error {
	current, err := loader.find(packageName)

	if err != nil {
		return err
	}
	if current.Development.Directory == "" {
		return fmt.Errorf("extension %q has no development folder", packageName)
	}
	if current.Release.Directory == "" {
		return loader.remove(packageName, current)
	}
	next := current.Installation
	next.Development = Package{}
	next.Source = Release
	return loader.changeSource(ctx, packageName, current, next)
}

// Uninstall 移除整个扩展，只有加载器管理的正式版目录可以删除。
func (loader *Loader) Uninstall(packageName string) error {
	current, err := loader.find(packageName)

	if err != nil {
		return err
	}
	return loader.remove(packageName, current)
}

// remove 先保存索引，写入失败时保留原实例和文件。开发目录和用户配置不参与删除。
func (loader *Loader) remove(packageName string, current *entry) error {
	var directory *os.Root

	if current.Release.Directory != "" {
		var err error
		directory, err = os.OpenRoot(loader.directory)

		if err != nil {
			return err
		}
		defer directory.Close()

		if err := loader.checkReleaseRemoval(directory, packageName); err != nil {
			return err
		}
	}
	if err := loader.saveIndex(packageName, nil); err != nil {
		return err
	}
	if directory != nil {
		if err := directory.RemoveAll(packageName); err != nil {
			// 目录可能只删除了一部分，保留记录供用户重试，不执行残留脚本。
			restoreErr := loader.saveIndex(packageName, &current.Installation)
			return errors.Join(fmt.Errorf("remove extension %q: %w", packageName, err), restoreErr)
		}
	}
	current.stop()
	delete(loader.entries, packageName)
	loader.contexts.publish(packageName, nil)
	return nil
}

// checkReleaseRemoval 检查正式版目录是否包含已关联的开发源码。
func (loader *Loader) checkReleaseRemoval(directory *os.Root, packageName string) error {
	info, err := directory.Lstat(packageName)

	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("extension %q: expected a release directory at %q", packageName, filepath.Join(directory.Name(), packageName))
	}
	for _, linked := range loader.entries {
		if linked.Development.Directory == "" {
			continue
		}
		source, err := filepath.EvalSymlinks(linked.Development.Directory)

		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		for path := source; filepath.Dir(path) != path; path = filepath.Dir(path) {
			parent, err := os.Stat(path)

			if err != nil {
				return err
			}
			if os.SameFile(info, parent) {
				return fmt.Errorf("extension %q: release contains development folder %q", packageName, linked.Development.Directory)
			}
		}
	}
	return nil
}
