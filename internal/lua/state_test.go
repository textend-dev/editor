package lua

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// extension 创建独立的扩展目录。未构建本机动态库时仍能运行纯 Go 测试。
func extension(t *testing.T, main string) string {
	t.Helper()

	if _, err := library.Path(); err != nil {
		if strings.Contains(err.Error(), "mygo native build") {
			t.Skip("run go tool mygo native build -target host ./internal/lua")
		}
		t.Fatal(err)
	}
	directory := t.TempDir()

	if err := os.Mkdir(filepath.Join(directory, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	writeSource(t, directory, "main.lua", main)
	return directory
}

// writeSource 直接写入源码，模拟开发目录内的修改。
func writeSource(t *testing.T, directory, name, source string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(directory, name), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
}

// openRoot 每次打开独立目录句柄，验证 Load 在失败和正常关闭后都释放句柄。
func openRoot(t *testing.T, directory string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(directory)

	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := root.Stat("."); !errors.Is(err, os.ErrClosed) {
			t.Errorf("root.Stat after close = %v, want os.ErrClosed", err)
		}
	})
	return root
}

// TestMissingEntry 验证缺少入口时不会尝试绑定解释器。
func TestMissingEntry(t *testing.T) {
	state, err := Load(t.Context(), openRoot(t, t.TempDir()))

	if state != nil || !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "main.lua") {
		t.Fatalf("Load = %v, %v", state, err)
	}
}

// TestIsolatedStates 验证 Lua 5.5 语法、同名模块、协程和重载后的缓存隔离。
func TestIsolatedStates(t *testing.T) {
	const main = `
assert(_VERSION == "Lua 5.5")
global marker, assert, coroutine, require
assert(marker == nil)
marker = "shared"
local value = coroutine.wrap(function() return require("src.util") end)()
assert(value == require("src.util"))
assert(value.label == "LABEL")
return { label = value.label }
`
	const module = `assert(marker == "shared") return { label = "LABEL" }`

	for _, label := range []string{"first", "second"} {
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			directory := extension(t, strings.ReplaceAll(main, "LABEL", label))
			writeSource(t, directory, "src/util.lua", strings.ReplaceAll(module, "LABEL", label))
			writeSource(t, directory, "src/unused.lua", "invalid Lua")
			state, err := Load(t.Context(), openRoot(t, directory))

			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(state.Close)
			writeSource(t, directory, "src/util.lua", "return {label='reloaded'}")
			writeSource(t, directory, "main.lua", strings.ReplaceAll(main, "LABEL", "reloaded"))
			reloaded, err := Load(t.Context(), openRoot(t, directory))

			if err != nil {
				t.Fatal(err)
			}
			reloaded.Close()
			reloaded.Close()
		})
	}
}

// TestLoadErrors 验证失败只影响当前加载，保留错误位置且可以立即重试。
func TestLoadErrors(t *testing.T) {
	directory := extension(t, "")
	writeSource(t, directory, "src/broken.lua", "local =")

	for _, testCase := range []struct{ source, message string }{
		{"local =", "main.lua:1:"},
		{"\nerror('boom')", "main.lua:2: boom"},
		{"require('src.broken')", "src/broken.lua:1:"},
		{"require('src.unknown')", "src.unknown"},
		{"error({})", "non-string Lua error"},
		{"return 42", "table"},
		{"\x1bLua", "binary"},
	} {
		writeSource(t, directory, "main.lua", testCase.source)
		state, err := Load(t.Context(), openRoot(t, directory))

		if state != nil || err == nil || !strings.Contains(err.Error(), testCase.message) {
			t.Fatalf("Load(%q) = %v, %v", testCase.source, state, err)
		}
	}
	writeSource(t, directory, "main.lua", "")
	state, err := Load(t.Context(), openRoot(t, directory))

	if err != nil {
		t.Fatal(err)
	}
	state.Close()
}

// TestModuleScope 确认扩展无法通过系统路径、原生模块或相对路径加载外部脚本。
func TestModuleScope(t *testing.T) {
	directory := extension(t, `
assert(io == nil and os == nil and debug == nil and loadfile == nil and dofile == nil)
assert(package.loadlib == nil and package.searchpath == nil)
assert(not pcall(require, "outside"))
assert(not pcall(require, "src../outside"))
assert(not pcall(require, "src.escaped"))
`)
	outside := filepath.Join(t.TempDir(), "outside.lua")
	writeSource(t, filepath.Dir(outside), "outside.lua", "return true")
	t.Setenv("LUA_PATH_5_5", outside)

	if err := os.Symlink(outside, filepath.Join(directory, "src/escaped.lua")); err != nil {
		t.Log(err)
	}
	state, err := Load(t.Context(), openRoot(t, directory))

	if err != nil {
		t.Fatal(err)
	}
	state.Close()
}

// TestCancellation 覆盖普通循环、捕获异常的循环和协程中的循环。
func TestCancellation(t *testing.T) {
	for _, script := range []string{
		"while true do end",
		"while true do pcall(function() while true do end end) end",
		"coroutine.wrap(function() while true do end end)()",
	} {
		directory := extension(t, script)
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		state, err := Load(ctx, openRoot(t, directory))
		cancel()

		if state != nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Load(%q) = %v, %v", script, state, err)
		}
	}
}
