package app

import (
	"context"
	"log"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
)

// extensionHost 由进程持有。后台独占加载器，主线程只读最近一次交付的状态。
type extensionHost struct {
	loader   *extension.Loader
	statuses *ui.Signal[[]extension.Status]
	isBusy   *ui.Signal[bool]
	dispatch func(func())
	cancel   context.CancelFunc
	pending  sync.WaitGroup
}

// extensionAction 返回受影响的扩展 ID。启动或未安装成功时没有单个目标。
type extensionAction func(context.Context, *extension.Loader) (string, error)

// initExtensions 在执行入口之前恢复本地扩展记录。
func (app *App) initExtensions(dataDir string) {
	if dataDir == "" {
		return
	}
	loader, err := extension.Open(filepath.Join(dataDir, "extensions"))

	if err != nil {
		log.Printf("textend: %v", err)
		return
	}
	statuses := loader.Statuses()
	app.extensions = &extensionHost{
		loader:   loader,
		statuses: ui.NewSignalFunc(statuses, nil),
		isBusy:   ui.NewSignal(false),
		// WhenReady 异步投递结果，退出时主线程可以等待后台任务结束。
		dispatch: mygo.App.WhenReady,
	}
}

// start 在后台串行执行同一加载器的入口，退出时先取消，再等待实例释放。
func (host *extensionHost) start() func() {
	host.run(func(ctx context.Context, loader *extension.Loader) (string, error) {
		return "", loader.LoadEnabled(ctx)
	}, func(err error) {
		if err != nil {
			log.Printf("textend: %v", err)
		}
	})
	return func() {
		if host.cancel != nil {
			host.cancel()
		}
		host.pending.Wait()
		host.loader.Close()
	}
}

// run 串行执行扩展操作，在主线程交付结果后再接受下一项操作。
func (host *extensionHost) run(action extensionAction, done func(error)) {
	if host.isBusy.Peek() {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	host.cancel = cancel
	host.isBusy.Set(true)
	host.pending.Go(func() {
		_, err := action(ctx, host.loader)
		statuses := host.loader.Statuses()

		host.dispatch(func() {
			if ctx.Err() != nil {
				return
			}
			cancel()
			host.cancel = nil
			host.statuses.Set(statuses)
			host.isBusy.Set(false)
			done(err)
		})
	})
}
