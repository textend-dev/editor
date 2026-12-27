package fileio

import (
	"path/filepath"

	"github.com/ebitengine/purego"
)

var realpath func(string, []byte) string

func init() {
	purego.RegisterLibFunc(&realpath, purego.RTLD_DEFAULT, "realpath")
}

// resolveExisting 取得 macOS 实际目录项的拼写。EvalSymlinks 只解析链接，
// 不能合并文件系统认可的大小写或 Unicode 别名，按 inode 合并又会误判硬链接。
func resolveExisting(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)

	if err != nil {
		return "", err
	}

	const pathMax = 1024 // macOS 的 <sys/syslimits.h> 定义的 PATH_MAX。

	if actual := realpath(resolved, make([]byte, pathMax)); actual != "" {
		return actual, nil
	}
	return resolved, nil
}
