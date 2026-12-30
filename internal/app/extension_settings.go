package app

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/internal/language"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/internal/text"
)

// extensionSettings 随所选版本替换，界面只订阅当前值。包名用于安装，ID 用于配置文件。
type extensionSettings struct {
	packageName  string
	path         string
	documentPath string // 标签持有的路径。打开后移走配置并留下软链接时，标签仍保留原路径。
	fields       []settings.Field
	catalog      *i18n.Catalog
	values       *ui.Signal[map[string]any]
	beforeEdit   map[string]any
}

// snapshot 没有设置声明时，SDK 读到 undefined。
func (config *extensionSettings) snapshot() map[string]any {
	if config == nil {
		return nil
	}
	return config.values.Peek()
}

// serverConfig 参数浮层内的修改尚未应用时，新文档和已有连接使用相同的参数。
func (config *extensionSettings) serverConfig() language.Config {
	if config == nil {
		return language.Config{}
	}
	values := config.beforeEdit

	if values == nil {
		values = config.values.Peek()
	}
	return config.serverOptions(values)
}

// serverOptions 宿主只解释当前版本声明的选项，初始化参数和动态设置由服务器解释。
func (config *extensionSettings) serverOptions(values map[string]any) language.Config {
	var result language.Config
	result.InitializationOptions = values["initializationOptions"]
	result.Settings, _ = values["settings"].(map[string]any)

	for _, field := range config.fields {
		value := values[field.Key]

		switch field.Key {
		case "enabled":
			result.Enabled, _ = value.(bool)
		case "command":
			result.Command, _ = value.(string)
		case "arguments":
			arguments, ok := value.([]any)

			if !ok {
				return language.Config{}
			}
			for _, item := range arguments {
				argument, ok := item.(string)

				if !ok {
					return language.Config{}
				}
				result.Arguments = append(result.Arguments, argument)
			}
		case "trace":
			result.Trace, _ = value.(string)
		case "diagnostics":
			diagnostics, _ := value.(map[string]any)

			for _, option := range field.Properties {
				if option.Key == "delay" {
					delay, _ := diagnostics["delay"].(int)
					result.DiagnosticDelay = time.Duration(delay) * time.Millisecond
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
	var config *extensionSettings
	var err error

	if pkg.ID != "" && pkg.Directory != "" {
		var root *os.Root
		root, err = os.OpenRoot(pkg.Directory)

		if err == nil {
			defer root.Close()
			config, err = host.readSettings(pkg, root.FS(), shouldWriteDefaults)
		} else {
			err = fmt.Errorf("%s: %w", pkg.PackageName, err)
		}
	}
	host.loader.SetExtensionSettings(pkg.PackageName, config.snapshot())
	host.applySettings(pkg.PackageName, config)
	return err
}

// readSettings 重载时由加载任务读取，入口与设置页使用同一份声明和初值。
func (host *extensionHost) readSettings(pkg extension.Package, files fs.FS, shouldWriteDefaults bool) (*extensionSettings, error) {
	fields, err := settings.ReadSchema(files)

	if err != nil {
		return nil, fmt.Errorf("%s: %w", pkg.PackageName, err)
	}
	if len(fields) == 0 {
		return nil, nil
	}
	catalog, err := extension.ReadPrivateCatalog(files)

	if err != nil {
		log.Printf("textend: %s: %v", pkg.PackageName, err)
	}
	configPath := host.settingsPath(pkg.ID)
	values, missing, err := settings.ReadValues(configPath, fields)
	config := &extensionSettings{
		packageName: pkg.PackageName, path: configPath, fields: fields, catalog: catalog, values: ui.NewSignalFunc(values, nil),
	}

	if err == nil && len(missing) > 0 {
		if !shouldWriteDefaults {
			_, statErr := os.Stat(configPath)
			shouldWriteDefaults = errors.Is(statErr, os.ErrNotExist)
		}
		if shouldWriteDefaults {
			err = settings.Write(configPath, missing)
		}
	}
	config.documentPath, _ = fileio.ResolveTarget(configPath)
	return config, err
}

func (host *extensionHost) applySettings(name string, config *extensionSettings) {
	previous := host.settings[name]

	if config == nil {
		delete(host.settings, name)
		return
	}
	host.settings[name] = config

	// 重载扩展不会重新打开配置标签。原路径仍指向同一目标时保留草稿关联。
	if previous != nil && previous.documentPath != "" && previous.documentPath != config.documentPath &&
		fileio.ResolvesTo(previous.documentPath, config.documentPath) {
		config.documentPath = previous.documentPath
	}
}

// settingsPath 正式版、开发版及卸载操作共用扩展 ID 对应的配置文件。
func (host *extensionHost) settingsPath(id string) string {
	return filepath.Join(host.settingsDir, id+".json")
}

// bindSettings 打开文档时只关联草稿，保存或接受磁盘修改后才更新生效值。
func (host *extensionHost) bindSettings(doc *text.Document, target string, isSynced bool) {
	if host == nil || len(host.settings) == 0 || target == "" {
		return
	}
	file, err := os.Stat(target)

	if err != nil {
		return
	}
	for _, config := range host.settings {
		info, err := os.Stat(config.path)

		// 仅解析指向同一文件的候选路径，排除独立的硬链接。
		if err != nil || !os.SameFile(info, file) || !fileio.ResolvesTo(config.path, target) {
			continue
		}
		config.documentPath = doc.Path

		if isSynced {
			config.reload(host)
		}
	}
}

func (config *extensionSettings) reload(host *extensionHost) {
	values, _, err := settings.ReadValues(config.path, config.fields)

	if err != nil {
		log.Printf("textend: %v", err)
	}
	previous := config.values.Peek()
	config.values.Set(values)

	if host != nil && config.packageName != "" {
		host.settingsChanged = true
		host.loader.SetExtensionSettings(config.packageName, values)
	}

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
		if status.Server() == nil || host.settings[status.Selected().PackageName] != config {
			continue
		}
		before := config.serverOptions(previous)
		after := config.serverConfig()

		if (before.Enabled || after.Enabled) && !reflect.DeepEqual(before, after) {
			host.refreshModes()
		}
		return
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
