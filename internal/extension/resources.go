package extension

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing/fstest"

	"github.com/textend-dev/editor/internal/language"
	"github.com/textend-dev/editor/internal/theme"
)

// resources 保存启动所需的注册信息和当前实例的资源快照。
type resources struct {
	localePaths map[string]string
	definitions []theme.Definition
	files       fstest.MapFS
	themes      []theme.Variant
	languages   []language.Mode
	server      *language.Server
}

// sameIndex 只比较首屏所需的界面语言和主题，文档语言和服务器不写入索引。
func (snapshot *resources) sameIndex(next *resources) bool {
	if snapshot == nil {
		snapshot = &resources{}
	}
	if next == nil {
		next = &resources{}
	}
	return maps.Equal(snapshot.localePaths, next.localePaths) && slices.Equal(snapshot.definitions, next.definitions)
}

// checkResources 只与已提交的实例比较。首屏恢复的历史记录不占用语言或主题。
func (loader *Loader) checkResources(pending *resources) error {
	if len(pending.localePaths) == 0 && len(pending.definitions) == 0 {
		return nil
	}
	for name, other := range loader.entries {
		if other.state == nil || other.resources == nil {
			continue
		}
		for tag := range pending.localePaths {
			if other.resources.localePaths[tag] != "" {
				return fmt.Errorf("display language %q is already registered by %q", tag, name)
			}
		}
		for _, definition := range pending.definitions {
			if _, exists := other.resources.findTheme(definition.ID); exists {
				return fmt.Errorf("theme %q is already registered by %q", definition.ID, name)
			}
		}
	}
	return nil
}

// hooks 入口执行期间暂存全部注册，失败时一起丢弃。
func (loader *Loader) hooks(root *os.Root, pending *resources) registrations {
	return registrations{
		contexts: &loader.contexts,
		locale: func(tag, name string) error {
			return pending.registerLocale(root, tag, name)
		},
		theme: func(definition theme.Definition) error {
			return pending.registerTheme(root, definition)
		},
		language: func(id, name, source string, files []string) error {
			for _, mode := range pending.languages {
				if mode.ID == id {
					return fmt.Errorf("language %q is already registered", id)
				}
			}
			grammar, err := language.Load(root.FS(), source)

			if err != nil {
				return fmt.Errorf("language %q: %w", id, err)
			}
			grammar.Name = name
			pending.languages = append(pending.languages, language.Mode{ID: id, Files: files, Language: grammar})
			return nil
		},
		server:    pending.registerServer,
		configure: loader.OnServerConfig,
	}
}

// 模式可以由稍后启用的其他扩展提供，注册时只校验声明本身。
func (pending *resources) registerServer(server *language.Server) error {
	if pending.server != nil {
		return errors.New("defineLanguageServer may only be called once per extension")
	}
	if len(server.Languages) == 0 {
		return errors.New("defineLanguageServer requires at least one language ID")
	}

	for _, id := range server.Languages {
		if strings.TrimSpace(id) == "" {
			return errors.New("defineLanguageServer requires non-empty language IDs")
		}
	}
	for _, group := range server.RootMarkers {
		if len(group) == 0 {
			return errors.New("defineLanguageServer: rootMarkers groups must not be empty")
		}

		for _, marker := range group {
			if strings.TrimSpace(marker) == "" || marker == "." || !filepath.IsLocal(marker) || strings.ContainsAny(marker, "/\\\x00") {
				return fmt.Errorf("defineLanguageServer: expected a file or directory name in rootMarkers, got %q", marker)
			}
		}
	}
	pending.server = server
	return nil
}

// Languages 按入口注册顺序返回本次成功加载的语言模式，所属扩展由 Selected().ID 确定。
func (status Status) Languages() []language.Mode {
	if status.resources == nil {
		return nil
	}
	return status.resources.languages
}

// Server 返回当前实例注册的语言服务器，未注册时返回 nil。
func (status Status) Server() *language.Server {
	if status.resources == nil {
		return nil
	}
	return status.resources.server
}

// findTheme 注册时检查占用，启动时按用户选择查找配色文件。
func (snapshot *resources) findTheme(id string) (theme.Definition, bool) {
	if snapshot != nil {
		for _, definition := range snapshot.definitions {
			if definition.ID == id {
				return definition, true
			}
		}
	}
	return theme.Definition{}, false
}

// registerTheme 一个入口可以注册多个变体，同一 ID 只能注册一次。
func (pending *resources) registerTheme(root *os.Root, definition theme.Definition) error {
	if _, exists := pending.findTheme(definition.ID); exists {
		return fmt.Errorf("theme %q is already registered", definition.ID)
	}

	variant, err := definition.Load(root)

	if err != nil {
		return err
	}
	pending.definitions = append(pending.definitions, definition)
	pending.themes = append(pending.themes, variant)
	return nil
}

// Themes 返回已成功加载的变体，顺序与入口注册顺序一致。
func (status Status) Themes() []theme.Variant {
	if status.resources == nil {
		return nil
	}
	return status.resources.themes
}

// HasPendingTheme 判断扩展是否仍保留上次启动的变体定义，等待本次入口提交。
func (status Status) HasPendingTheme(id string) bool {
	if status.IsActive {
		return false
	}
	_, found := status.resources.findTheme(id)
	return found
}

// ReadTheme 在后台入口执行前只读取首屏所选变体。
func (status Status) ReadTheme(id string) (theme.Variant, error) {
	definition, found := status.resources.findTheme(id)

	if !found || !status.IsEnabled {
		return theme.Variant{}, nil
	}
	pkg := status.Selected()

	if pkg.Name == "" {
		return theme.Variant{}, nil
	}
	root, err := os.OpenRoot(pkg.Directory)

	if err != nil {
		return theme.Variant{}, err
	}
	defer root.Close()
	return definition.Load(root)
}
