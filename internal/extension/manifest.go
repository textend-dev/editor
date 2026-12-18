// Package extension 校验 Textend 扩展清单并管理 Lua 扩展实例。
package extension

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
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

// Manifest 是校验后的扩展信息，开发版的 Version 始终为空。
type Manifest struct {
	ID          string
	Name        string
	Version     string
	Description string
	Repository  string
}

var idPattern = regexp.MustCompile(`^[a-z0-9-]+$`)

// ReadManifest 从扩展根目录读取 extension.json，不运行 Lua 入口。
func ReadManifest(root fs.FS, source Source) (Manifest, error) {
	data, err := fs.ReadFile(root, "extension.json")

	if err != nil {
		return Manifest{}, fmt.Errorf("read extension.json: %w", err)
	}

	// 开发目录可直接使用发布用的清单，只有正式版才解码 version。
	var fields struct {
		ID          string         `json:"id"`
		Name        string         `json:"name"`
		Version     jsontext.Value `json:"version"`
		Description string         `json:"description"`
		Repository  string         `json:"repository"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return Manifest{}, fmt.Errorf("parse extension.json: %w", err)
	}
	if !idPattern.MatchString(fields.ID) {
		return Manifest{}, errors.New("extension.json: id is required and may contain only a-z, 0-9 and hyphens")
	}
	if strings.TrimSpace(fields.Name) == "" {
		return Manifest{}, errors.New("extension.json: name must be a non-empty string")
	}

	manifest := Manifest{
		ID:          fields.ID,
		Name:        fields.Name,
		Description: fields.Description,
		Repository:  fields.Repository,
	}
	switch source {
	case Development:
		return manifest, nil
	case Release:
		if err := json.Unmarshal(fields.Version, &manifest.Version); err != nil || !validVersion(manifest.Version) {
			return Manifest{}, errors.New("extension.json: version must be a SemVer 2.0.0 string such as 1.2.3")
		}
		return manifest, nil
	default:
		return Manifest{}, fmt.Errorf("read extension.json: unknown extension source %q", source)
	}
}

// validVersion 补上 x/mod 要求的 v，并排除它额外接受的 1 和 1.2 两种无后缀简写。
func validVersion(version string) bool {
	return strings.Count(version, ".") >= 2 && semver.IsValid("v"+version)
}
