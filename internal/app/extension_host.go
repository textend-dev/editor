package app

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/language"
	"github.com/textend-dev/editor/internal/marketplace"
	"github.com/textend-dev/editor/locales"
)

// extensionHost 由进程持有。主线程维护展示状态，后台执行任务期间独占加载器。
type extensionHost struct {
	loader          *extension.Loader
	statuses        *ui.Signal[[]extension.Status]
	isBusy          *ui.Signal[bool]
	locales         localePacks
	refreshThemes   func([]extension.Status)
	refreshModes    func()
	settingsDir     string
	settingsChanged bool // 任务执行期间主线程接纳了新的扩展设置。
	settings        map[string]*extensionSettings
	listings        map[string]marketplace.Listing
	progress        *ui.Signal[map[string]*extensionJob]
	queue           []*extensionJob
	dispatch        func(func())
	ctx             context.Context
	cancel          context.CancelFunc
	pending         sync.WaitGroup
}

// extensionAction 返回受影响的完整包名。
type extensionAction func(context.Context, *extension.Loader) (string, error)

// initExtensions 在设置和启动提示之前恢复本地扩展记录及界面语言。
func (app *App) initExtensions(dataDir string) {
	if dataDir == "" {
		return
	}
	loader, err := extension.Open(filepath.Join(dataDir, "extensions"))

	if err != nil {
		log.Printf("textend: %v", err)
		return
	}
	loader.SetAppSettings(app.settings.Current())
	statuses := loader.Statuses()
	ctx, cancel := context.WithCancel(context.Background())
	app.extensions = &extensionHost{
		ctx: ctx, cancel: cancel,
		progress:      ui.NewSignalFunc(make(map[string]*extensionJob), nil),
		loader:        loader,
		refreshThemes: app.refreshThemes,
		refreshModes:  app.refreshModes,
		settingsDir:   filepath.Join(dataDir, "config", "extensions"),
		settings:      make(map[string]*extensionSettings),
		statuses:      ui.NewSignalFunc(statuses, nil),
		isBusy:        ui.NewSignal(false),
		listings:      make(map[string]marketplace.Listing),
		// WhenReady 异步投递结果，退出时主线程可以等待后台任务结束。
		dispatch: mygo.App.WhenReady,
	}
	loader.OnServerConfig = func(server *language.Server, config map[string]any) {
		app.extensions.dispatch(func() { app.session.services.SetConfig(server, config) })
	}

	for _, status := range statuses {
		if err := app.extensions.refreshSettings(status.Selected(), false); err != nil {
			log.Printf("textend: %v", err)
		}
	}

	// ChosenLocale 在 MyGo 就绪前会阻塞。
	var saved string

	if mygo.App.IsReady() {
		saved = mygo.App.ChosenLocale()
	}
	if err := app.extensions.locales.load(locales.Catalog, statuses, saved); err != nil {
		log.Printf("textend: %v", err)
	}

	if mygo.App.IsReady() {
		mygo.App.SetLocale(startupLocale(locales.Catalog, saved))
	}
}

// start 入口在各自的运行时执行，只将提交放入管理队列。首屏译文等全部入口交接后再撤销。
func (host *extensionHost) start() {
	if !slices.ContainsFunc(host.statuses.Peek(), func(status extension.Status) bool { return status.IsEnabled }) {
		return
	}
	remaining := 1
	finish := func(err error) {
		remaining--
		if remaining == 0 {
			err = errors.Join(err, host.locales.refresh("", nil))
		}
		if err != nil {
			log.Printf("textend: %v", err)
		}
	}
	host.run("", manageExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		remaining += loader.StartEnabled(ctx, func(task *extension.Activation) {
			host.dispatch(func() {
				if ctx.Err() != nil {
					return
				}
				host.run("", manageExtension, func(context.Context, *extension.Loader) (string, error) {
					return task.Commit()
				}, finish)
			})
		})
		return "", nil
	}, finish)
}

