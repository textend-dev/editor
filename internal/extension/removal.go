package extension

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Unlink 解除开发目录关联，保留源码和配置。有正式版时沿用原启用选择。
func (loader *Loader) Unlink(ctx context.Context, id string) error {
	current, err := loader.find(id)

	if err != nil {
		return err
	}
	if current.Development.Directory == "" {
		return fmt.Errorf("extension %q has no development folder", id)
	}
	if current.Release.Directory == "" {
		return loader.remove(id, current)
	}
	next := current.Installation
	next.Development = Package{}
	next.Source = Release
	return loader.changeSource(ctx, id, current, next)
}

// Uninstall 移除整个扩展，只有加载器管理的正式版目录可以删除。
func (loader *Loader) Uninstall(id string) error {
	current, err := loader.find(id)

	if err != nil {
		return err
	}
	return loader.remove(id, current)
}

// remove 先保存索引，写入失败时保留原实例和文件。开发目录和用户配置不参与删除。
func (loader *Loader) remove(id string, current *entry) error {
	release := current.Release.Directory

	if release != "" {
		if err := loader.checkReleaseRemoval(id, release); err != nil {
			return err
		}
	}
	if err := loader.saveIndex(id, nil); err != nil {
		return err
	}
	if release != "" {
		if err := os.RemoveAll(release); err != nil {
			// 目录可能只删除了一部分，保留记录供用户重试，不执行残留脚本。
			restoreErr := loader.saveIndex(id, &current.Installation)
			return errors.Join(fmt.Errorf("remove extension %q: %w", id, err), restoreErr)
		}
	}
	current.stop()
	delete(loader.entries, id)
	return nil
}

// checkReleaseRemoval 检查正式版目录是否包含已关联的开发源码。
func (loader *Loader) checkReleaseRemoval(id, release string) error {
	info, err := os.Lstat(release)

	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("extension %q: expected a release directory at %q", id, release)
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
				return fmt.Errorf("extension %q: release contains development folder %q", id, linked.Development.Directory)
			}
		}
	}
	return nil
}
