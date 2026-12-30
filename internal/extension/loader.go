package extension

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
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
	resources    *resources
}

// Loader 按包名管理两个来源。宿主串行调用，耗时的入口可通过 context 取消。
type Loader struct {
	// BeforeReload 在替换实例前提供新包的文件，供宿主读取设置声明。
	BeforeReload func(Package, fs.FS)
	directory    string
	run          func(context.Context, *os.Root, Manifest, registrations) (instance, error)
	entries      map[string]*entry
	contexts     contexts

	// 只有入口的取消操作跨线程。已排队的启动项值为 nil，开始加载时换成取消函数。
	mu      sync.Mutex
	loading map[string]context.CancelFunc
}

// Interrupt 取消指定包待执行的启动项或中断正在执行的入口，不访问安装记录。
func (loader *Loader) Interrupt(packageName string) bool {
	loader.mu.Lock()
	cancel, ok := loader.loading[packageName]
	delete(loader.loading, packageName)
	loader.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return ok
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
	resources    *resources
}

// Add 首次关联只保存安装记录。为已有扩展添加开发目录时沿用启用状态。
func (loader *Loader) Add(ctx context.Context, directory string, source Source) (string, error) {
	if loader.directory == "" || directory == "" {
		return "", errors.New("add extension: missing installation or source directory")
	}
	directory, err := filepath.Abs(directory)

	if err != nil {
		return "", fmt.Errorf("locate extension: %w", err)
	}
	root, manifest, err := loader.openPackage(directory, source, "")

	if err != nil {
		return "", err
	}
	root.Close()
	packageName := manifest.PackageName

	if source == Release && directory != filepath.Join(loader.directory, packageName) {
		return "", fmt.Errorf("extension %q: expected release in %q", packageName, filepath.Join(loader.directory, packageName))
	}
	return loader.attach(ctx, Package{Directory: directory, Manifest: manifest}, source)
}

// checkID 只允许同一包的正式版和开发版共用 ID。禁用扩展不释放 ID。
func (loader *Loader) checkID(manifest Manifest) error {
	for name, other := range loader.entries {
		if name != manifest.PackageName && (other.Release.ID == manifest.ID || other.Development.ID == manifest.ID) {
			return fmt.Errorf("extension ID %q is already in use by %q", manifest.ID, name)
		}
	}
	return nil
}

// attach 本地目录与归档共用安装记录。新包由宿主在安装完成后另行启用。
func (loader *Loader) attach(ctx context.Context, candidate Package, source Source) (string, error) {
	packageName := candidate.PackageName
	current := loader.entries[packageName]

	if current == nil {
		current = loader.register(packageName, Installation{Source: source})
		*current.origin(source) = candidate

		if err := loader.saveIndex(packageName, &current.Installation); err != nil {
			delete(loader.entries, packageName)
			return "", err
		}
		return packageName, nil
	}
	if current.origin(source).Directory != "" {
		return "", fmt.Errorf("extension %q already has a %s version", packageName, source)
	}
	// 补装正式版不改变选择，其目录可以在下次启动时直接发现。
	if source == Release {
		current.Release = candidate
		return packageName, nil
	}
	next := current.Installation
	next.Development = candidate
	next.Source = Development
	return packageName, loader.changeSource(ctx, packageName, current, next)
}

// packageNames 让本地资源和入口按相同顺序加载。
func (loader *Loader) packageNames() []string {
	return slices.Sorted(maps.Keys(loader.entries))
}

// Statuses 按包名返回所有安装记录和加载结果的快照，无需启动扩展。
func (loader *Loader) Statuses() []Status {
	statuses := make([]Status, 0, len(loader.entries))

	for _, packageName := range loader.packageNames() {
		status, _ := loader.Status(packageName)
		statuses = append(statuses, status)
	}
	return statuses
}

// Status 返回独立的状态快照，未关联的包名返回 false。
func (loader *Loader) Status(packageName string) (Status, bool) {
	current, ok := loader.entries[packageName]

	if !ok {
		return Status{}, false
	}
	return Status{
		Installation: current.Installation,
		IsActive:     current.state != nil,
		HasLoadError: current.hasLoadError,
		resources:    current.resources,
	}, true
}

