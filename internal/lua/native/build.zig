const std = @import("std");

// MyGo 传入应用的目标平台。只编译 Lua 核心和扩展实际使用的标准库。
pub fn build(b: *std.Build) void {
    const target = b.standardTargetOptions(.{});
    const module = b.createModule(.{
        .target = target,
        .optimize = b.standardOptimizeOption(.{}),
        .link_libc = true,
    });
    const source = b.dependency("lua", .{}).path("src");
    const flags = &.{ "-std=gnu11", "-fvisibility=hidden" };
    module.addIncludePath(source);
    module.addCSourceFiles(.{
        .root = source,
        .files = &.{
            "lapi.c",     "lcode.c",   "lctype.c",  "ldebug.c",   "ldo.c",      "ldump.c",
            "lfunc.c",    "lgc.c",     "llex.c",    "lmem.c",     "lobject.c",  "lopcodes.c",
            "lparser.c",  "lstate.c",  "lstring.c", "ltable.c",   "ltm.c",      "lundump.c",
            "lvm.c",      "lzio.c",    "lauxlib.c", "lbaselib.c", "lcorolib.c", "loadlib.c",
            "lmathlib.c", "lstrlib.c", "ltablib.c", "lutf8lib.c",
        },
        .flags = flags,
    });
    module.addCSourceFile(.{ .file = b.path("bridge.c"), .flags = flags });

    if (target.result.os.tag != .windows) {
        module.addCMacro("LUA_USE_POSIX", "1");
        module.linkSystemLibrary("m", .{});
    }
    const library = b.addLibrary(.{ .name = "textendlua", .linkage = .dynamic, .root_module = module });

    // Intel Mac 签名时会追加 16 字节的 LC_CODE_SIGNATURE，需在首个代码段前为它留出空间。
    if (target.result.os.tag == .macos and target.result.cpu.arch == .x86_64) {
        library.headerpad_size = 16;
    }
    b.installArtifact(library);
}
