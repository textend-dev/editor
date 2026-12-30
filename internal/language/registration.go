package language

import (
	"os"
	"path/filepath"
)

// Server 表示扩展的一次语言服务器注册。重载后相同的配置也属于新的注册实例。
type Server struct {
	Languages   []string   `json:"languages"`
	RootMarkers [][]string `json:"rootMarkers"`
	override    map[string]any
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