// Enable 只在入口执行成功后启用扩展。已启用的扩展通过 Reload 重试。
func (loader *Loader) Enable(ctx context.Context, packageName string) error {
	current, err := loader.find(packageName)

	if err != nil {
		return err
	}
	if current.IsEnabled {
		return fmt.Errorf("extension %q is already enabled", packageName)
	}
	if err := loader.load(ctx, current, false); err != nil {
		return err
	}
	// 在写入启用选择前响应取消，释放刚完成初始化的实例。
	err = ctx.Err()

	if err == nil {
		err = loader.saveIndex(packageName, &current.Installation)
	}
	if err != nil {
		current.stop()
		current.IsEnabled = false
		return err
	}
	loader.contexts.publish(packageName, current)
	return nil
}

// Disable 停止当前实例并清除本次加载失败标记，保留两个来源。
func (loader *Loader) Disable(packageName string) error {
	return loader.DisableAt(packageName, "")
}

// DisableAt 将排队中的来源选择和禁用状态一次写入索引，不启动目标入口。空来源保留当前选择。
func (loader *Loader) DisableAt(packageName string, source Source) error {
	current, err := loader.find(packageName)

	if err != nil {
		return err
	}
	if source == "" {
		source = current.Source
	} else if err := current.checkSource(source); err != nil {
		return err
	}
	if current.IsEnabled || current.Source != source {
		next := current.Installation
		next.Source = source
		next.IsEnabled = false

		if err := loader.saveIndex(packageName, &next); err != nil {
			return err
		}
		current.stop()
		current.Installation = next
		loader.contexts.publish(packageName, current)
	}
	current.hasLoadError = false
	return nil
}

// Reload 只重载已启用的扩展，失败后仍保留启用状态。
func (loader *Loader) Reload(ctx context.Context, packageName string) error {
	current, err := loader.find(packageName)

	if err != nil {
		return err
	}
	if !current.IsEnabled {
		return fmt.Errorf("extension %q is disabled", packageName)
	}
	return loader.load(ctx, current, false)
}

// Switch 先切换到已关联的目标来源，仅在启用时重载，失败也不切回原来源。
func (loader *Loader) Switch(ctx context.Context, packageName string, source Source) error {
	current, err := loader.find(packageName)

	if err != nil {
		return err
	}
	if err := current.checkSource(source); err != nil {
		return err
	}
	next := current.Installation
	next.Source = source
	return loader.changeSource(ctx, packageName, current, next)
}

// changeSource 一次保存关联和选择。撤销排队中的切换时，安装记录可能没有变化。
func (loader *Loader) changeSource(ctx context.Context, packageName string, current *entry, next Installation) error {
	previous := current.Source

	if current.Installation != next {
		if err := loader.saveIndex(packageName, &next); err != nil {
			return err
		}
		current.Installation = next
	}
	if previous == next.Source {
		// 切回原版或解除关联时，只恢复被切换中断的启动，不重启已有实例或重试加载失败的入口。
		if current.IsEnabled && current.state == nil && !current.hasLoadError {
			return loader.load(ctx, current, false)
		}
		return nil
	}
	current.resources = nil

	if !current.IsEnabled {
		current.hasLoadError = false
		return nil
	}
	return loader.load(ctx, current, false)
}

// Close 结束所有实例并释放目录句柄。
func (loader *Loader) Close() {
	for _, current := range loader.entries {
		current.stop()
	}
	clear(loader.entries)
	clear(loader.contexts.sources)
}

// register 为新安装的扩展创建一条记录，尚未执行入口。
func (loader *Loader) register(packageName string, installation Installation) *entry {
	current := &entry{Installation: installation}
	loader.entries[packageName] = current
	return current
}

// find 只查找已关联的扩展，不隐式安装或启用。
func (loader *Loader) find(packageName string) (*entry, error) {
	current := loader.entries[packageName]

	if current == nil {
		return nil, fmt.Errorf("unknown extension %q", packageName)
	}
	return current, nil
}