// stop 先取消执行中的入口和在途任务，再等待加载器交回所有权并终止事件循环。
func (host *extensionHost) stop() {
	host.cancel()
	host.pending.Wait()
	host.loader.Close()
	host.locales.close()
}

type extensionOperation int

const (
	manageExtension extensionOperation = iota
	enableExtension
	disableExtension
	reloadExtension
	switchToDevelopment
	switchToRelease
	installRelease
	updateRelease
	uninstallExtension
	unlinkActive
	unlinkInactive
)

// switchTarget 菜单、列表和加载器共用本次切换的目标来源。
func (operation extensionOperation) switchTarget() extension.Source {
	switch operation {
	case switchToDevelopment:
		return extension.Development
	case switchToRelease:
		return extension.Release
	}
	return ""
}

// replaces 只替换尚未交给加载器的任务。确认解除关联后，不再启动排队中的开发版。
func (operation extensionOperation) replaces(queued extensionOperation) bool {
	switch queued {
	case reloadExtension:
		return operation != reloadExtension
	case switchToRelease:
		return operation == switchToDevelopment
	case switchToDevelopment:
		return operation == switchToRelease || operation == unlinkActive
	}
	return false
}

// extensionJob 在主线程排队。轮到该任务时，后台收到上一次操作交付的安装记录。
type extensionJob struct {
	packageName string
	operation   extensionOperation
	isDisabling bool
	cancel      context.CancelFunc
	turn        chan []extension.Status
}

// canInterrupt 启动和重载期间保留状态菜单，解除未选中的开发目录也不阻止用户中断正式版。
func (job *extensionJob) canInterrupt() bool {
	if job.isDisabling {
		return false
	}
	return job.operation == unlinkActive || job.operation == reloadExtension || job.operation.switchTarget() != "" ||
		job.operation == unlinkInactive || job.operation == updateRelease && job.cancel == nil
}

// track 按包名共享操作状态，两个页面不会同时发起同一包的操作。
func (host *extensionHost) track(packageName string, operation extensionOperation, cancel context.CancelFunc) *extensionJob {
	job := &extensionJob{packageName: packageName, operation: operation, cancel: cancel, turn: make(chan []extension.Status, 1)}

	if packageName != "" {
		if host.progress.Peek()[packageName] != nil {
			return nil
		}
		host.progress.Peek()[packageName] = job
		host.progress.Notify()
	}
	return job
}

// forget 只移除本次任务。取消后即使重新点击同一行，旧请求也不会覆盖新的进度。
func (host *extensionHost) forget(job *extensionJob) {
	if job.packageName != "" {
		delete(host.progress.Peek(), job.packageName)
		host.progress.Notify()
	}
}

// enqueue 本地操作直接入队，在线操作在归档完整下载并通过校验后入队。
func (host *extensionHost) enqueue(job *extensionJob) {
	host.queue = append(host.queue, job)

	if !host.isBusy.Peek() {
		host.advance()
	}
}

// dequeue 只移除尚未交给加载器的任务，保留其余任务的顺序。
func (host *extensionHost) dequeue(job *extensionJob) bool {
	index := slices.Index(host.queue, job)

	if index < 0 {
		return false
	}
	host.queue = slices.Delete(host.queue, index, index+1)
	return true
}

// advance 串行交给加载器。开始写入后不再接受该包的取消操作。
func (host *extensionHost) advance() {
	host.isBusy.Set(len(host.queue) != 0)

	if len(host.queue) == 0 {
		return
	}
	job := host.queue[0]
	host.queue = slices.Delete(host.queue, 0, 1)

	if job.cancel != nil && job.operation != enableExtension {
		job.cancel = nil
		host.progress.Notify()
	}
	host.settingsChanged = false
	job.turn <- host.statuses.Peek()
}

