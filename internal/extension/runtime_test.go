package extension

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

// TestBackgroundCore 私有绑定只属于 SDK 模块，扩展只能访问公开的注册入口。
func TestBackgroundCore(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	directory := extensionDir(t, "example", "")
	writeFile(t, directory, "main.ts", `
		import * as core from "@textend/core"

		const names = Object.getOwnPropertyNames(core).sort().join(",")

		if (names !== "defineLanguage,defineLanguageServer,defineLocale,defineTheme,useApp,useExtension") {
			throw new Error("unexpected SDK exports: " + names)
		}

		for (const key of ["app", "extension", "registerLocale", "registerTheme", "registerLanguage", "registerLanguageServer"]) {
			if (key in import.meta || key in globalThis) throw new Error("exposed host binding: " + key)
		}
	`)
	addSource(t, loader, directory, Development)
}

// TestBackgroundThemeArguments 宿主只接受字符串参数，资源 URL 必须指向当前扩展。
func TestBackgroundThemeArguments(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	directory := extensionDir(t, "palette", "")
	name, err := loader.Add(t.Context(), directory, Development)

	if err != nil {
		t.Fatal(err)
	}
	for _, override := range []string{
		"id: 1", "name: false", "appearance: null", "src: undefined",
		`src: "./night.json"`, `src: "textend://other/night.json"`, `src: "textend://palette/%2e%2e/night.json"`,
	} {
		writeFile(t, directory, "main.ts", `
			import { defineTheme } from "@textend/core"
			const night = { id: "night", name: "Night", appearance: "dark", src: import.meta.resolve("./night.json") }
			defineTheme({ ...night, `+override+` })
		`)

		if err := loader.Enable(t.Context(), name); err == nil || !strings.Contains(err.Error(), "defineTheme requires") {
			t.Fatalf("%s: %v", override, err)
		}
	}
}

// TestBackgroundLanguageArguments 验证必填字段、包内 URL 和文件匹配列表。
func TestBackgroundLanguageArguments(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	directory := extensionDir(t, "typescript", "")
	writeModes(t, directory, "")
	name, err := loader.Add(t.Context(), directory, Development)

	if err != nil {
		t.Fatal(err)
	}
	for _, override := range []string{
		"id: undefined", "id: 1", `id: " "`, "name: undefined", "name: false", `name: ""`, "src: undefined",
		`src: "./languages/javascript.json"`, `src: "textend://other/languages/javascript.json"`,
		`src: "textend://typescript/%2e%2e/javascript.json"`,
		`files: "*.js"`, "files: null", `files: ["*.js", 1]`, "files: [null]", `files: [" "]`,
	} {
		writeFile(t, directory, "main.ts", languageImport+`
			const mode = { id: "javascript", name: "JavaScript", src: import.meta.resolve("./languages/javascript.json") }
			defineLanguage({ ...mode, `+override+` })
		`)

		if err := loader.Enable(t.Context(), name); err == nil || !strings.Contains(err.Error(), "defineLanguage requires") {
			t.Fatalf("%s: %v", override, err)
		}
	}
}

// TestBackgroundLateRegistration 入口执行结束后，后台回调不能再修改资源注册记录。
func TestBackgroundLateRegistration(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	directory := extensionDir(t, "late", "")
	writeFile(t, directory, "main.ts", `
		import { defineLocale, defineTheme, defineLanguage, defineLanguageServer } from "@textend/core"
		export function run(kind: string) {
			const src = import.meta.resolve("./resource.json")

			if (kind === "defineLocale") defineLocale({ id: "zh", src })
			else if (kind === "defineLanguage") defineLanguage({ id: "lua", name: "Lua", src })
			else if (kind === "defineLanguageServer") defineLanguageServer({ languages: ["lua"] })
			else defineTheme({ id: "night", name: "Night", appearance: "dark", src })
		}
	`)
	name := addSource(t, loader, directory, Development)
	state := loader.entries[name].state.(*background)
	runOnBackground(t, state, func(runtime *moejs.Runtime, hook moejs.Hook) error {
		for _, kind := range []string{"defineLocale", "defineTheme", "defineLanguage", "defineLanguageServer"} {
			_, err := runtime.Call(hook, moejs.String(kind))

			if err == nil || !strings.Contains(err.Error(), kind+" must run during activation") {
				return fmt.Errorf("%s after activation: %v", kind, err)
			}
		}
		return nil
	})
}

