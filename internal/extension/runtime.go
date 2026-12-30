package extension

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
	"github.com/textend-dev/editor/internal/language"
	"github.com/textend-dev/editor/internal/theme"
	"github.com/textend-dev/editor/packages/core"
)

// registrations 只在后台入口执行期间接收本次启用的资源。
type registrations struct {
	contexts  *contexts
	locale    func(string, string) error
	theme     func(theme.Definition) error
	language  func(id, name, source string, files []string) error
	server    func(*language.Server) error
	configure func(*language.Server, map[string]any)
}

// background 独占一个脚本环境。定时回调中的动态导入仍使用加载时打开的包目录。
type background struct {
	contexts *contexts
	life     context.Context
	entry    *moejs.Module
	root     *os.Root
	loop     *eventloop.Loop
	cancel   context.CancelFunc
}

// runBackground 只在启动期间接受启用或重载任务的取消信号。
func runBackground(ctx context.Context, root *os.Root, manifest Manifest, hooks registrations) (instance, error) {
	if err := ctx.Err(); err != nil {
		root.Close()
		return nil, err
	}
	lifetime, cancel := context.WithCancel(context.Background())
	state := &background{root: root, life: lifetime, cancel: cancel, contexts: hooks.contexts}
	stop := context.AfterFunc(ctx, cancel)
	err := state.load(manifest, hooks)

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

// 只在入口存在未完成的顶层 await 时订阅同一模块的求值结果。
var entryImport, entryImportErr = moejs.CompileScript("activation.js", "import('entry')")

func (state *background) load(manifest Manifest, hooks registrations) error {
	modules := make(map[string]*moejs.Module)
	compile := func(name string) (*moejs.Module, error) {
		if module := modules[name]; module != nil {
			return module, nil
		}
		source := core.Source

		if name != core.Name {
			data, err := state.root.ReadFile(name)

			if err != nil {
				return nil, err
			}
			source = string(data)
		}
		module, err := moejs.CompileWith(name, source, moejs.CompileOptions{TypeScript: true, Context: state.life})

		if err != nil {
			return nil, err
		}
		// 动态载入的包内模块也可能静态导入其他扩展。
		if slices.ContainsFunc(module.Requests(), validPackageName) {
			return nil, fmt.Errorf("%s: use import() to load another extension", name)
		}
		modules[name] = module
		return module, nil
	}
	resolve := func(from moejs.Referrer, specifier string) (*moejs.Module, error) {
		if specifier == core.Name {
			return compile(core.Name)
		}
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
	state.entry, err = moejs.Link(entry, resolve)

	if err != nil {
		return err
	}
	// 资源 URL 只标识当前扩展内的文件，解析时不读盘，也不暴露本地目录。
	prefix := "textend://" + manifest.ID + "/"
	var runtime *moejs.Runtime
	importer := &moejs.Importer{Resolve: func(from moejs.Referrer, specifier string) (*moejs.Module, error) {
		if from == entryImport {
			return state.entry, nil
		}
		if validPackageName(specifier) {
			return state.proxy(modules, specifier)
		}
		return resolve(from, specifier)
	}, Meta: func(realm *moejs.Realm, module *moejs.Module, meta *moejs.Object) error {
		if name, ok := strings.CutPrefix(module.Name(), "extension:"); ok {
			read := runtime.Function("read", 0, func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
				return state.importValues(name)
			})
			return meta.SetProp(realm, realm.KeyFromGoString("read"), read)
		}
		if module == modules[core.Name] {
			if err := state.bindContexts(runtime, realm, meta, manifest.PackageName); err != nil {
				return err
			}
			return hooks.bind(runtime, realm, meta, prefix)
		}
		resolvePath := runtime.Function("resolve", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			if len(args) == 0 || !args[0].IsString() {
				return moejs.Undefined(), errors.New("import.meta.resolve requires a string")
			}
			name := packagePath(module.Name(), args[0].String())

			if name == "" {
				return moejs.Undefined(), fmt.Errorf("invalid extension resource path %q", args[0].String())
			}
			resource := url.URL{Path: name}
			return moejs.String(prefix + resource.EscapedPath()), nil
		})
		return meta.SetProp(realm, realm.KeyFromGoString("resolve"), resolvePath)
	}}
	runtime = moejs.NewRuntime(moejs.Options{Importer: importer})
	state.loop, err = eventloop.New(runtime, eventloop.Options{
		OnIdle:  runtime.Realm().ReleaseScratch,
		OnError: func(err error) { log.Printf("textend: %s: %v", manifest.PackageName, err) },
	})

	if err != nil {
		return err
	}
	stop := context.AfterFunc(state.life, func() { state.loop.Interrupt(state.life.Err()) })
	defer stop()
	var result error
	err = state.loop.Run(func(runtime *moejs.Runtime) error {
		if err := runtime.Load(state.entry); !errors.Is(err, moejs.ErrModulePending) {
			state.loop.StopNoWait()
			return err
		}
		if entryImportErr != nil {
			return entryImportErr
		}
		promise, err := runtime.RunScript(entryImport)

		if err != nil {
			return err
		}
		// 等待 Promise 本身不会保持循环存活，例如入口正在等另一个扩展。
		release := state.loop.Hold()
		return observePromise(runtime, promise, func(_ moejs.Value, err error) {
			result = err
			hooks = registrations{}
			release(nil)
			state.loop.StopNoWait()
		})
	})
	// 事件循环只保留空的注册入口，释放对加载器和本次注册结果的引用。
	hooks = registrations{}

	if err != nil {
		return err
	}
	return result
}

