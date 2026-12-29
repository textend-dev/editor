// Package extension 校验 Textend 扩展清单，管理本地安装记录和运行实例。
package extension

import (
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/semver"
)

// Source 表示扩展的加载来源，由宿主指定。
type Source string

const (
	// Release 包括从市场或本地 tar.gz 安装的正式版。
	Release Source = "release"
	// Development 直接使用开发者选择的源码目录。
	Development Source = "development"
)

// Manifest 保留完整包名、扩展 ID 和显示名称。入口路径相对包根目录。
type Manifest struct {
	PackageName string
	ID          string
	Name        string
	Version     string
	Description string
	Repository  string
	Entry       string
	related     string
}

// Related 返回当前版本声明的可选配套扩展，按完整包名排序。
func (manifest Manifest) Related() []string {
	return strings.Fields(manifest.related)
}

var idPattern = regexp.MustCompile(`^[a-z0-9-]+$`)
var packageNamePattern = regexp.MustCompile(`^(@textend/extension-|textend-extension-)[a-z0-9._-]+$`)

// validPackageName 供清单、安装目录和索引共用。npm 的 214 字符上限包含作用域。
func validPackageName(name string) bool {
	return len(name) <= 214 && packageNamePattern.MatchString(name)
}

// ReadManifest 读取并校验本地清单。入口文件暂时缺失时仍可恢复已登记扩展的名称和 ID。
func ReadManifest(root fs.FS, source Source) (Manifest, error) {
	data, err := fs.ReadFile(root, "package.json")

	if err != nil {
		return Manifest{}, fmt.Errorf("read package.json: %w", err)
	}
	return ParseManifest(data, source)
}

