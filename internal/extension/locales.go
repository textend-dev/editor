package extension

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing/fstest"

	"github.com/egoist/mygo/i18n"
)

// DisplayLanguages 返回已加载实例的译文。旧快照在重载后仍可供主线程读取。
func (status Status) DisplayLanguages() fs.FS {
	if status.resources == nil || len(status.resources.files) == 0 {
		return nil
	}
	return status.resources.files
}

// ReadDisplayLanguage 在执行入口前只恢复当前选中的语言，不扫描其他资源。
func (status Status) ReadDisplayLanguage(tag string) (fs.FS, error) {
	if !status.IsEnabled || status.resources == nil {
		return nil, nil
	}
	name := status.resources.localePaths[tag]

	if name == "" {
		return nil, nil
	}
	pkg := status.Selected()

	if pkg.Name == "" {
		return nil, nil
	}
	root, err := os.OpenRoot(pkg.Directory)

	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := readDisplayFile(root, tag, name)

	if err != nil {
		return nil, err
	}
	return fstest.MapFS{tag + ".json": file}, nil
}

// readDisplayFile 与 MyGo 使用相同的语言标识规则，内置英语始终归应用所有。
func readDisplayFile(root *os.Root, tag, name string) (*fstest.MapFile, error) {
	if tag == "" || tag == "en" || i18n.Normalize(tag) != tag || i18n.IsPseudo(tag) {
		return nil, fmt.Errorf("invalid display language %q", tag)
	}
	data, err := root.ReadFile(name)

	if err != nil {
		return nil, err
	}
	if value := jsontext.Value(data); !value.IsValid() || value.Kind() != '{' {
		return nil, fmt.Errorf("read %s: expected a JSON object", name)
	}
	return &fstest.MapFile{Data: data}, nil
}

// registerLocale 只在当前入口加载期间收集注册，整个入口成功前不改动正在使用的译文。
func (loader *Loader) registerLocale(root *os.Root, pending *resources, tag, name string) error {
	if pending.localePaths[tag] != "" {
		return fmt.Errorf("display language %q is already registered", tag)
	}

	for packageName, other := range loader.entries {
		if other.state != nil && other.resources != nil && other.resources.localePaths[tag] != "" {
			return fmt.Errorf("display language %q is already registered by %q", tag, packageName)
		}
	}
	file, err := readDisplayFile(root, tag, name)

	if err != nil {
		return err
	}
	if pending.files == nil {
		pending.localePaths = make(map[string]string)
		pending.files = fstest.MapFS{}
	}
	pending.localePaths[tag] = name
	pending.files[tag+".json"] = file
	return nil
}

// ReadPrivateCatalog 在扩展根目录关闭前保存私有译文快照，供 MyGo 按需读取。
func ReadPrivateCatalog(root fs.FS) (*i18n.Catalog, error) {
	files, err := fs.ReadDir(root, "i18n")

	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read i18n directory: %w", err)
	}
	languages := fstest.MapFS{}

	for _, file := range files {
		if !file.Type().IsRegular() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		name := "i18n/" + file.Name()
		data, err := fs.ReadFile(root, name)

		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		languages[file.Name()] = &fstest.MapFile{Data: data}
	}
	if len(languages) == 0 {
		return nil, nil
	}
	return i18n.NewCatalog(languages, "en")
}
