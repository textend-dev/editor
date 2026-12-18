package extension

import (
	"io/fs"
	"os"
	"strings"

	"github.com/egoist/mygo/ui"
)

// ReadIcon 从扩展根目录读取唯一的 icon.<后缀>，由 MyGo 按内容解码。
// 缺失、重复或不可用时返回 nil，界面使用通用图标。
func ReadIcon(root fs.FS) ui.ImageSource {
	files, err := fs.ReadDir(root, ".")

	if err != nil {
		return nil
	}
	var name string

	for _, file := range files {
		suffix, isIcon := strings.CutPrefix(file.Name(), "icon.")

		if !isIcon || suffix == "" || strings.Contains(suffix, ".") || !file.Type().IsRegular() {
			continue
		}
		if name != "" {
			return nil
		}
		name = file.Name()
	}
	if name == "" {
		return nil
	}
	data, err := fs.ReadFile(root, name)

	if err != nil {
		return nil
	}
	icon, err := ui.DecodeImage(data)

	if err != nil {
		return nil
	}
	return icon
}

// ReadIcon 按需读取所选版本的图标，不依赖扩展运行状态，也不把图片存入安装记录。
func (installation Installation) ReadIcon() ui.ImageSource {
	selected := installation.origin(installation.Source)

	if selected == nil || selected.Directory == "" {
		return nil
	}
	root, err := os.OpenRoot(selected.Directory)

	if err != nil {
		return nil
	}
	defer root.Close()
	return ReadIcon(root.FS())
}