// run 将本地管理操作和已确认的卸载放进同一条队列。
func (host *extensionHost) run(packageName string, operation extensionOperation, action extensionAction, done func(error)) {
	// 解除未选中的开发目录不改变正式版，其余同包管理操作取代原入口。
	if packageName != "" && operation != unlinkInactive {
		previous := host.progress.Peek()[packageName]

		switch {
		case previous == nil:
			host.loader.Interrupt(packageName)
		case previous.operation.switchTarget() != "" && operation == disableExtension && slices.Contains(host.queue, previous):
			// 原位禁用，保留列表已显示的目标来源和其他包的排队顺序。
			previous.isDisabling = true
			host.progress.Notify()
			return
		case operation.replaces(previous.operation) && host.dequeue(previous):
			close(previous.turn)
			host.forget(previous)
		case previous.canInterrupt() && host.loader.Interrupt(packageName):
			host.forget(previous)
		}
	}
	job := host.track(packageName, operation, nil)

	if job == nil {
		return
	}
	host.enqueue(job)
	host.pending.Go(func() { host.execute(host.ctx, job, action, done) })
}

// enable 首次安装和手动启用共用一个可单独中断的任务。
func (host *extensionHost) enable(packageName string, done func(error)) {
	ctx, cancel := context.WithCancel(host.ctx)
	job := host.track(packageName, enableExtension, cancel)

	if job == nil {
		cancel()
		return
	}
	host.enqueue(job)
	host.pending.Go(func() {
		defer cancel()
		host.execute(ctx, job, func(ctx context.Context, loader *extension.Loader) (string, error) {
			err := loader.Enable(ctx, packageName)

			if errors.Is(err, context.Canceled) {
				return packageName, nil
			}
			return packageName, err
		}, done)
	})
}

// cancelJob 下载和排队时可直接移除任务。入口已开始执行时等加载器交回状态再放行下一项。
func (host *extensionHost) cancelJob(job *extensionJob) {
	if job.cancel == nil || host.progress.Peek()[job.packageName] != job {
		return
	}
	job.cancel()

	if !host.dequeue(job) && job.operation == enableExtension {
		return
	}
	close(job.turn)

	if job.operation == enableExtension {
		// 后台仍在读取原快照，取消重试只更新主线程的副本。
		statuses := host.statuses.Peek()

		for i := range statuses {
			if statuses[i].HasLoadError && statuses[i].Selected().PackageName == job.packageName {
				statuses = slices.Clone(statuses)
				statuses[i].HasLoadError = false
				host.statuses.Set(statuses)
				break
			}
		}
	}
	host.forget(job)
}

// download 每个下载独立写临时文件。切换搜索条件、列表或关闭管理页都不影响下载。
func (host *extensionHost) download(client *http.Client, listing marketplace.Listing, operation extensionOperation, done func(error)) {
	ctx, cancel := context.WithCancel(host.ctx)
	job := host.track(listing.PackageName, operation, cancel)

	if job == nil {
		cancel()
		return
	}
	host.pending.Go(func() {
		archive, err := os.CreateTemp("", "textend-*.tgz")

		if err == nil {
			defer os.Remove(archive.Name())
			defer archive.Close()
			err = listing.Download(ctx, client, archive)

			if err == nil {
				_, err = archive.Seek(0, io.SeekStart)
			}
		}
		host.dispatch(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				cancel()
				host.forget(job)
				done(err)
				return
			}
			host.enqueue(job)
		})

		if err == nil {
			defer cancel()
			host.execute(ctx, job, func(ctx context.Context, loader *extension.Loader) (string, error) {
				if operation == updateRelease {
					return loader.Update(ctx, archive, listing.Manifest)
				}
				return loader.Install(ctx, archive, &listing.Manifest)
			}, done)
		}
	})
}