// bind 只向 @textend/core 的 import.meta 提供宿主注册函数。
func (hooks *registrations) bind(runtime *moejs.Runtime, realm *moejs.Realm, meta *moejs.Object, prefix string) error {
	resourcePath := func(src string) string {
		raw, ok := strings.CutPrefix(src, prefix)

		if !ok {
			return ""
		}
		return packagePath("", raw)
	}
	registerLocale := runtime.Function("registerLocale", 2, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		if hooks.locale == nil {
			return moejs.Undefined(), errors.New("defineLocale must run during activation")
		}
		if len(args) < 2 || !args[0].IsString() || !args[1].IsString() {
			return moejs.Undefined(), errors.New("defineLocale requires id and src to be strings")
		}
		name := resourcePath(args[1].String())

		if name == "" {
			return moejs.Undefined(), errors.New("defineLocale requires src to be a URL inside this extension")
		}
		return moejs.Undefined(), hooks.locale(args[0].String(), name)
	})
	registerTheme := runtime.Function("registerTheme", 4, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		if hooks.theme == nil {
			return moejs.Undefined(), errors.New("defineTheme must run during activation")
		}
		if len(args) < 4 || !args[0].IsString() || !args[1].IsString() || !args[2].IsString() || !args[3].IsString() {
			return moejs.Undefined(), errors.New("defineTheme requires id, name, appearance and src to be strings")
		}
		source := resourcePath(args[3].String())

		if source == "" {
			return moejs.Undefined(), errors.New("defineTheme requires src to be a URL inside this extension")
		}
		return moejs.Undefined(), hooks.theme(theme.Definition{
			ID:         args[0].String(),
			Name:       args[1].String(),
			Appearance: args[2].String(),
			Path:       source,
		})
	})
	registerLanguage := runtime.Function("registerLanguage", 3, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		if hooks.language == nil {
			return moejs.Undefined(), errors.New("defineLanguage must run during activation")
		}
		if len(args) < 3 || !args[0].IsString() || !args[1].IsString() || !args[2].IsString() {
			return moejs.Undefined(), errors.New("defineLanguage requires id, name and src to be strings")
		}
		id, name := args[0].String(), args[1].String()

		if strings.TrimSpace(id) == "" || strings.TrimSpace(name) == "" {
			return moejs.Undefined(), errors.New("defineLanguage requires a non-empty id and name")
		}
		source := resourcePath(args[2].String())

		if source == "" {
			return moejs.Undefined(), errors.New("defineLanguage requires src to be a URL inside this extension")
		}
		var files []string

		for _, pattern := range args[3:] {
			if !pattern.IsString() || strings.TrimSpace(pattern.String()) == "" {
				return moejs.Undefined(), errors.New("defineLanguage requires files to contain non-empty strings")
			}
			files = append(files, pattern.String())
		}
		return moejs.Undefined(), hooks.language(id, name, source, files)
	})
	registerLanguageServer := runtime.Function("registerLanguageServer", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		if hooks.server == nil {
			return moejs.Undefined(), errors.New("defineLanguageServer must run during activation")
		}
		var server language.Server

		if err := runtime.Unmarshal(args[0], &server); err != nil {
			return moejs.Undefined(), fmt.Errorf("defineLanguageServer: %w", err)
		}
		if err := hooks.server(&server); err != nil {
			return moejs.Undefined(), err
		}
		// 入口结束后注册函数会释放，配置方法只保留本次注册和投递函数。
		configure := hooks.configure
		return runtime.FromGo(map[string]any{
			"setConfig": runtime.Function("setConfig", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
				var settings map[string]any

				if err := runtime.Unmarshal(moejs.Arg(args, 0), &settings); err != nil {
					return moejs.Undefined(), fmt.Errorf("setConfig: %w", err)
				}
				if settings == nil {
					return moejs.Undefined(), errors.New("setConfig requires a configuration object")
				}
				if configure != nil {
					configure(&server, settings)
				}
				return moejs.Undefined(), nil
			}),
			"resetConfig": runtime.Function("resetConfig", 0, func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
				if configure != nil {
					configure(&server, nil)
				}
				return moejs.Undefined(), nil
			}),
		})
	})

	if err := meta.SetProp(realm, realm.KeyFromGoString("registerLocale"), registerLocale); err != nil {
		return err
	}
	if err := meta.SetProp(realm, realm.KeyFromGoString("registerTheme"), registerTheme); err != nil {
		return err
	}
	if err := meta.SetProp(realm, realm.KeyFromGoString("registerLanguage"), registerLanguage); err != nil {
		return err
	}
	return meta.SetProp(realm, realm.KeyFromGoString("registerLanguageServer"), registerLanguageServer)
}

// Close 从循环外中断正在执行的脚本，等待回调结束后再关闭目录。
func (state *background) Close() {
	state.cancel()

	if state.loop != nil {
		state.loop.Terminate()
	}
	state.contexts.mu.Lock()
	delete(state.contexts.views, state)

	for _, src := range state.contexts.sources {
		delete(src.imports, state)
	}
	state.contexts.mu.Unlock()
	state.root.Close()
}
