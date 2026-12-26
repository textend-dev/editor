package extension

import (
	"context"
	"fmt"
	"log"
	"os"
	"path"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
)

// background 独占一个脚本环境。定时回调中的动态导入仍使用加载时打开的包目录。
type background struct {
	root   *os.Root
	loop   *eventloop.Loop
	cancel context.CancelFunc
}

// runBackground 只在启动期间接受启用或重载任务的取消信号。
func runBackground(ctx context.Context, root *os.Root, manifest Manifest) (instance, error) {
	if err := ctx.Err(); err != nil {
		root.Close()
		return nil, err
	}
	lifetime, cancel := context.WithCancel(context.Background())
	state := &background{root: root, cancel: cancel}
	stop := context.AfterFunc(ctx, cancel)
	err := state.load(lifetime, manifest)

	if !stop() && err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = state.loop.Start()
	}
	if err != nil {
		state.Close()
		return nil, err
	}
	return state, nil
}

// load 入口先独占运行时，执行成功后再把定时器和后续任务交给事件循环。
func (state *background) load(ctx context.Context, manifest Manifest) error {
	modules := make(map[string]*moejs.Module)
	compile := func(name string) (*moejs.Module, error) {
		if module := modules[name]; module != nil {
			return module, nil
		}
		data, err := state.root.ReadFile(name)
		if err != nil {
			return nil, err
		}
		module, err := moejs.CompileWith(name, string(data), moejs.CompileOptions{TypeScript: true, Context: ctx})

		if err != nil {
			return nil, err
		}
		modules[name] = module
		return module, nil
	}
	resolve := func(from moejs.Referrer, specifier string) (*moejs.Module, error) {
		if from == nil {
			return nil, fmt.Errorf("expected a relative import, got %q", specifier)
		}
		name := packagePath(from.Name(), specifier)

		if path.Ext(name) != ".ts" {
			return nil, fmt.Errorf("invalid extension module path %q", specifier)
		}
		return compile(name)
	}
	entry, err := compile(manifest.Entry)

	if err != nil {
		return err
	}
	linked, err := moejs.Link(entry, resolve)

	if err != nil {
		return err
	}
	runtime := moejs.NewRuntime(moejs.Options{Importer: &moejs.Importer{Resolve: resolve}})
	state.loop, err = eventloop.New(runtime, eventloop.Options{
		OnError: func(err error) { log.Printf("textend: %s: %v", manifest.PackageName, err) },
	})

	if err != nil {
		return err
	}
	return runtime.RunContext(ctx, func(runtime *moejs.Runtime) error {
		return runtime.Load(linked)
	})
}

// Close 从循环外中断正在执行的脚本，等待回调结束后再关闭目录。
func (state *background) Close() {
	state.cancel()

	if state.loop != nil {
		state.loop.Terminate()
	}
	state.root.Close()
}
