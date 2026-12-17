// Package lua 通过 MyGo FFI 运行 Textend 扩展，每个实例独占一个 Lua State。
package lua

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo/ffi"
)

//go:embed mygo-plugin.json
var manifest []byte

// MyGo 只在首次 Bind 时打开库，多次绑定同一张函数表复用首次结果。
var library = ffi.New("textendlua", manifest)
var native struct {
	TextendNew     func(loader uintptr) uintptr
	TextendRun     func(instance uintptr, source []byte, size uintptr) int32
	TextendCompile func(thread uintptr, name string, source []byte, size uintptr) int32
	TextendError   func(instance uintptr) string
	TextendCancel  func(instance uintptr)
	TextendClose   func(instance uintptr)
}

// purego 的回调地址无法释放，同一进程只分配一个，按原生实例查找扩展根目录。
var moduleLoader = sync.OnceValue(func() uintptr { return purego.NewCallback(loadModule) })
var roots sync.Map // 以 Lua 实例地址为键，保存对应的扩展根目录句柄。

// State 持有一个已执行入口的扩展，停用或替换后由宿主关闭。
type State struct {
	instance uintptr
	root     *os.Root
}

// Load 接管已打开的扩展目录并执行 main.lua。失败时立即关闭目录，成功后由 State.Close 释放。
func Load(ctx context.Context, root *os.Root) (*State, error) {
	state := &State{root: root}

	if err := state.start(ctx); err != nil {
		state.Close()
		return nil, err
	}
	return state, nil
}

// start 仅在有入口脚本时加载动态库，等待取消回调退出后才能关闭实例。
func (state *State) start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	source, err := state.root.ReadFile("main.lua")

	if err != nil {
		return fmt.Errorf("read main.lua: %w", err)
	}
	if err := library.Bind(&native); err != nil {
		return fmt.Errorf("bind Lua: %w", err)
	}
	state.instance = native.TextendNew(moduleLoader())

	if state.instance == 0 {
		return errors.New("could not allocate Lua state")
	}
	roots.Store(state.instance, state.root)

	cancelled := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		native.TextendCancel(state.instance)
		close(cancelled)
	})
	status := native.TextendRun(state.instance, source, uintptr(len(source)))

	if !stop() {
		<-cancelled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if status != 0 {
		return errors.New(native.TextendError(state.instance))
	}
	return nil
}

// loadModule 按需编译 src 下的私有模块。Lua 在回调返回后处理栈顶的函数或语法错误。
func loadModule(instance, thread uintptr, name unsafe.Pointer) uintptr {
	module := ffi.GoString(name)

	if !strings.HasPrefix(module, "src.") || strings.ContainsAny(module, "/\\:") {
		return 0
	}
	path := strings.ReplaceAll(module, ".", "/") + ".lua"

	if !fs.ValidPath(path) {
		return 0
	}
	root, hasRoot := roots.Load(instance)

	if !hasRoot {
		return 0
	}
	source, err := root.(*os.Root).ReadFile(path)

	if err != nil {
		return 0
	}
	native.TextendCompile(thread, "@"+path, source, uintptr(len(source)))
	return 1
}

// Close 释放该实例的 Lua State 和目录句柄。进程内其他实例继续使用共享动态库。
func (state *State) Close() {
	if state.instance != 0 {
		roots.Delete(state.instance)
		native.TextendClose(state.instance)
		state.instance = 0
	}
	if state.root != nil {
		state.root.Close()
		state.root = nil
	}
}
