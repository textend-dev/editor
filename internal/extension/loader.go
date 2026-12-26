package extension

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// Package 保存一个来源的目录和最近一次通过校验的清单。
type Package struct {
	Directory string
	Manifest
}

// Installation 记录同一扩展的两个来源和用户选择，不包含运行结果。
type Installation struct {
	Release     Package
	Development Package
	Source      Source
	IsEnabled   bool
}

// Status 是扩展当前的快照。加载失败时是否允许重载仍由 IsEnabled 决定。
type Status struct {
	Installation
	IsActive     bool
	HasLoadError bool
}

// Loader 由 Open 创建，按扩展 ID 管理实例。宿主串行调用，耗时的入口可通过 context 取消。
type Loader struct {
	directory string
	entries   map[string]*entry
}

// instance 由加载器在停用、重载或退出时释放。
type instance interface {
	Close()
}

// entry 将本次会话的运行结果与用户选择分开。
type entry struct {
	Installation
	state        instance
	hasLoadError bool
}

// Add 关联已解包的正式版或开发目录。首次添加时尝试启用，另一个来源沿用原启用状态。
// 如果入口执行失败，返回已关联的 ID 和错误，供用户修复后重试。
func (loader *Loader) Add(ctx context.Context, directory string, source Source) (string, error) {
	if loader.directory == "" || directory == "" {
		return "", errors.New("add extension: missing installation or source directory")
	}
	directory, err := filepath.Abs(directory)

	if err != nil {
		return "", fmt.Errorf("locate extension: %w", err)
	}
	root, manifest, err := openPackage(directory, source, "")

	if err != nil {
		return "", err
	}
	id := manifest.ID

	if source == Release && directory != filepath.Join(loader.directory, id) {
		root.Close()
		return "", fmt.Errorf("extension %q: expected release in %q", id, filepath.Join(loader.directory, id))
	}
	return loader.attach(ctx, Package{Directory: directory, Manifest: manifest}, source, root)
}

// attach 接管已校验的目录句柄，归档安装和直接关联目录共用启用、共存及索引写入逻辑。
func (loader *Loader) attach(ctx context.Context, candidate Package, source Source, root *os.Root) (string, error) {
	id := candidate.ID
	current := loader.entries[id]

	if current == nil {
		current = loader.register(id, Installation{Source: source})
		*current.origin(source) = candidate
		loadErr := current.start(ctx, root)

		if err := loader.saveIndex(id, &current.Installation); err != nil {
			current.stop()
			delete(loader.entries, id)
			return "", errors.Join(loadErr, err)
		}
		return id, loadErr
	}
	if current.origin(source).Directory != "" {
		root.Close()
		return "", fmt.Errorf("extension %q already has a %s version", id, source)
	}
	// 补装正式版不改变选择，其目录可以在下次启动时直接发现。
	if source == Release {
		current.Release = candidate
		root.Close()
		return id, nil
	}
	next := current.Installation
	next.Development = candidate
	next.Source = Development

	if err := loader.saveIndex(id, &next); err != nil {
		root.Close()
		return "", err
	}
	current.Installation = next

	if !current.IsEnabled {
		root.Close()
		current.hasLoadError = false
		return id, nil
	}
	current.stop()
	return id, current.start(ctx, root)
}

// ids 让本地资源和入口按相同的扩展 ID 顺序加载。
func (loader *Loader) ids() []string {
	return slices.Sorted(maps.Keys(loader.entries))
}

// Statuses 按 ID 返回所有安装记录和加载结果的快照，无需启动扩展。
func (loader *Loader) Statuses() []Status {
	statuses := make([]Status, 0, len(loader.entries))

	for _, id := range loader.ids() {
		status, _ := loader.Status(id)
		statuses = append(statuses, status)
	}
	return statuses
}

// Status 返回独立的状态快照，未关联的 ID 返回 false。
func (loader *Loader) Status(id string) (Status, bool) {
	current, ok := loader.entries[id]

	if !ok {
		return Status{}, false
	}
	return Status{
		Installation: current.Installation,
		IsActive:     current.state != nil,
		HasLoadError: current.hasLoadError,
	}, true
}

// Enable 只在入口执行成功后启用扩展。已启用的扩展通过 Reload 重试。
func (loader *Loader) Enable(ctx context.Context, id string) error {
	current, err := loader.find(id)

	if err != nil {
		return err
	}
	if current.IsEnabled {
		return fmt.Errorf("extension %q is already enabled", id)
	}
	if err := current.load(ctx, id); err != nil {
		return err
	}
	if err := loader.saveIndex(id, &current.Installation); err != nil {
		current.stop()
		current.IsEnabled = false
		return err
	}
	return nil
}

// Disable 停止当前实例并清除本次加载失败标记，保留两个来源。
func (loader *Loader) Disable(id string) error {
	current, err := loader.find(id)

	if err != nil {
		return err
	}
	if current.IsEnabled {
		next := current.Installation
		next.IsEnabled = false

		if err := loader.saveIndex(id, &next); err != nil {
			return err
		}
		current.stop()
		current.Installation = next
	}
	current.hasLoadError = false
	return nil
}

