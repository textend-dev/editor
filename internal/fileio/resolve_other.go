//go:build !darwin

package fileio

import "path/filepath"

// resolveExisting 解析链接。Windows 的 EvalSymlinks 还会逐层取得实际文件名。
func resolveExisting(path string) (string, error) {
	return filepath.EvalSymlinks(path)
}