// TestBackgroundEntryInterrupt 在脚本进入死循环后从队列外中断指定包，后面的扩展仍可正常运行。
func TestBackgroundEntryInterrupt(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	directory := extensionDir(t, "busy", "")
	const name = "textend-extension-busy"
	writeModes(t, directory, localeImport+serverImport+registerJavaScript+registerLinter+`
		for (let first = true; ; first = false) {
			if (first) defineLocale({ id: "zh", src: import.meta.resolve("./locales/zh.json") })
		}
	`)
	started := make(chan struct{})
	var entryRoot *os.Root
	loader.run = func(ctx context.Context, root *os.Root, manifest Manifest, hooks registrations) (instance, error) {
		entryRoot = root
		hooks.locale = func(string, string) error {
			close(started)
			return nil
		}
		return runBackground(ctx, root, manifest, hooks)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)

	if _, err := loader.Add(ctx, directory, Development); err != nil {
		t.Fatal(err)
	}
	go func() { done <- loader.Enable(ctx, name) }()

	select {
	case <-started:
	case err := <-done:
		t.Fatalf("entry did not start: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("entry did not reach the loop")
	}

	if loader.Interrupt("textend-extension-other") || !loader.Interrupt(name) {
		cancel()
		<-done
		t.Fatal("interrupted the wrong package")
	}
	err := <-done

	if _, ok := errors.AsType[*moejs.InterruptedError](err); !ok || !errors.Is(err, context.Canceled) || loader.Interrupt(name) {
		t.Fatalf("interrupted entry: %v", err)
	}
	if _, err := entryRoot.Stat("main.ts"); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("entry kept its root open: %v", err)
	}
	if canceled := checkStatus(t, loader, name, Development, false, false); len(canceled.Languages()) != 0 || canceled.Server() != nil {
		t.Fatal("取消启用后仍有语言模式或服务器")
	}
	loader.run = runBackground
	addSource(t, loader, extensionDir(t, "other", ""), Development)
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

// 入口可在自身尚未生效时等待另一个扩展，恢复后仍可注册资源。
func TestBackgroundAwaitReady(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	store := extensionDir(t, "store", "")
	writeFile(t, store, "main.ts", `export async function read() { return 'ready'; }`)
	addSource(t, loader, store, Development)
	dir := extensionDir(t, "client", "")
	writeModes(t, dir, `
		import { useExtension } from '@textend/core';
		const self = useExtension();
		const store = useExtension('textend-extension-store');
		let count = 0;
		const event = await new Promise(resolve => store.onChange(value => {
			count++;
			resolve(value);
		}));
		if (self.active() || !store.active()) throw Error('invalid activation state');
		const { read } = await import('textend-extension-store');
		if (event !== await read()) throw Error('unexpected notification');
		export function run() { return count + ':' + self.active(); }
	`+registerJavaScript)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	name, err := loader.Add(ctx, dir, Development)

	if err != nil {
		t.Fatal(err)
	}
	if err := loader.Enable(ctx, name); err != nil {
		t.Fatal(err)
	}
	if len(checkStatus(t, loader, name, Development, true, false).Languages()) != 1 {
		t.Fatal("registration after await was lost")
	}
	checkContext(t, loader, name, "1:true")
}

func TestBackgroundAsyncFailure(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	dir := extensionDir(t, "client", "")
	writeModes(t, dir, registerJavaScript+`
		import { useExtension } from '@textend/core';
		useExtension('textend-extension-store').onChange(() => {});
		await new Promise(resolve => setTimeout(resolve, 1));
		throw Error('initialization failed');
	`)
	name, err := loader.Add(t.Context(), dir, Development)

	if err != nil {
		t.Fatal(err)
	}
	if err := loader.Enable(t.Context(), name); err == nil || !strings.Contains(err.Error(), "initialization failed") {
		t.Fatalf("unexpected error: %v", err)
	}
	status := checkStatus(t, loader, name, Development, false, true)

	if len(status.Languages()) != 0 || len(loader.contexts.views) != 0 {
		t.Fatal("failed entry kept registrations or subscriptions")
	}
	writeFile(t, dir, "main.ts", languageImport+`
		if (globalThis.started) throw Error('evaluated twice');
		globalThis.started = true;
		await new Promise(resolve => setTimeout(resolve, 1));
	`+registerJavaScript)

	if err := loader.Enable(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	checkStatus(t, loader, name, Development, true, false)
}
