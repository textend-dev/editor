package extension

import (
	"errors"
	"reflect"
	"sync"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
	"github.com/textend-dev/editor/internal/settings"
)

// contexts 在主线程、加载器和各个事件循环之间传递已提交的值。
// 空键对应应用，其他键为完整包名。锁内只投递任务，不执行脚本。
type contexts struct {
	mu      sync.Mutex
	sources map[string]contextSource
	views   map[*background]map[string]*contextView
}

type contextSource struct {
	settings any
	enabled  bool
	instance instance
	imports  map[*background]moejs.Value
}

// contextView 的 JS 对象、设置快照和回调只在订阅方的 Runtime 中使用。
type contextView struct {
	object           moejs.Value
	settings         moejs.Value
	enabled          bool
	active           bool
	onSettingsChange []moejs.Value
	onChange         []moejs.Value
}

// SetAppSettings 接收应用已提交的配置。只在设置服务确认变化后调用。
func (loader *Loader) SetAppSettings(current settings.Config) {
	loader.contexts.setSettings("", current)
}

// SetExtensionSettings 共享当前版本的设置。交付后的 map 和嵌套切片必须保持只读。
func (loader *Loader) SetExtensionSettings(name string, values map[string]any) {
	if values == nil {
		loader.contexts.setSettings(name, nil)
		return
	}
	loader.contexts.setSettings(name, values)
}

func (c *contexts) setSettings(name string, values any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	next := c.sources[name]
	next.settings = values
	c.update(name, next)
}

// publish 在启用选择写盘或重载完成后一次发布结果。替换实例时不发送中间的停用事件。
func (c *contexts) publish(name string, current *entry) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if current == nil {
		c.update(name, contextSource{})
		return
	}
	next := c.sources[name]
	next.enabled, next.instance = current.IsEnabled, current.state
	c.update(name, next)
}

func (c *contexts) update(name string, next contextSource) {
	before := c.sources[name]
	settingsChanged := !reflect.DeepEqual(before.settings, next.settings)
	instanceChanged := before.instance != next.instance

	if !settingsChanged && !instanceChanged && before.enabled == next.enabled {
		return
	}
	if instanceChanged {
		next.imports = nil
	}
	if !next.enabled && next.settings == nil {
		delete(c.sources, name)
	} else {
		c.sources[name] = next
	}
	enabled, active, values := next.enabled, next.instance != nil, next.settings

	for state, views := range c.views {
		view := views[name]

		if view == nil {
			continue
		}
		eventloop.Post(state.loop, func(runtime *moejs.Runtime) error {
			view.enabled, view.active = enabled, active
			var err error

			if settingsChanged {
				current, convertErr := snapshot(runtime, values)

				if convertErr != nil {
					return convertErr
				}
				previous := view.settings
				view.settings = current
				err = notify(runtime, view.onSettingsChange, current, previous)
			}
			if instanceChanged {
				event := "unavailable"

				if active {
					event = "ready"
				}
				err = errors.Join(err, notify(runtime, view.onChange, moejs.String(event)))
			}
			return err
		})
	}
}

func snapshot(runtime *moejs.Runtime, value any) (moejs.Value, error) {
	if value == nil {
		return moejs.Undefined(), nil
	}
	return runtime.FromGo(value)
}

func notify(runtime *moejs.Runtime, listeners []moejs.Value, args ...moejs.Value) error {
	var result error

	for _, listener := range listeners {
		if _, err := runtime.CallFunction(listener, moejs.Undefined(), args...); err != nil {
			result = errors.Join(result, err)
		}
	}
	return result
}

func (state *background) bindContexts(runtime *moejs.Runtime, realm *moejs.Realm, meta *moejs.Object, own string) error {
	app := runtime.Function("app", 0, func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
		return state.context(runtime, "", own)
	})
	extension := runtime.Function("extension", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		name := own

		if len(args) > 0 && !args[0].IsUndefined() {
			if !args[0].IsString() || !validPackageName(args[0].String()) {
				return moejs.Undefined(), errors.New("useExtension requires a full extension package name")
			}
			name = args[0].String()
		}
		return state.context(runtime, name, own)
	})

	if err := meta.SetProp(realm, realm.KeyFromGoString("app"), app); err != nil {
		return err
	}
	return meta.SetProp(realm, realm.KeyFromGoString("extension"), extension)
}

// context 读取初值和登记订阅在同一把锁内完成，后续变化排入自己的事件循环。
func (state *background) context(runtime *moejs.Runtime, name, own string) (moejs.Value, error) {
	c := state.contexts
	c.mu.Lock()
	views := c.views[state]

	if views == nil {
		views = make(map[string]*contextView)
		c.views[state] = views
	}
	if view := views[name]; view != nil {
		c.mu.Unlock()
		return view.object, nil
	}
	src := c.sources[name]
	view := &contextView{enabled: src.enabled, active: src.instance != nil}

	if name == own {
		// 重载期间公开状态仍指向旧实例，新入口只看到自己的状态。
		view.enabled, view.active = true, src.instance == state
	}
	views[name] = view
	c.mu.Unlock()
	initial, err := snapshot(runtime, src.settings)

	if err != nil {
		return moejs.Undefined(), err
	}
	view.settings = initial
	methods := map[string]any{
		"settings": runtime.Function("settings", 0, func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			return view.settings, nil
		}),
		"onSettingsChange": runtime.Function("onSettingsChange", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			if len(args) == 0 {
				return moejs.Undefined(), moejs.ErrNotCallable
			}
			view.onSettingsChange = append(view.onSettingsChange, args[0])
			return moejs.Undefined(), nil
		}),
	}

	if name != "" {
		methods["enabled"] = runtime.Function("enabled", 0, func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			return moejs.Bool(view.enabled), nil
		})
		methods["active"] = runtime.Function("active", 0, func(_ *moejs.Realm, _ moejs.Value, _ []moejs.Value) (moejs.Value, error) {
			return moejs.Bool(view.active), nil
		})
		methods["onChange"] = runtime.Function("onChange", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			if len(args) == 0 {
				return moejs.Undefined(), moejs.ErrNotCallable
			}
			fn := args[0]
			// 首次检查与后续通知在同一事件循环中排队，入口等待时也能收到 ready。
			eventloop.Post(state.loop, func(runtime *moejs.Runtime) error {
				view.onChange = append(view.onChange, fn)

				if view.active {
					_, err := runtime.CallFunction(fn, moejs.Undefined(), moejs.String("ready"))
					return err
				}
				return nil
			})
			return moejs.Undefined(), nil
		})
	}
	view.object, err = runtime.FromGo(methods)
	return view.object, err
}
