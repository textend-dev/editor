package extension

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/MoeForge/moejs"
)

var strictJSON = moejs.JSONOptions{Strict: true}

// provider 只读取已提交的实例。替换期间保留原订阅状态，但不再接收发给旧实例的调用。
func (state *background) provider(name string) *background {
	c := state.contexts
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sources[name].provider()
}

func (src contextSource) provider() *background {
	target, _ := src.instance.(*background)

	if target != nil && target.life.Err() != nil {
		return nil
	}
	return target
}

// 每个包只编译一个代理。动态导入按 Promise 解析规则调用命名空间的 then。
func (state *background) proxy(modules map[string]*moejs.Module, name string) (*moejs.Module, error) {
	if state.provider(name) == nil {
		return nil, fmt.Errorf("extension %q is unavailable", name)
	}
	key := "extension:" + name

	if module := modules[key]; module != nil {
		return module, nil
	}
	module, err := moejs.Compile(key, "export function then(resolve) { resolve(import.meta.read()) }")

	if err != nil {
		return nil, err
	}
	modules[key] = module
	return module, nil
}

// 同一调用方并发导入同一实例时共用一个 Promise。
func (state *background) importValues(name string) (moejs.Value, error) {
	c := state.contexts
	c.mu.Lock()
	src := c.sources[name]
	target := src.provider()

	if target == nil {
		c.mu.Unlock()
		return moejs.Undefined(), fmt.Errorf("extension %q is unavailable", name)
	}
	if promise, ok := src.imports[state]; ok {
		c.mu.Unlock()
		return promise, nil
	}
	if src.imports == nil {
		src.imports = make(map[*background]moejs.Value)
		c.sources[name] = src
	}
	promise, settle := state.newPromise()
	imports := src.imports
	imports[state] = promise
	c.mu.Unlock()

	names := slices.DeleteFunc(target.entry.Exports(), func(key string) bool { return key == "default" })
	state.request(target, name, func(read response) {
		settle(func(caller *background) (moejs.Value, error) {
			values, err := read(caller)

			if err != nil {
				c.mu.Lock()
				delete(imports, caller)
				c.mu.Unlock()
			}
			return values, err
		})
	}, func(runtime *moejs.Runtime, reply func(response)) error {
		data := make([][]byte, len(names))

		for i, key := range names {
			value, ok := runtime.Export(key)

			if !ok {
				return fmt.Errorf("missing export %q", key)
			}
			if value.IsObject() && value.AsObject().IsCallable() {
				continue
			}
			raw, err := runtime.AppendJSONWith(nil, value, strictJSON)

			if err != nil {
				return fmt.Errorf("export %q: %w", key, err)
			}
			data[i] = raw
		}
		reply(func(caller *background) (moejs.Value, error) {
			return caller.namespace(name, names, data)
		})
		return nil
	})
	return promise, nil
}

// 导出名只读，嵌套的 JSON 值仍归调用方独立使用。
func (state *background) namespace(name string, names []string, data [][]byte) (moejs.Value, error) {
	runtime := state.loop.Runtime()
	realm := runtime.Realm()
	exports := realm.NewObjectWithProto(nil)

	for i, key := range names {
		var value moejs.Value

		if data[i] == nil {
			value = runtime.Function(key, 0, state.remoteFunction(name, key))
		} else {
			var err error
			value, err = runtime.ParseJSON(data[i])

			if err != nil {
				return moejs.Undefined(), err
			}
		}

		if err := exports.CreateDataPropertyOrThrow(realm, realm.KeyFromGoString(key), value); err != nil {
			return moejs.Undefined(), err
		}
	}
	exports.Freeze(realm)
	return runtime.FromGo(exports)
}

func (state *background) remoteFunction(name, key string) moejs.NativeFunc {
	return func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		promise, settle := state.newPromise()
		data := make([][]byte, len(args))

		for i, arg := range args {
			raw, err := state.loop.Runtime().AppendJSONWith(nil, arg, strictJSON)

			if err != nil {
				settle(reject(err))
				return promise, nil
			}
			data[i] = raw
		}
		state.request(state.provider(name), name, settle, func(runtime *moejs.Runtime, reply func(response)) error {
			return callExport(runtime, key, data, reply)
		})
		return promise, nil
	}
}