// execute 只有获准的后台任务访问加载器，主线程接收结果后再放行下一项。
func (host *extensionHost) execute(ctx context.Context, job *extensionJob, action extensionAction, done func(error)) {
	var before []extension.Status
	var ok bool

	select {
	case <-host.ctx.Done():
		return
	case before, ok = <-job.turn:
		if !ok {
			return
		}
	}
	var packageName string
	var err error
	var prepared *extensionSettings
	var settingsErr error
	var didPrepare bool
	host.loader.BeforeReload = func(pkg extension.Package, files fs.FS) {
		didPrepare = true
		prepared, settingsErr = host.readSettings(pkg, files, job.operation == updateRelease)
		host.loader.SetExtensionSettings(pkg.PackageName, prepared.snapshot())
	}

	if job.isDisabling {
		packageName = job.packageName
		err = host.loader.DisableAt(packageName, job.operation.switchTarget())
	} else {
		packageName, err = action(ctx, host.loader)
	}
	host.loader.BeforeReload = nil
	statuses := host.loader.Statuses()
	isNew := len(statuses) > len(before)
	// 连续重载失败时，扩展状态相同，磁盘上的设置声明和译文仍可能变化。
	isReload := job.operation == reloadExtension
	isRefreshNeeded := packageName != "" && (isReload || err == nil || !slices.Equal(before, statuses))
	var current extension.Status
	var hasPackageChange bool

	if isRefreshNeeded {
		current, _ = host.loader.Status(packageName)
		hasPackageChange = current.Source == "" || !slices.ContainsFunc(before, func(status extension.Status) bool {
			return status.Selected() == current.Selected()
		})
	}
	host.dispatch(func() {
		if host.ctx.Err() != nil {
			return
		}
		// 任务执行期间，主线程只会在原列表上清除重试错误。新列表可能已增删包，不能沿用旧下标。
		visible := host.statuses.Peek()
		hasCanceledRetry := false

		for i := range before {
			if before[i].HasLoadError && !visible[i].HasLoadError {
				// 重试前已经禁用，Disable 只清除内存中的错误，不写索引。
				err = errors.Join(err, host.loader.Disable(before[i].Selected().PackageName))
				hasCanceledRetry = true
			}
		}
		if hasCanceledRetry {
			statuses = host.loader.Statuses()
		}
		// 中断只停止入口。已写盘的来源或版本必须在放行下一个任务前同步到界面和设置。
		isInterrupted := job.packageName != "" && host.progress.Peek()[job.packageName] != job

		// 即使入口被中断，设置页仍需接收已提供给 SDK 的声明。期间有保存则以新文件为准。
		if didPrepare && !host.settingsChanged {
			host.applySettings(packageName, prepared)
			err = errors.Join(err, settingsErr)
		} else if isRefreshNeeded && (hasPackageChange || isReload || didPrepare) {
			if current.Source == "" {
				delete(host.settings, packageName)
			} else {
				err = errors.Join(err, host.refreshSettings(current.Selected(), isNew || job.operation == updateRelease))
			}
		}

		if packageName != "" && (!isInterrupted || hasPackageChange) {
			if isRefreshNeeded {
				err = errors.Join(err, host.locales.refresh(packageName, current.DisplayLanguages()))
			}
			host.publish(packageName, before, statuses)
		}
		if isInterrupted {
			host.advance()
			return
		}
		host.forget(job)

		// 设置声明的错误独立于安装结果，不能阻止已安装的扩展启用。
		if isNew {
			// 本地首次安装成功后，先取消同包尚未写盘的市场安装，再自动启用。
			if pending := host.progress.Peek()[packageName]; pending != nil && pending.operation == installRelease {
				host.cancelJob(pending)
			}
			host.enable(packageName, func(loadErr error) { done(errors.Join(err, loadErr)) })
		}
		host.advance()

		if !isNew {
			done(err)
		}
	})
}

// publish 模式和服务器可以来自不同扩展，任一方变化时都要重新绑定文档。
func (host *extensionHost) publish(packageName string, before, statuses []extension.Status) {
	host.refreshThemes(statuses)
	host.statuses.Set(statuses)
	affectsLanguages := func(status extension.Status) bool {
		return status.Selected().PackageName == packageName && (len(status.Languages()) > 0 || status.Server() != nil)
	}

	if slices.ContainsFunc(before, affectsLanguages) || slices.ContainsFunc(statuses, affectsLanguages) {
		host.refreshModes()
	}
}
