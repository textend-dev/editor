#include <stdatomic.h>
#include <stdint.h>
#include <stdlib.h>
#include <lua.h>
#include <lauxlib.h>
#include <lualib.h>

#ifdef _WIN32
#define EXPORT __declspec(dllexport)
#else
#define EXPORT __attribute__((visibility("default")))
#endif

// 每个协程继承主线程的 extraspace，同一实例的模块和取消标记始终一致。
typedef struct Instance Instance;
typedef uintptr_t (*ModuleLoader)(Instance *, lua_State *, const char *);
struct Instance {
    lua_State *state;
    ModuleLoader load;
    atomic_bool cancelled;
};

// 取出当前线程所属的扩展实例。
static Instance *owner(lua_State *state) {
    return *(Instance **)lua_getextraspace(state);
}

// 取消后继续检查每条指令，避免脚本用 pcall 吞掉取消信号后继续循环。
static void check_cancel(lua_State *state, lua_Debug *event) {
    (void)event;

    if (atomic_load(&owner(state)->cancelled)) {
        lua_sethook(state, check_cancel, LUA_MASKCOUNT, 1);
        luaL_error(state, "execution cancelled");
    }
}

// luaL_loadbufferx 自行保护解析器，仅将函数或错误对象放在栈顶。
// Go 回调返回后，才允许 search_module 在外层受保护调用中抛错。
EXPORT int textend_compile(lua_State *state, const char *name, const char *source, size_t size) {
    return luaL_loadbufferx(state, source, size, name, "t");
}

// 让 Lua 自身的 require 维护 package.loaded，模块来源由宿主限定。
static int search_module(lua_State *state) {
    Instance *instance = owner(state);
    const char *name = luaL_checkstring(state, 1);

    if (!instance->load(instance, state, name)) {
        return luaL_error(state, "cannot load module '%s'", name);
    }
    if (!lua_isfunction(state, -1)) {
        return lua_error(state);
    }
    return 1;
}

// 初始化和入口执行都在 lua_pcall 内完成。扩展不使用系统 Lua 搜索路径或原生模块。
static int start(lua_State *state) {
    static const luaL_Reg libraries[] = {
        {LUA_GNAME, luaopen_base}, {LUA_LOADLIBNAME, luaopen_package},
        {LUA_COLIBNAME, luaopen_coroutine}, {LUA_MATHLIBNAME, luaopen_math},
        {LUA_STRLIBNAME, luaopen_string}, {LUA_TABLIBNAME, luaopen_table},
        {LUA_UTF8LIBNAME, luaopen_utf8}, {NULL, NULL}
    };
    lua_pushboolean(state, 1);
    lua_setfield(state, LUA_REGISTRYINDEX, "LUA_NOENV");

    for (const luaL_Reg *lib = libraries; lib->name; lib++) {
        luaL_requiref(state, lib->name, lib->func, 1);
        lua_pop(state, 1);
    }
    lua_pushnil(state);
    lua_setglobal(state, "dofile");
    lua_pushnil(state);
    lua_setglobal(state, "loadfile");
    lua_pushnil(state);
    lua_setglobal(state, "load");
    lua_getglobal(state, "package");
    const char *fields[] = {"loadlib", "searchpath", "path", "cpath", NULL};

    for (const char **field = fields; *field; field++) {
        lua_pushnil(state);
        lua_setfield(state, -2, *field);
    }
    lua_getfield(state, -1, "searchers");
    lua_pushcfunction(state, search_module);
    lua_rawseti(state, -2, 2);
    lua_pushnil(state);
    lua_rawseti(state, -2, 3);
    lua_pushnil(state);
    lua_rawseti(state, -2, 4);
    lua_pop(state, 2);

    lua_sethook(state, check_cancel, LUA_MASKCOUNT, 2000);

    if (textend_compile(state, "@main.lua", lua_touserdata(state, 1),
                        (size_t)lua_tointeger(state, 2)) != LUA_OK) {
        return lua_error(state);
    }
    lua_call(state, 0, 1);

    if (!lua_isnil(state, -1) && !lua_istable(state, -1)) {
        return luaL_error(state, "main.lua must return a table or nil");
    }
    return 1;
}

// 分配独立的 Lua State，尚未执行扩展源码。
EXPORT Instance *textend_new(ModuleLoader load) {
    Instance *instance = malloc(sizeof(*instance));

    if (!instance) return NULL;
    instance->state = luaL_newstate();

    if (!instance->state) {
        free(instance);
        return NULL;
    }
    instance->load = load;
    atomic_init(&instance->cancelled, 0);
    *(Instance **)lua_getextraspace(instance->state) = instance;
    return instance;
}

// 保留入口返回的公开表或 nil，失败时保留原始错误供 Go 读取。
EXPORT int textend_run(Instance *instance, const char *source, size_t size) {
    lua_State *state = instance->state;
    lua_pushcfunction(state, start);
    lua_pushlightuserdata(state, (void *)source);
    lua_pushinteger(state, (lua_Integer)size);
    return lua_pcall(state, 2, 1, 0);
}

// 返回栈上的字符串，避免在受保护调用之外触发 Lua 类型转换。
EXPORT const char *textend_error(Instance *instance) {
    lua_State *state = instance->state;
    return lua_type(state, -1) == LUA_TSTRING ? lua_tostring(state, -1) : "non-string Lua error";
}

// 取消线程只写原子标记，不能同时操作 Lua 栈。
EXPORT void textend_cancel(Instance *instance) {
    atomic_store(&instance->cancelled, 1);
}

// 执行和取消均已结束，释放实例拥有的全部原生资源。
EXPORT void textend_close(Instance *instance) {
    lua_close(instance->state);
    free(instance);
}
