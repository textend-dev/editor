// Package settings 管理设置声明、配置读取和 JSON 文本修改。
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/textend-dev/editor/internal/fileio"
)

// Config 是读取设置后生效的值。
type Config struct {
	Editor EditorConfig `json:"editor"`
	Files  FileConfig   `json:"files"`
	Tabs   TabConfig    `json:"tabs"`
	Theme  string       `json:"theme"`
}

// EditorConfig 控制编辑器的字体、行号与滚动。
type EditorConfig struct {
	FontFamily      string `json:"fontFamily"`
	LineNumbers     string `json:"lineNumbers"`
	NoScrollPastEnd bool   `json:"noScrollPastEnd"`
}

// FileConfig 控制退出时的会话保留策略。
type FileConfig struct {
	HotExit string `json:"hotExit"`
}

// TabConfig 控制侧栏的位置与宽度。
type TabConfig struct {
	Position string `json:"position"`
	Width    int    `json:"width"`
}

// Service 由主线程读写，配置提交后通知应用更新界面。
type Service struct {
	Path     string
	OnChange func(previous, current Config)
	defaults Config
	current  Config
}

// New 使用应用提供的默认主题初始化设置。
func New(defaultTheme string) *Service {
	defaults := Config{
		Editor: EditorConfig{LineNumbers: "on"},
		Files:  FileConfig{HotExit: "onExit"},
		Tabs:   TabConfig{Position: "left", Width: 160},
		Theme:  defaultTheme,
	}
	return &Service{defaults: defaults, current: defaults}
}

// Current 返回当前生效设置的一份快照。
func (service *Service) Current() Config {
	return service.current
}

// Defaults 返回初始化和恢复设置时使用的默认配置。
func (service *Service) Defaults() Config {
	return service.defaults
}

// Load 读取嵌套设置。单个字段无效时使用默认值，根对象无效时保留当前配置。
func (service *Service) Load() error {
	path := service.Path
	data, _, err := fileio.ReadRegular(path)

	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("settings: read %q: %w", path, err)
	}

	var root map[string]json.RawMessage

	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte(jsonUTF8BOM)), &root); err != nil {
		return fmt.Errorf("settings: decode %q: %w", path, err)
	}
	if root == nil {
		return fmt.Errorf("settings: decode %q: root is not an object", path)
	}
	var tabs, editor, files map[string]json.RawMessage
	_ = json.Unmarshal(root["tabs"], &tabs)
	_ = json.Unmarshal(root["editor"], &editor)
	_ = json.Unmarshal(root["files"], &files)
	current := service.defaults
	// 主题扩展可能稍后才加载，配置始终保留用户选中的变体 ID。
	var themeID string

	if json.Unmarshal(root["theme"], &themeID) == nil && strings.TrimSpace(themeID) != "" {
		current.Theme = themeID
	}
	current.Tabs.Position = enumValue(tabs["position"], current.Tabs.Position, TabPositions())
	current.Editor.LineNumbers = enumValue(editor["lineNumbers"], current.Editor.LineNumbers, LineNumbers())
	current.Files.HotExit = enumValue(files["hotExit"], current.Files.HotExit, HotExitModes())
	_ = json.Unmarshal(editor["fontFamily"], &current.Editor.FontFamily)
	_ = json.Unmarshal(editor["noScrollPastEnd"], &current.Editor.NoScrollPastEnd)
	var width int

	if json.Unmarshal(tabs["width"], &width) == nil && width >= MinTabWidth {
		current.Tabs.Width = width
	}
	service.setCurrent(current)
	return nil
}

// enumValue 读取已知枚举，缺失或无效的值回退到默认值。
func enumValue(raw json.RawMessage, fallback string, choices []Choice) string {
	var value string

	if json.Unmarshal(raw, &value) != nil {
		return fallback
	}

	for _, choice := range choices {
		if choice.Value == value {
			return value
		}
	}
	return fallback
}