func (current *entry) checkSource(source Source) error {
	if target := current.origin(source); target == nil || target.Directory == "" {
		return fmt.Errorf("extension %q has no %q source", current.Selected().PackageName, source)
	}
	return nil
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

// load 在同一把锁内检查启动项并登记取消函数，避免两步之间漏掉中断。
func (loader *Loader) load(ctx context.Context, current *entry, isStartup bool) (err error) {
	target := current.origin(current.Source)
	loader.mu.Lock()

	if _, ok := loader.loading[target.PackageName]; isStartup && !ok {
		loader.mu.Unlock()
		return nil
	}
	activationCtx, cancel := context.WithCancel(ctx)
	loader.loading[target.PackageName] = cancel
	loader.mu.Unlock()
	defer loader.Interrupt(target.PackageName)

	if current.IsEnabled {
		// 首次启用时连同启用选择一起保存，重载时仅在注册信息变化时写索引。
		defer loader.contexts.publish(target.PackageName, current)
		previous := current.resources
		current.stop()
		defer func() {
			if ctx.Err() == nil && !previous.sameIndex(current.resources) {
				err = errors.Join(err, loader.saveIndex(target.PackageName, &current.Installation))
			}
		}()
	}
	root, manifest, err := loader.openPackage(target.Directory, current.Source, target.PackageName)

	if err != nil {
		current.hasLoadError = true
		return err
	}
	target.Manifest = manifest

	if current.IsEnabled && !isStartup && loader.BeforeReload != nil {
		loader.BeforeReload(*target, root.FS())
	}
	var pending resources
	state, err := loader.run(activationCtx, root, target.Manifest, loader.hooks(root, &pending))

	current.hasLoadError = err != nil && !errors.Is(err, context.Canceled)

	if err != nil {
		return fmt.Errorf("load extension %q: %w", target.Directory, err)
	}
	if len(pending.files) != 0 || len(pending.themes) != 0 || len(pending.languages) != 0 || pending.server != nil {
		current.resources = &pending
	}
	current.state = state
	current.IsEnabled = true
	return nil
}

// stop 释放实例和注册资源，保留所选来源和启用状态。
func (current *entry) stop() {
	current.resources = nil

	if current.state != nil {
		current.state.Close()
		current.state = nil
	}
}

// openPackageRoot 将正式版限制在安装目录内，防止作用域目录的软链接指向外部。
func (loader *Loader) openPackageRoot(directory string, source Source) (*os.Root, error) {
	if source != Release {
		return os.OpenRoot(directory)
	}
	relative, err := filepath.Rel(loader.directory, directory)

	if err != nil {
		return nil, err
	}
	parent, err := os.OpenRoot(loader.directory)

	if err != nil {
		return nil, err
	}
	defer parent.Close()
	return parent.OpenRoot(relative)
}

// openPackage 新关联、发现正式版和执行入口时，均在读取清单的同一目录内检查入口。
func (loader *Loader) openPackage(directory string, source Source, expectedName string) (*os.Root, Manifest, error) {
	root, manifest, err := loader.openManifest(directory, source, expectedName)

	if err != nil {
		return nil, Manifest{}, err
	}
	if err := manifest.checkEntry(root.FS()); err != nil {
		root.Close()
		return nil, Manifest{}, fmt.Errorf("extension %q: %w", directory, err)
	}
	return root, manifest, nil
}

// openManifest 恢复和加载共用包名与 ID 校验。调用方接管目录句柄。
func (loader *Loader) openManifest(directory string, source Source, expectedName string) (*os.Root, Manifest, error) {
	root, err := loader.openPackageRoot(directory, source)

	if err != nil {
		return nil, Manifest{}, fmt.Errorf("open extension: %w", err)
	}
	manifest, err := ReadManifest(root.FS(), source)

	if err != nil {
		root.Close()
		return nil, Manifest{}, fmt.Errorf("extension %q: %w", directory, err)
	}
	if expectedName != "" && manifest.PackageName != expectedName {
		root.Close()
		return nil, Manifest{}, fmt.Errorf("%s: expected name %q, got %q", filepath.Join(directory, "package.json"), expectedName, manifest.PackageName)
	}
	if err := loader.checkID(manifest); err != nil {
		root.Close()
		return nil, Manifest{}, err
	}
	return root, manifest, nil
}