// checkEntry 安装和执行前确认声明的入口是包内的普通文件。
func (manifest Manifest) checkEntry(root fs.FS) error {
	info, err := fs.Lstat(root, manifest.Entry)

	if err != nil {
		return fmt.Errorf("package.json: entry %q: %w", manifest.Entry, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("package.json: entry %q must be a regular file", manifest.Entry)
	}
	return nil
}

// ParseManifest 解析本地或市场提供的 package.json，不访问文件系统。
func ParseManifest(data []byte, source Source) (Manifest, error) {
	// npm 按 JSON.parse 读取清单。同名字段只校验最后一个值，对象也整体替换。
	fields := map[string]any{"exports": "./index.ts"}

	if err := json.Unmarshal(data, &fields, jsontext.AllowDuplicateNames(true), jsonv1.MergeWithLegacySemantics(true)); err != nil {
		return Manifest{}, fmt.Errorf("parse package.json: %w", err)
	}
	var manifest Manifest
	manifest.PackageName, _ = fields["name"].(string)

	if !validPackageName(manifest.PackageName) {
		return Manifest{}, errors.New("package.json: invalid extension package name")
	}
	textend, _ := fields["textend"].(map[string]any)
	manifest.ID, _ = textend["id"].(string)
	manifest.Name, _ = textend["name"].(string)
	manifest.Repository = repositoryURL(fields["repository"])
	manifest.Entry = entryPath(fields["exports"])

	if manifest.Entry == "" {
		return Manifest{}, errors.New("package.json: exports must specify a package-relative .ts entry")
	}
	if !idPattern.MatchString(manifest.ID) {
		return Manifest{}, errors.New("package.json: textend.id is required and may contain only a-z, 0-9 and hyphens")
	}
	if strings.TrimSpace(manifest.Name) == "" {
		return Manifest{}, errors.New("package.json: textend.name must be a non-empty string")
	}
	description, ok := fields["description"].(string)

	if !ok && fields["description"] != nil {
		return Manifest{}, errors.New("package.json: description must be a string")
	}
	manifest.Description = description
	related, err := relatedPackages(manifest.PackageName, fields)

	if err != nil {
		return Manifest{}, err
	}
	manifest.related = related

	switch source {
	case Development:
		return manifest, nil
	case Release:
		manifest.Version, _ = fields["version"].(string)

		if !validVersion(manifest.Version) {
			return Manifest{}, errors.New("package.json: version must be a SemVer 2.0.0 string such as 1.2.3")
		}
		return manifest, nil
	default:
		return Manifest{}, fmt.Errorf("read package.json: unknown extension source %q", source)
	}
}

func relatedPackages(packageName string, fields map[string]any) (string, error) {
	peers, ok := fields["peerDependencies"].(map[string]any)

	if !ok && fields["peerDependencies"] != nil {
		return "", errors.New("package.json: peerDependencies must be an object")
	}
	for name, value := range peers {
		if _, ok := value.(string); !ok && value != nil {
			return "", fmt.Errorf("package.json: peerDependencies.%s must be a string", name)
		}
	}
	meta, ok := fields["peerDependenciesMeta"].(map[string]any)

	if !ok && fields["peerDependenciesMeta"] != nil {
		return "", errors.New("package.json: peerDependenciesMeta must be an object")
	}
	var related []string

	for name, value := range meta {
		peer, ok := value.(map[string]any)

		if !ok && value != nil {
			return "", fmt.Errorf("package.json: peerDependenciesMeta.%s must be an object", name)
		}
		optional, ok := peer["optional"].(bool)

		if !ok && peer["optional"] != nil {
			return "", fmt.Errorf("package.json: peerDependenciesMeta.%s.optional must be a boolean", name)
		}
		version, _ := peers[name].(string)

		if optional && name != packageName && validPackageName(name) && strings.TrimSpace(version) != "" {
			related = append(related, name)
		}
	}
	// 包名不含空格。排序后合并，保持清单和列表快照可按值比较。
	slices.Sort(related)
	return strings.Join(related, " "), nil
}

// repositoryURL 将 npm 的 Git 传输地址转为网页地址，保留普通 HTTP 和 HTTPS 链接。
func repositoryURL(value any) string {
	if repository, ok := value.(map[string]any); ok {
		value = repository["url"]
	}
	raw, _ := value.(string)
	link, err := url.Parse(raw)

	if err != nil || link.Hostname() == "" {
		return ""
	}
	switch link.Scheme {
	case "http", "https":
		return raw
	case "git+http", "git+https":
		link.Scheme = strings.TrimPrefix(link.Scheme, "git+")
		link.Path = strings.TrimSuffix(link.Path, ".git")
		link.RawPath = strings.TrimSuffix(link.RawPath, ".git")
		return link.String()
	default:
		return ""
	}
}

func entryPath(exports any) string {
	if subpaths, ok := exports.(map[string]any); ok {
		exports = subpaths["."]
	}
	target, _ := exports.(string)
	raw, ok := strings.CutPrefix(target, "./")

	if !ok {
		return ""
	}
	name := packagePath("", raw)

	if path.Ext(name) != ".ts" {
		return ""
	}
	return name
}

// packagePath 将包内 URL 路径解码为文件名。有来源模块时，按该模块所在目录解析相对引用。
func packagePath(from, raw string) string {
	if strings.ContainsAny(raw, "?#") || strings.Contains(strings.ToLower(raw), "%2f") {
		return ""
	}
	name, err := url.PathUnescape(raw)

	if err != nil {
		return ""
	}
	if from != "" {
		if !strings.HasPrefix(raw, "./") && !strings.HasPrefix(raw, "../") {
			return ""
		}
		name = path.Join(path.Dir(from), name)
	}
	if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00") {
		return ""
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.EqualFold(part, "node_modules") {
			return ""
		}
	}
	return name
}

// validVersion 补上 x/mod 要求的 v，并排除它额外接受的 1 和 1.2 两种无后缀简写。
func validVersion(version string) bool {
	return strings.Count(version, ".") >= 2 && semver.IsValid("v"+version)
}
