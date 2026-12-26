package app

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/internal/language"
	"github.com/textend-dev/editor/internal/settings"
)

// extensionSettings 随所选版本替换，界面只订阅当前值。包名用于安装，ID 用于配置文件。
type extensionSettings struct {
	path       string
	target     string
	fields     []settings.Field
	catalog    *i18n.Catalog
	values     *ui.Signal[map[string]any]
	beforeEdit map[string]any
}

// serverConfig 命令或参数仍在编辑时，新文档和已有连接使用相同的已生效值。
func (config *extensionSettings) serverConfig(section string) language.Config {
	if config == nil {
		return language.Config{}
	}
	values := config.beforeEdit

	if values == nil {
		values = config.values.Peek()
	}
	return config.serverOptions(section, values)
}

// serverOptions 宿主只使用当前版本声明的选项，settings 整个对象交给服务器解释。
func (config *extensionSettings) serverOptions(section string, values map[string]any) language.Config {
	var result language.Config
	index := slices.IndexFunc(config.fields, func(field settings.Field) bool { return field.Key == section })

	if index < 0 {
		return result
	}
	options, _ := values[section].(map[string]any)
	result.Settings, _ = options["settings"].(map[string]any)

	for _, field := range config.fields[index].Properties {
		value := options[field.Key]

		switch field.Key {
		case "command":
			result.Command, _ = value.(string)
		case "arguments":
			arguments, _ := value.([]any)

			for _, item := range arguments {
				if argument, ok := item.(string); ok {
					result.Arguments = append(result.Arguments, argument)
				}
			}
		case "trace":
			result.Trace, _ = value.(string)
		case "diagnostics":
			diagnostics, _ := value.(map[string]any)

			for _, option := range field.Properties {
				switch option.Key {
				case "enabled":
					if isEnabled, ok := diagnostics["enabled"].(bool); ok {
						result.Diagnostics.Enabled = &isEnabled
					}
				case "delay":
					result.Diagnostics.Delay, _ = diagnostics["delay"].(int)
				}
			}
		}
	}
	return result
}

// text 只解析扩展声明中的文案。没有词典或找不到译文时显示键名。
func (config *extensionSettings) text(label string) string {
	key, ok := strings.CutPrefix(label, "t:")

	if config == nil || !ok || key == "" {
		return label
	}
	if config.catalog == nil {
		return key
	}
	return config.catalog.Say(key, nil)
}

// refreshSettings 安装和更新时补齐缺项。切换版本时沿用已有文件，不改写其内容。
func (host *extensionHost) refreshSettings(pkg extension.Package, shouldWriteDefaults bool) error {
	delete(host.settings, pkg.PackageName)

	if pkg.ID == "" || pkg.Directory == "" {
		return nil
	}
	root, err := os.OpenRoot(pkg.Directory)

	if err != nil {
		return fmt.Errorf("%s: %w", pkg.PackageName, err)
	}
	defer root.Close()
	// 入口路径使用包内的斜杠分隔符，设置和私有译文共用入口所在目录。
	dir, err := fs.Sub(root.FS(), path.Dir(pkg.Entry))

	if err != nil {
		return fmt.Errorf("%s: %w", pkg.PackageName, err)
	}
	fields, err := settings.ReadSchema(dir)

	if err != nil {
		return fmt.Errorf("%s: %w", pkg.PackageName, err)
	}
	if len(fields) == 0 {
		return nil
	}
	catalog, err := extension.ReadPrivateCatalog(dir)

	if err != nil {
		log.Printf("textend: %s: %v", pkg.PackageName, err)
	}
	configPath := host.settingsPath(pkg.ID)
	values, missing, err := settings.ReadValues(configPath, fields)
	config := &extensionSettings{
		path: configPath, fields: fields, catalog: catalog, values: ui.NewSignalFunc(values, nil),
	}
	// 声明仍然可用。用户修复 JSON 并保存后，原有控件即可显示新值。
	host.settings[pkg.PackageName] = config

	if err == nil && len(missing) > 0 {
		if !shouldWriteDefaults {
			_, statErr := os.Stat(configPath)
			shouldWriteDefaults = errors.Is(statErr, os.ErrNotExist)
		}
		if shouldWriteDefaults {
			err = settings.Write(configPath, missing)
		}
	}
	config.target, _ = fileio.ResolveTarget(configPath)
	return err
}

// settingsPath 正式版、开发版及卸载操作共用扩展 ID 对应的配置文件。
func (host *extensionHost) settingsPath(id string) string {
	return filepath.Join(host.settingsDir, id+".json")
}

// reloadSettings 直接编辑配置文件时，也让设置页显示同一份已保存的值。
func (host *extensionHost) reloadSettings(path string) {
	saved, err := os.Stat(path)

	if err != nil {
		return
	}
	for _, config := range host.settings {
		// 先筛选可能匹配的配置，避免逐一解析软链接。
		info, err := os.Stat(config.path)

		if err == nil && os.SameFile(info, saved) {
			config.reload(host, path)
		}
	}
}

// reload 从文档同步时核对实际路径，区分指向同一文件的硬链接。设置页直接写回时传空路径。
func (config *extensionSettings) reload(host *extensionHost, syncedPath string) {
	target, err := fileio.ResolveTarget(config.path)

	if err != nil || syncedPath != "" && !fileio.SameTarget(target, syncedPath) {
		return
	}
	config.target = target
	values, _, err := settings.ReadValues(config.path, config.fields)

	if err != nil {
		log.Printf("textend: %v", err)
		return
	}
	previous := config.values.Peek()
	config.values.Set(values)

	if config.beforeEdit == nil {
		host.refreshServerSettings(config, previous)
	}
}

// refreshServerSettings 只在运行中扩展的服务器配置生效值变化后重新匹配文档。
func (host *extensionHost) refreshServerSettings(config *extensionSettings, previous map[string]any) {
	if host == nil {
		return
	}

	for _, status := range host.statuses.Peek() {
		if host.settings[status.Selected().PackageName] != config {
			continue
		}

		for _, server := range status.Servers() {
			if !reflect.DeepEqual(config.serverOptions(server.Section, previous), config.serverConfig(server.Section)) {
				host.refreshModes()
				return
			}
		}
	}
}

// value 按声明的层级读取设置，属性名中的点保持原义。
func (config *extensionSettings) value(path []string) any {
	return settingValue(config.values.Get(), path)
}

// settingValue 逐层读取配置，草稿中的上级对象无效时返回 nil。
func settingValue(values map[string]any, path []string) any {
	var current any = values

	for _, key := range path {
		parent, _ := current.(map[string]any)
		current = parent[key]
	}
	return current
}