// EnsureFile 仅在 settings.json 缺失时写入当前设置。
func (service *Service) EnsureFile() error {
	path, err := writeTarget(service.Path)

	if err != nil {
		return err
	}
	if _, err := fileio.StatRegular(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("settings: stat %q: %w", path, err)
	}
	data, err := canonical(service.Current())

	if err != nil {
		return err
	}
	return writeAtomic(path, data)
}

// CanRestoreDefaults 检查设置路径是否指向已有的普通文件。
func (service *Service) CanRestoreDefaults() bool {
	_, err := fileio.StatRegular(service.Path)
	return err == nil
}

// RestoreDefaults 原子替换已有设置文件，并在写入成功后应用默认值。
func (service *Service) RestoreDefaults() error {
	path, err := writeTarget(service.Path)

	if err != nil {
		return err
	}
	if _, err := fileio.StatRegular(path); err != nil {
		return fmt.Errorf("settings: replace %q: %w", path, err)
	}
	data, err := canonical(service.defaults)

	if err != nil {
		return err
	}
	if err := writeAtomic(path, data); err != nil {
		return err
	}
	service.setCurrent(service.defaults)
	return nil
}

// Set 将未打开的应用配置原子写回，只在成功后应用本次修改。
func (service *Service) Set(changes []Change) error {
	next, err := service.changedConfig(changes)

	if err != nil {
		return err
	}
	if err := writeChanges(service.Path, changes, &next); err != nil {
		return err
	}
	service.setCurrent(next)
	return nil
}

// Edit 在已打开的应用配置中生成一次修改。空文件使用当前完整配置。
func (service *Service) Edit(source string, changes []Change) (TextEdit, error) {
	next, err := service.changedConfig(changes)

	if err != nil {
		return TextEdit{}, err
	}
	return edit(source, changes, &next)
}

// changedConfig 将已校验的控件值按 JSON 路径合入当前配置，不启用未确认的其他磁盘改动。
func (service *Service) changedConfig(changes []Change) (Config, error) {
	patch, err := changedValues(changes)

	if err != nil {
		return Config{}, err
	}
	data, err := json.Marshal(patch)

	if err != nil {
		return Config{}, err
	}
	next := service.current

	if err := json.Unmarshal(data, &next); err != nil {
		return Config{}, err
	}
	if strings.TrimSpace(next.Theme) == "" {
		return Config{}, errors.New("settings: empty theme ID")
	}
	return next, nil
}

// Write 更新未在编辑器中打开的扩展设置文件。
func Write(path string, changes []Change) error {
	return writeChanges(path, changes, nil)
}

// writeChanges 读写同一软链接目标。内容不变时保留原文件。
func writeChanges(path string, changes []Change, initial *Config) error {
	path, err := writeTarget(path)

	if err != nil {
		return err
	}
	data, _, err := fileio.ReadRegular(path)

	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("settings: read %q: %w", path, err)
	}
	source := string(data)
	replacement, err := edit(source, changes, initial)

	if err != nil {
		return err
	}
	if !replacement.Changes(source) {
		return nil
	}
	return writeAtomic(path, []byte(replacement.apply(source)))
}

// setCurrent 只在配置实际改变时通知一次。
func (service *Service) setCurrent(current Config) {
	previous := service.current

	if previous == current {
		return
	}
	service.current = current

	if service.OnChange != nil {
		service.OnChange(previous, current)
	}
}

// canonical 返回 2 空格缩进及末尾换行的规范 JSON。
func canonical(config any) ([]byte, error) {
	data, err := json.MarshalIndent(config, "", "  ")

	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

// writeTarget 解析一次配置路径，后续读取和写入使用同一个文件。
func writeTarget(path string) (string, error) {
	target, err := fileio.ResolveTarget(path)

	if err != nil {
		return "", fmt.Errorf("settings: resolve %q: %w", path, err)
	}
	return target, nil
}

// writeAtomic 创建设置目录，再原子写入配置文件。
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("settings: create %q: %w", dir, err)
	}
	if _, err := fileio.CheckAccess(path); errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("settings: write %q: %w", path, err)
	}
	if err := fileio.WriteBytes(path, data); err != nil {
		return fmt.Errorf("settings: write %q: %w", path, err)
	}
	return nil
}
