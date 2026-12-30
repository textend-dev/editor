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
	"github.com/textend-dev/editor/locales"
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
	Path        string
	OnChange    func(previous, current Config)
	defaults    Config
	current     Config
	lastValid   []byte
	invalidFile os.FileInfo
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

// ValidationError 列出一次读取中无效的配置内容，区别于文件读取错误。
type ValidationError []string

func (err ValidationError) Error() string {
	return strings.Join(err, "\n")
}

// HasLastValid 表示本次运行是否已有可恢复的配置原文。
func (service *Service) HasLastValid() bool {
	return service.lastValid != nil
}

// Revert 在用户确认后恢复上一次有效的原文，首次加载失败时写入默认设置。
func (service *Service) Revert() error {
	path, err := writeTarget(service.Path)

	if err != nil {
		return err
	}
	data := service.lastValid

	if data == nil {
		data, err = canonical(service.defaults)

		if err != nil {
			return err
		}
	}
	if _, err := fileio.Save(path, data, false, service.invalidFile); err != nil {
		return err
	}
	service.lastValid = data
	service.invalidFile = nil
	return nil
}

// Load 整份配置通过校验后才生效。文件缺失时保留上次配置，文件内未填写的项使用默认值。
func (service *Service) Load() error {
	data, info, err := fileio.ReadRegular(service.Path)

	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("settings: read %q: %w", service.Path, err)
	}
	next, err := service.validate(data, info)

	if err != nil {
		return err
	}
	service.accept(next, data)
	return nil
}

// validate 复用已通过校验的原文。回退时只覆盖引发本次错误的文件版本。
func (service *Service) validate(data []byte, info os.FileInfo) (Config, error) {
	if service.lastValid != nil && bytes.Equal(data, service.lastValid) {
		return service.current, nil
	}
	next, err := service.parse(data)

	if err != nil {
		service.invalidFile = info
	}
	return next, err
}

func (service *Service) parse(data []byte) (Config, error) {
	root, err := decodeValues(data)

	if errors.Is(err, errNotObject) {
		return Config{}, ValidationError{locales.DialogInvalidSettingsRoot()}
	}
	if err != nil {
		return Config{}, ValidationError{locales.DialogInvalidSettingsFile(err.Error())}
	}
	var problems ValidationError
	next := service.defaults

	if raw, exists := root["theme"]; exists {
		// 主题扩展可能稍后才加载，只检查 ID 本身。
		id, ok := raw.(string)

		if ok && strings.TrimSpace(id) != "" {
			next.Theme = id
		} else {
			problems.invalid("theme", raw, Field{Type: "theme"})
		}
	}
	editor := problems.group(root, "editor")
	readSetting(editor, &next.Editor.FontFamily, Field{Key: "fontFamily", Type: String})
	readSetting(editor, &next.Editor.LineNumbers, Field{Key: "lineNumbers", Type: String, Choices: LineNumbers()})
	readSetting(editor, &next.Editor.NoScrollPastEnd, Field{Key: "noScrollPastEnd", Type: Boolean})
	tabs := problems.group(root, "tabs")
	readSetting(tabs, &next.Tabs.Position, Field{Key: "position", Type: String, Choices: TabPositions()})
	readSetting(tabs, &next.Tabs.Width, Field{Key: "width", Type: Integer, Minimum: new(MinTabWidth)})
	files := problems.group(root, "files")
	readSetting(files, &next.Files.HotExit, Field{Key: "hotExit", Type: String, Choices: HotExitModes()})

	if len(problems) > 0 {
		return Config{}, problems
	}
	return next, nil
}

type settingGroup struct {
	name     string
	values   map[string]any
	problems *ValidationError
}

func (problems *ValidationError) group(root map[string]any, name string) settingGroup {
	raw, exists := root[name]
	values, ok := raw.(map[string]any)

	if exists && !ok {
		problems.invalid(name, raw, Field{Type: Object})
	}
	return settingGroup{name, values, problems}
}

func readSetting[T any](group settingGroup, dst *T, field Field) {
	raw, exists := group.values[field.Key]

	if !exists {
		return
	}
	if value, _, ok := field.normalize(raw); ok {
		*dst = value.(T)
		return
	}
	group.problems.invalid(group.name+"."+field.Key, raw, field)
}

func (problems *ValidationError) invalid(path string, raw any, field Field) {
	value, _ := json.Marshal(raw)
	kind := string(field.Type)
	var expected string

	if len(field.Choices) > 0 {
		kind = "enum"
		var choices []string

		for _, choice := range field.Choices {
			choices = append(choices, fmt.Sprintf("%q", choice.Value))
		}
		expected = strings.Join(choices, ", ")
	} else if field.Minimum != nil {
		expected = fmt.Sprint(*field.Minimum)
	}
	*problems = append(*problems, locales.DialogInvalidSetting(string(value), path, kind, expected))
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
	if err := writeAtomic(path, data); err != nil {
		return err
	}
	service.lastValid = data
	return nil
}

// Set 将未打开的应用配置原子写回，写入成功后整份生效。
func (service *Service) Set(changes []Change) error {
	path, data, info, err := readForWrite(service.Path)

	if err != nil {
		return err
	}
	next := service.current

	if info != nil {
		next, err = service.validate(data, info)

		if err != nil {
			return err
		}
	}
	source := string(data)
	replacement, err := editDraft(source, changes, &next)

	if err != nil {
		return err
	}
	if replacement.Changes(source) {
		data = []byte(replacement.apply(source))
		next, err = service.parse(data)

		if err != nil {
			return err
		}
		if err := writeAtomic(path, data); err != nil {
			return err
		}
	}
	service.accept(next, data)
	return nil
}

// Edit 在已打开的应用配置中生成一次修改。空文件使用当前完整配置。
func (service *Service) Edit(source string, changes []Change) (TextEdit, error) {
	replacement, err := editDraft(source, changes, &service.current)

	if errors.Is(err, errNotObject) {
		return TextEdit{}, nil
	}
	return replacement, err
}

// Write 更新未在编辑器中打开的扩展设置文件。
func Write(path string, changes []Change) error {
	path, data, _, err := readForWrite(path)

	if err != nil {
		return err
	}
	source := string(data)
	replacement, err := Edit(source, changes)

	if err != nil || !replacement.Changes(source) {
		return err
	}
	return writeAtomic(path, []byte(replacement.apply(source)))
}

// readForWrite 读写同一软链接目标。文件不存在时从空内容开始。
func readForWrite(path string) (string, []byte, os.FileInfo, error) {
	path, err := writeTarget(path)

	if err != nil {
		return "", nil, nil, err
	}
	data, info, err := fileio.ReadRegular(path)

	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", nil, nil, fmt.Errorf("settings: read %q: %w", path, err)
	}
	return path, data, info, nil
}

// accept 即使只改了排版也保留最新原文，设置值不变时无需通知。
func (service *Service) accept(current Config, data []byte) {
	service.lastValid = data
	service.invalidFile = nil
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
