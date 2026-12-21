package extension

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
)

// runOnBackground 在实例自己的事件循环里调用测试入口，避免并发访问脚本环境。
func runOnBackground(t *testing.T, state *background, call func(*moejs.Runtime, moejs.Hook) error) {
	t.Helper()
	done := make(chan error, 1)
	accepted := state.loop.RunOnLoop(func(runtime *moejs.Runtime) {
		hook, err := runtime.Module().Hook("run")

		if err == nil {
			err = call(runtime, hook)
		}
		done <- err
	})

	if !accepted {
		t.Fatal("background stopped before the call")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// TestBackgroundModules 静态导入和稍后的动态导入共用模块，同名文件在不同扩展中独立执行。
func TestBackgroundModules(t *testing.T) {
	loader := openPackages(t, t.TempDir())

	for _, id := range []string{"first", "second"} {
		directory := extensionDir(t, id, "")

		if err := os.Mkdir(filepath.Join(directory, "lib"), 0700); err != nil {
			t.Fatal(err)
		}
		writeFile(t, directory, "main.ts", `
			import { token } from "./token.ts"
			export async function run(): Promise<boolean> {
				const late = await import("./lib/late.ts")
				return late.token === token
			}
		`)
		writeFile(t, directory, "token.ts", `
			if (globalThis.loaded) throw new Error("evaluated twice")
			globalThis.loaded = true
			export const token = {}
		`)
		writeFile(t, directory, "lib/late.ts", `export { token } from "../token.ts"`)
		ctx, cancel := context.WithCancel(t.Context())
		name, err := loader.Add(ctx, directory, Development)

		if err == nil {
			err = loader.Enable(ctx, name)
		}
		cancel()

		if err != nil {
			t.Fatal(err)
		}
		state := loader.entries[name].state.(*background)
		runOnBackground(t, state, func(runtime *moejs.Runtime, hook moejs.Hook) error {
			promise, err := runtime.Call(hook)

			if err != nil {
				return err
			}
			status, value, ok := moejs.PromiseResult(promise)

			if !ok || status != moejs.PromiseFulfilled || value != moejs.Bool(true) {
				return fmt.Errorf("dynamic import: status=%v, result=%v", status, value)
			}
			return nil
		})
	}
}

// TestBackgroundTimerInterrupt 每次都等定时回调进入脚本才停用实例，确认旧循环和目录都已释放。
func TestBackgroundTimerInterrupt(t *testing.T) {
	for _, action := range []string{"disable", "reload", "uninstall", "close"} {
		t.Run(action, func(t *testing.T) {
			loader := openPackages(t, t.TempDir())
			directory := extensionDir(t, "timer", "")
			writeFile(t, directory, "main.ts", `
				export function run(started: () => void) {
					setTimeout(() => {
						for (let first = true; ; first = false) {
							if (first) started()
						}
					}, 1)
				}
			`)
			name := addSource(t, loader, directory, Development)
			old := loader.entries[name].state.(*background)
			started := make(chan struct{})
			runOnBackground(t, old, func(runtime *moejs.Runtime, hook moejs.Hook) error {
				notify := runtime.Function("started", 0, func(*moejs.Realm, moejs.Value, []moejs.Value) (moejs.Value, error) {
					close(started)
					return moejs.Undefined(), nil
				})
				_, err := runtime.Call(hook, notify)
				return err
			})

			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("timer did not start")
			}
			var err error

			switch action {
			case "disable":
				err = loader.Disable(name)
			case "reload":
				err = loader.Reload(t.Context(), name)
				checkStatus(t, loader, name, Development, true, false)
			case "uninstall":
				err = loader.Uninstall(name)
			case "close":
				loader.Close()
			}
			if err != nil {
				t.Fatal(err)
			}
			if old.loop.RunOnLoop(func(*moejs.Runtime) {}) || !errors.Is(old.loop.Stop(), eventloop.ErrTerminated) {
				t.Fatal("old loop was not terminated")
			}
			if _, err := old.root.Stat("main.ts"); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("old root still open: %v", err)
			}
		})
	}
}
