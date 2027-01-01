<div align="center">
  <img src="./resources/AppIcon.icon/Assets/Textend.png" width="96" height="96" alt="Textend 应用图标">

# Textend

  <p><a href="./README.md">English</a> | 中文</p>
  <p>一款轻量级的跨平台文本编辑器。</p>
</div>

## 介绍

Textend 使用原生 UI，不依赖 WebView。你可以通过安装扩展更换界面语言和主题，或添加自己需要的功能。

例如，语言模式（language mode）扩展提供语法高亮、括号匹配和自动缩进。语言服务（language service）扩展支持代码补全、诊断和「转到定义」。

你可以自行选择并安装语言服务器（language server）及其所需的环境，编辑器本身不依赖外部脚本，因此不强制绑定 Node.js 运行时。

## 下载与安装

[GitHub Releases][releases] 提供各版本的更新说明和安装包。下方按操作系统和处理器架构列出最新版的下载链接。

### Windows

- [x64 版][windows-amd64]
- [ARM64 版][windows-arm64]

### macOS

- [Apple 芯片版][macos-arm64]
- [Intel 芯片版][macos-amd64]

macOS 版采用临时签名（ad hoc），未经 Apple 公证。

如果 macOS 阻止 Textend 首次启动，请打开「系统设置」→「隐私与安全性」。在「安全性」一栏中点按「仍要打开」，再点按「打开」确认。详见 [Apple 操作说明](https://support.apple.com/zh-cn/102445)。

如果 Textend 位于 `/Applications` 目录，也可以在终端运行以下命令。

```sh
xattr -dr com.apple.quarantine /Applications/Textend.app
open /Applications/Textend.app
```

### Linux

Linux 版需要 GTK 4.14 或更高版本。

安装脚本会自动识别处理器架构，仅为当前用户安装 Textend。安装后，你可以在应用菜单和「打开方式」中找到 Textend。

```sh
curl -fsSL https://raw.githubusercontent.com/textend-dev/editor/master/scripts/install.sh | sh
```

你也可以直接下载 [x64 版][linux-amd64] 或 [ARM64 版][linux-arm64] 压缩包。解压后运行 `./textend` 即可，无需安装。

### 默认打开方式

安装 Textend 不会更改默认编辑器。要临时打开文件，可以将文件拖入 Textend 窗口，也可以在右键菜单中选择「打开方式」→「Textend」。

| 系统           | 将 Textend 设为 `.txt` 文件的默认编辑器                                                                  |
| -------------- | -------------------------------------------------------------------------------------------------------- |
| Windows        | 打开「设置」→「应用」→「默认应用」，搜索 `.txt`，选择 Textend。                                          |
| macOS          | 在访达中，选中一个 `.txt` 文件并按 `Cmd+I` 显示简介。在「打开方式」中，选择 Textend 并点按「全部更改」。 |
| Linux（GNOME） | 右键单击一个 `.txt` 文件并选择「属性」→「打开方式」。选中 Textend 并设为默认应用。                       |

## 快速上手

在 macOS 上，`Mod` 表示 `Cmd`。在 Windows 和 Linux 上，`Mod` 表示 `Ctrl`。

- `Mod+O` 打开文件。
- `Mod+S` 保存文件。
- `Mod+,` 打开「设置」标签页。
- `Mod+Shift+P` 打开命令面板。

在标签栏顶部输入文件名或路径，按回车切换到选中的标签页。也可以将搜索结果拖到编辑区边缘分屏，分屏后会保留搜索词。

打开「Tools」→「Extensions…」，选择「Marketplace」。找到要安装的扩展后，点击「Install」。

如需切换到中文界面，请先安装「中文」语言包。按 `Mod+,` 打开设置。在「Application」中找到「Display Language」，选择「中文」。

## 开发与构建

- [Go](https://go.dev/) 1.27.4 或更高版本
- [Bun](https://bun.com/) 1.4.4 或更高版本（仅构建时需要）
- [Xcode](https://developer.apple.com/xcode/) 26 或更高版本（仅用于在 macOS 上编译 Icon Composer 图标）

### 本地开发

```sh
go tool mygo dev
```

### 构建

```sh
bun scripts/build.ts
```

脚本默认构建当前平台的应用，输出目录为 `build/<os>-<arch>/`。

你也可以指定目标平台。以下命令构建 Windows x64 版。

```sh
bun scripts/build.ts windows/amd64
```

生成 `.dmg` 文件需要 macOS。在 macOS 或 Linux 上构建 Windows 安装程序时，需要 [NSIS](https://nsis.sourceforge.io/)。

## 路线图

- [x] 标签栏
  - [x] 标签页右键菜单
  - [x] 标签页拖拽排序
  - [x] 标签页图标
  - [x] 标签页搜索
  - [x] 标签栏折叠、悬停展开与固定
  - [x] 拖拽调整侧栏宽度
  - [x] 嵌套分屏
  - [x] 文件状态标记
  - [x] 通过 macOS Dock 切换标签页
- [x] 编辑区
  - [x] 文件变更检测与重载
  - [ ] 文件对比
- [x] 菜单栏
  - [x] 最近文件
  - [x] 检查更新
- [x] 应用
  - [x] 内置主题切换
  - [x] 自定义主题
  - [x] 退出时保留会话（Hot Exit）
  - [ ] 同时运行多个应用实例
  - [x] 配置文件
  - [x] 应用和扩展设置
  - [ ] 自定义快捷键
  - [x] 应用图标
  - [x] 多语言
- [x] 命令面板
  - [x] `Tab` 补全
- [x] 状态栏
  - [x] 光标行列显示
  - [x] 编码切换
  - [x] 换行符切换
  - [x] 混合换行符标识
  - [x] 缩进显示
  - [x] 语言模式切换
- [x] 扩展系统
  - [x] 扩展市场
  - [x] 语法高亮
  - [x] 语言服务器协议（LSP）
  - [ ] Helix 和 Vim 编辑模式
  - [ ] 小地图
  - [ ] 文件树

[releases]: https://github.com/textend-dev/editor/releases
[windows-amd64]: https://github.com/textend-dev/editor/releases/latest/download/textend-windows-amd64.exe
[windows-arm64]: https://github.com/textend-dev/editor/releases/latest/download/textend-windows-arm64.exe
[macos-arm64]: https://github.com/textend-dev/editor/releases/latest/download/textend-macos-arm64.dmg
[macos-amd64]: https://github.com/textend-dev/editor/releases/latest/download/textend-macos-amd64.dmg
[linux-amd64]: https://github.com/textend-dev/editor/releases/latest/download/textend-linux-amd64.tar.gz
[linux-arm64]: https://github.com/textend-dev/editor/releases/latest/download/textend-linux-arm64.tar.gz
