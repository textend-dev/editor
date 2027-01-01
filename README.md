<div align="center">
  <img src="./resources/AppIcon.icon/Assets/Textend.png" width="96" height="96" alt="Textend app icon">

# Textend

  <p>English | <a href="./README.zh.md">中文</a></p>
  <p>A lightweight cross-platform text editor.</p>
</div>

## Introduction

Textend uses a native UI and doesn't rely on a WebView. You can install extensions to change the display language and theme or add the features you need.

For example, language mode extensions provide syntax highlighting, bracket matching, and automatic indentation. Language service extensions support code completion, diagnostics, and **Go to Definition**.

You can choose your own language server and install it along with its dependencies. The editor itself runs without external scripts and doesn't require Node.js.

## Download and installation

[GitHub Releases][releases] lists release notes and downloads for each version. The links below are for the latest version, grouped by operating system and processor architecture.

### Windows

- [x64][windows-amd64]
- [ARM64][windows-arm64]

### macOS

- [Apple silicon][macos-arm64]
- [Intel][macos-amd64]

The macOS build uses an ad hoc signature and has not been notarized by Apple.

If macOS blocks Textend on first launch, open **System Settings → Privacy & Security**. Under **Security**, click **Open Anyway**, then click **Open** to confirm. See [Apple’s instructions](https://support.apple.com/en-us/102445).

If Textend is in `/Applications`, you can also run these commands in Terminal.

```sh
xattr -dr com.apple.quarantine /Applications/Textend.app
open /Applications/Textend.app
```

### Linux

Textend requires GTK 4.14 or later on Linux.

The installer detects your processor architecture and installs Textend for the current user only. You can then find Textend in the applications menu and under **Open With**.

```sh
curl -fsSL https://raw.githubusercontent.com/textend-dev/editor/master/scripts/install.sh | sh
```

To run the app without installing it, download the [x64][linux-amd64] or [ARM64][linux-arm64] archive. After extracting it, run `./textend`.

### Default editor

Installing Textend leaves your default editor unchanged. To open a file just once, drag it into the Textend window or choose **Open With → Textend** from the context menu.

| System        | Set Textend as the default editor for `.txt` files                                                                                    |
| ------------- | ------------------------------------------------------------------------------------------------------------------------------------- |
| Windows       | Open **Settings → Apps → Default apps**, search for `.txt`, and select Textend.                                                       |
| macOS         | In Finder, select a `.txt` file and press `Cmd+I` to open **Get Info**. Under **Open with**, choose Textend and click **Change All**. |
| Linux (GNOME) | Right-click a `.txt` file and choose **Properties → Open With**. Select Textend and click **Set as default**.                         |

## Getting started

On macOS, `Mod` means `Cmd`. On Windows and Linux, `Mod` means `Ctrl`.

- `Mod+O` opens a file.
- `Mod+S` saves the current file.
- `Mod+,` opens the Settings tab.
- `Mod+Shift+P` opens the command palette.

Type a file name or path at the top of the tab bar and press Enter to switch to the selected tab. You can also drag a search result to the edge of the editor to split the view without clearing the search.

Open **Tools → Extensions…** and select **Marketplace**. Find the extension you want and click **Install**.

To switch to Chinese, install the **中文** language pack. Press `Mod+,` to open Settings. Under **Application**, set **Display Language** to **中文**.

## Development and build

- [Go](https://go.dev/) 1.27.4 or later
- [Bun](https://bun.com/) 1.4.4 or later (only required for builds)
- [Xcode](https://developer.apple.com/xcode/) 26 or later (only for compiling the Icon Composer app icon on macOS)

### Local development

```sh
go tool mygo dev
```

### Build

```sh
bun scripts/build.ts
```

By default, the script builds the app for your platform and writes the output to `build/<os>-<arch>/`.

You can also specify a target platform. The following command builds Textend for Windows x64.

```sh
bun scripts/build.ts windows/amd64
```

Creating a `.dmg` requires macOS. Building a Windows installer on macOS or Linux requires [NSIS](https://nsis.sourceforge.io/).

## Roadmap

- [x] Tab bar
  - [x] Tab context menu
  - [x] Tab drag-and-drop reordering
  - [x] Tab icons
  - [x] Tab search
  - [x] Collapsible tab bar with hover-to-expand and pinning
  - [x] Resizable sidebar
  - [x] Nested split views
  - [x] File status indicators
  - [x] Tab switching from the macOS Dock
- [x] Editor
  - [x] External file change detection and reload
  - [ ] File comparison
- [x] Menu bar
  - [x] Recent files
  - [x] Update checks
- [x] App
  - [x] Built-in theme switching
  - [x] Custom themes
  - [x] Save the session on exit (Hot Exit)
  - [ ] Multiple app instances
  - [x] Configuration file
  - [x] App and extension settings
  - [ ] Custom keyboard shortcuts
  - [x] App icon
  - [x] Localization
- [x] Command palette
  - [x] `Tab` completion
- [x] Status bar
  - [x] Cursor line and column
  - [x] Encoding switching
  - [x] Line ending conversion
  - [x] Mixed line ending indicator
  - [x] Indentation display
  - [x] Language mode selection
- [x] Extension system
  - [x] Extension marketplace
  - [x] Syntax highlighting
  - [x] Language Server Protocol (LSP)
  - [ ] Helix and Vim editing modes
  - [ ] Minimap
  - [ ] File tree

[releases]: https://github.com/textend-dev/editor/releases
[windows-amd64]: https://github.com/textend-dev/editor/releases/latest/download/textend-windows-amd64.exe
[windows-arm64]: https://github.com/textend-dev/editor/releases/latest/download/textend-windows-arm64.exe
[macos-arm64]: https://github.com/textend-dev/editor/releases/latest/download/textend-macos-arm64.dmg
[macos-amd64]: https://github.com/textend-dev/editor/releases/latest/download/textend-macos-amd64.dmg
[linux-amd64]: https://github.com/textend-dev/editor/releases/latest/download/textend-linux-amd64.tar.gz
[linux-arm64]: https://github.com/textend-dev/editor/releases/latest/download/textend-linux-arm64.tar.gz