func callExport(runtime *moejs.Runtime, key string, data [][]byte, reply func(response)) error {
	fn, ok := runtime.Export(key)

	if !ok {
		return fmt.Errorf("missing export %q", key)
	}
	params := make([]moejs.Value, len(data))

	for i, raw := range data {
		value, err := runtime.ParseJSON(raw)

		if err != nil {
			return err
		}
		params[i] = value
	}
	result, err := runtime.CallFunction(fn, moejs.Undefined(), params...)

	if err != nil {
		return err
	}
	return observePromise(runtime, result, func(value moejs.Value, err error) {
		if err != nil {
			reply(reject(err))
			return
		}
		if value.IsUndefined() {
			reply(nil)
			return
		}
		raw, err := runtime.AppendJSONWith(nil, value, strictJSON)

		if err != nil {
			reply(reject(err))
			return
		}
		reply(func(caller *background) (moejs.Value, error) {
			return caller.loop.Runtime().ParseJSON(raw)
		})
	})
}

type response func(*background) (moejs.Value, error)

// 仅在调用方的循环里绑定实例，提供方排队中的任务不持有调用方。
func (state *background) newPromise() (moejs.Value, func(response)) {
	promise, settle := state.loop.NewPromise()
	return promise, func(read response) {
		settle(func(*moejs.Runtime) (moejs.Value, error) {
			return read(state)
		})
	}
}

// 异常可能持有提供方的 JS 对象，只将错误信息交给调用方。
func reject(err error) response {
	message := errors.New(err.Error())
	return func(*background) (moejs.Value, error) {
		return moejs.Undefined(), message
	}
}

// request 将本次调用固定到当前实例，双方都不等待另一个事件循环。
func (state *background) request(target *background, name string, settle func(response), run func(*moejs.Runtime, func(response)) error) {
	unavailable := func(*background) (moejs.Value, error) {
		return moejs.Undefined(), fmt.Errorf("extension %q is unavailable", name)
	}

	if target == nil {
		settle(unavailable)
		return
	}
	caller, provider := state.life, target.life
	// settle 投递的任务在调用方再次进入事件循环时执行，此时取消监听已经登记。
	var detach func() bool
	deliver := func(read response) {
		settle(func(state *background) (moejs.Value, error) {
			detach()

			if provider.Err() != nil {
				return unavailable(state)
			}
			if read == nil {
				return moejs.Undefined(), nil
			}
			return read(state)
		})
	}
	stop := context.AfterFunc(provider, func() { deliver(nil) })
	// 提供方可能一直不返回。调用方退出时断开 Promise 对其运行时的引用。
	detach = context.AfterFunc(caller, func() {
		if stop() {
			settle = nil
		}
	})
	reply := func(read response) {
		if stop() {
			deliver(read)
		}
	}
	target.loop.RunOnLoop(func(runtime *moejs.Runtime) {
		if caller.Err() != nil {
			return
		}
		if err := run(runtime, reply); err != nil {
			reply(reject(err))
		}
	})
}

// observePromise 在 Promise 所属的事件循环中接收结果。
func observePromise(runtime *moejs.Runtime, promise moejs.Value, done func(moejs.Value, error)) error {
	if _, _, ok := moejs.PromiseResult(promise); !ok {
		return errors.New("expected an asynchronous extension function")
	}
	then, err := runtime.Get(promise, "then")

	if err != nil {
		return err
	}
	resolve := runtime.Function("resolve", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		done(moejs.Arg(args, 0), nil)
		return moejs.Undefined(), nil
	})
	reject := runtime.Function("reject", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		done(moejs.Undefined(), &moejs.Exception{Value: moejs.Arg(args, 0)})
		return moejs.Undefined(), nil
	})
	_, err = runtime.CallFunction(then, promise, resolve, reject)
	return err
}