// Reload 重载已启用的正式版或开发版。失败时保留启用意愿。
func (loader *Loader) Reload(ctx context.Context, id string) error {
	current, err := loader.find(id)

	if err != nil {
		return err
	}
	if !current.IsEnabled {
		return fmt.Errorf("extension %q is disabled", id)
	}
	return current.load(ctx, id)
}

// Switch 先切换到已关联的目标来源，仅在启用时重载，失败也不切回原来源。
func (loader *Loader) Switch(ctx context.Context, id string, source Source) error {
	current, err := loader.find(id)

	if err != nil {
		return err
	}
	if target := current.origin(source); target == nil || target.Directory == "" {
		return fmt.Errorf("extension %q has no %q source", id, source)
	}
	if current.Source == source {
		return nil
	}
	next := current.Installation
	next.Source = source
	return loader.changeSource(ctx, id, current, next)
}

// changeSource 一次保存关联和选择。只解除未选中的开发目录时，正式版无需重载。
func (loader *Loader) changeSource(ctx context.Context, id string, current *entry, next Installation) error {
	if err := loader.saveIndex(id, &next); err != nil {
		return err
	}
	previous := current.Source
	current.Installation = next

	if previous == next.Source {
		return nil
	}
	if !current.IsEnabled {
		current.hasLoadError = false
		return nil
	}
	return current.load(ctx, id)
}

// Close 结束所有实例并释放目录句柄。
func (loader *Loader) Close() {
	for _, current := range loader.entries {
		current.stop()
	}
	clear(loader.entries)
}

// register 为新 ID 创建一条记录，尚未执行入口。
func (loader *Loader) register(id string, installation Installation) *entry {
	current := &entry{Installation: installation}
	loader.entries[id] = current
	return current
}

// find 只查找已关联的扩展，不隐式安装或启用。
func (loader *Loader) find(id string) (*entry, error) {
	current := loader.entries[id]

	if current == nil {
		return nil, fmt.Errorf("unknown extension %q", id)
	}
	return current, nil
}

// Selected 返回当前选用的版本，包括禁用和加载失败的扩展。
func (installation Installation) Selected() Package {
	return *installation.origin(installation.Source)
}

// origin 返回指定来源的目录和清单，未关联的目录为空。
func (installation *Installation) origin(source Source) *Package {
	switch source {
	case Release:
		return &installation.Release
	case Development:
		return &installation.Development
	default:
		return nil
	}
}

// load 先释放旧实例，再读取所选目录。清单损坏或 ID 不符时保留原有展示信息。
func (current *entry) load(ctx context.Context, id string) error {
	current.stop()
	target := current.origin(current.Source)
	root, manifest, err := openPackage(target.Directory, current.Source, id)

	if err != nil {
		current.hasLoadError = true
		return err
	}
	target.Manifest = manifest
	return current.start(ctx, root)
}

// start 将校验清单时打开的目录交给 TypeScript，启用失败和重载失败各自保留原启用状态。
func (current *entry) start(ctx context.Context, root *os.Root) error {
	state, err := runBackground(ctx, root, current.origin(current.Source).Manifest)
	current.hasLoadError = err != nil

	if err != nil {
		// 安装时目录已重命名，句柄仍记着临时路径。错误应指向用户能找到的目录。
		return fmt.Errorf("load extension %q: %w", current.origin(current.Source).Directory, err)
	}
	current.state = state
	current.IsEnabled = true
	return nil
}

// stop 仅销毁实例，不改变选择和启用意愿。
func (current *entry) stop() {
	if current.state != nil {
		current.state.Close()
		current.state = nil
	}
}

// openPackageRoot 从父目录打开正式版，允许 Windows 在卸载成功后再释放实例。
func openPackageRoot(directory string, source Source) (*os.Root, error) {
	if source != Release {
		return os.OpenRoot(directory)
	}
	parent, err := os.OpenRoot(filepath.Dir(directory))

	if err != nil {
		return nil, err
	}
	defer parent.Close()
	return parent.OpenRoot(filepath.Base(directory))
}

// openPackage 在同一目录内读取清单并为执行入口保留句柄。
func openPackage(directory string, source Source, expectedID string) (*os.Root, Manifest, error) {
	root, err := openPackageRoot(directory, source)

	if err != nil {
		return nil, Manifest{}, fmt.Errorf("open extension: %w", err)
	}
	manifest, err := ReadManifest(root.FS(), source)

	if err != nil {
		root.Close()
		return nil, Manifest{}, fmt.Errorf("extension %q: %w", directory, err)
	}
	if expectedID != "" && manifest.ID != expectedID {
		root.Close()
		return nil, Manifest{}, fmt.Errorf("%s: expected id %q, got %q", filepath.Join(directory, "package.json"), expectedID, manifest.ID)
	}
	if err := manifest.checkEntry(root.FS()); err != nil {
		root.Close()
		return nil, Manifest{}, fmt.Errorf("extension %q: %w", directory, err)
	}
	return root, manifest, nil
}
