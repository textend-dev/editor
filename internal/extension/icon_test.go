package extension

import (
	"bytes"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/egoist/mygo/ui"
)

// TestReadIcon 用非标准后缀验证按图片内容解码，不依赖清单或 Lua。
func TestReadIcon(t *testing.T) {
	var data bytes.Buffer

	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{
		"icon.brand":      {Data: data.Bytes()},
		"icon.png.bak":    {Data: data.Bytes()},
		"assets/icon.png": {Data: data.Bytes()},
	}

	if width, height := ui.ImageSize(ReadIcon(files)); width != 4 || height != 4 {
		t.Fatalf("icon size = %v × %v", width, height)
	}
}

// TestUnreadableIcon 无法访问旧目录时，列表仍可使用通用图标。
func TestUnreadableIcon(t *testing.T) {
	var installation Installation

	if installation.ReadIcon() != nil {
		t.Fatal("unexpected icon without a selection")
	}
	installation.Source = Development
	installation.Development.Directory = filepath.Join(t.TempDir(), "missing")

	if installation.ReadIcon() != nil || ReadIcon(os.DirFS(installation.Development.Directory)) != nil {
		t.Fatal("unexpected icon from missing directory")
	}
}

// TestUnavailableIcon 缺图、坏图和多份图标都交给界面显示通用图标。
func TestUnavailableIcon(t *testing.T) {
	valid := &fstest.MapFile{Data: []byte(`<svg viewBox="0 0 24 24"/>`)}

	for name, files := range map[string]fstest.MapFS{
		"missing":   {},
		"invalid":   {"icon.png": {Data: []byte("not an image")}},
		"multiple":  {"icon.png": valid, "icon.svg": valid},
		"directory": {"icon.svg": {Mode: fs.ModeDir}},
		"symlink":   {"icon.svg": {Mode: fs.ModeSymlink, Data: []byte("logo.svg")}, "logo.svg": valid},
		"other":     {"icon": valid, "icon.": valid, "Icon.svg": valid, "icons.svg": valid, "src/icon.svg": valid},
	} {
		if icon := ReadIcon(files); icon != nil {
			t.Errorf("%s: got %T, want nil", name, icon)
		}
	}
}

// TestSelectedIcon 按所选来源读取图标，验证禁用、切换和重载不受图标损坏影响。
func TestSelectedIcon(t *testing.T) {
	loader := openTestLoader(t, t.TempDir())
	release := releaseDir(t, loader.directory, "git")
	development := extensionDir(t, "git", "")
	writeFile(t, release, "icon.svg", `<svg viewBox="0 0 24 24"/>`)
	writeFile(t, development, "icon.svg", "broken")
	id := addSource(t, loader, release, Release)
	addSource(t, loader, development, Development)

	if icon := checkStatus(t, loader, id, Development, true, false).ReadIcon(); icon != nil {
		t.Fatalf("broken development icon = %T, want nil", icon)
	}
	writeFile(t, development, "icon.svg", `<svg viewBox="0 0 48 48"/>`)

	if err := loader.Reload(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	icon := checkStatus(t, loader, id, Development, true, false).ReadIcon()

	if width, height := ui.ImageSize(icon); width != 48 || height != 48 {
		t.Fatalf("reloaded development icon size = %v × %v", width, height)
	}
	if err := loader.Disable(id); err != nil {
		t.Fatal(err)
	}
	if err := loader.Switch(t.Context(), id, Release); err != nil {
		t.Fatal(err)
	}
	icon = checkStatus(t, loader, id, Release, false, false).ReadIcon()

	if width, height := ui.ImageSize(icon); width != 24 || height != 24 {
		t.Fatalf("disabled release icon size = %v × %v", width, height)
	}
}
