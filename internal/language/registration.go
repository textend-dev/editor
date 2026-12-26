package language

import (
	"os"
	"path/filepath"
	"slices"
)

// Server 表示扩展的一次语言服务器注册。重载后相同的配置也属于新的注册实例。
type Server struct {
	Languages       []string   `json:"languages"`
	Section         string     `json:"section"`
	RootMarkers     [][]string `json:"rootMarkers"`
	ExcludeFeatures []string   `json:"excludeFeatures"`
}

// Supports 判断本次注册是否允许使用该功能，实际能力由服务器初始化结果决定。
func (server *Server) Supports(feature string) bool {
	return !slices.Contains(server.ExcludeFeatures, feature)
}

// Root 逐组查找项目标记，同组优先选择离文档最近的目录。空结果表示没有项目根目录。
func (server *Server) Root(path string) string {
	if path == "" {
		return ""
	}

	for _, group := range server.RootMarkers {
		directory := filepath.Dir(path)

		for {
			for _, marker := range group {
				info, err := os.Stat(filepath.Join(directory, marker))

				if err == nil && (info.IsDir() || info.Mode().IsRegular()) {
					return directory
				}
			}
			parent := filepath.Dir(directory)

			if parent == directory {
				break
			}
			directory = parent
		}
	}
	return ""
}
