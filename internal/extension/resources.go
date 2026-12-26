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
	servers     []*language.Server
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

// hooks 入口执行期间暂存全部注册，失败时一起丢弃。
func (loader *Loader) hooks(root *os.Root, pending *resources) registrations {
	return registrations{
		locale: func(tag, name string) error {
			return loader.registerLocale(root, pending, tag, name)
		},
		theme: func(definition theme.Definition) error {
			return loader.registerTheme(root, pending, definition)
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
		server: func(server *language.Server) {
			pending.servers = append(pending.servers, server)
		},
	}
}

// validateServers 入口执行完再核对本扩展注册的模式，允许先声明服务器再声明模式。
func (snapshot *resources) validateServers() error {
	for _, server := range snapshot.servers {
		if strings.TrimSpace(server.Section) == "" || len(server.Languages) == 0 {
			return errors.New("defineLanguageServer requires a non-empty section and languages list")
		}

		for _, id := range server.Languages {
			if !slices.ContainsFunc(snapshot.languages, func(mode language.Mode) bool { return mode.ID == id }) {
				return fmt.Errorf("defineLanguageServer: language %q is not registered by this extension", id)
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
		for _, feature := range server.ExcludeFeatures {
			switch feature {
			case "diagnostics", "completion", "hover", "definition", "formatting", "semanticTokens", "foldingRange":
			default:
				return fmt.Errorf("defineLanguageServer: unknown feature %q in excludeFeatures", feature)
			}
		}
	}
	return nil
}

// Languages 按入口注册顺序返回本次成功加载的语言模式，所属扩展由 Selected().ID 确定。
func (status Status) Languages() []language.Mode {
	if status.resources == nil {
		return nil
	}
	return status.resources.languages
}

// Servers 按注册顺序返回当前实例的语言服务器，引用在实例存续期间保持不变。
func (status Status) Servers() []*language.Server {
	if status.resources == nil {
		return nil
	}
	return status.resources.servers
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

// registerTheme 同一个扩展可按顺序注册多个变体，已运行的实例独占其主题 ID。
func (loader *Loader) registerTheme(root *os.Root, pending *resources, definition theme.Definition) error {
	if _, exists := pending.findTheme(definition.ID); exists {
		return fmt.Errorf("theme %q is already registered", definition.ID)
	}

	for name, other := range loader.entries {
		if other.state == nil {
			continue
		}
		if _, exists := other.resources.findTheme(definition.ID); exists {
			return fmt.Errorf("theme %q is already registered by %q", definition.ID, name)
		}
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
