package fileio

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// ErrNotRegularFile 表示目标是目录、管道等非普通文件。
var ErrNotRegularFile = errors.New("not a regular file")

// StatRegular 跟随软链检查目标，避免打开管道等特殊文件时阻塞。
func StatRegular(path string) (os.FileInfo, error) {
	info, err := os.Stat(path)

	if err == nil && !info.Mode().IsRegular() {
		return nil, &os.PathError{Op: "read", Path: path, Err: ErrNotRegularFile}
	}

	// Windows 的 os.Stat 到第一次 SameFile 才按路径查询文件 ID。
	// 立即读取，避免另一个文件占用原路径后，旧快照也指向新文件。
	if runtime.GOOS == "windows" && err == nil {
		_ = os.SameFile(info, info)
	}
	return info, err
}

// ReadRegular 读取普通文件，同时返回读盘前取得的文件信息。
func ReadRegular(path string) ([]byte, os.FileInfo, error) {
	info, err := StatRegular(path)

	if err != nil {
		return nil, nil, err
	}
	data, err := os.ReadFile(path)
	return data, info, err
}

// CheckAccess 试打开普通文件，不创建或修改内容。读写受限时仍返回已取得的文件信息。
func CheckAccess(path string) (os.FileInfo, error) {
	info, err := StatRegular(path)

	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)

	if errors.Is(err, syscall.EROFS) {
		return info, fmt.Errorf("%w: %w", os.ErrPermission, err)
	}
	if err != nil {
		return info, err
	}
	return info, file.Close()
}

// ResolveTarget 解析写入目标的绝对路径。新文件使用已解析的父目录。
// 无法解析时返回原绝对路径和错误，仍可用原路径恢复暂时不可用的标签。
func ResolveTarget(path string) (string, error) {
	if path == "" {
		return "", errors.New("path is empty")
	}
	absolute, err := absolutePath(path)

	if err != nil {
		return "", err
	}
	resolved, err := resolveExisting(absolute)

	if err == nil {
		return resolved, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return absolute, err
	}

	// 路径末尾如果本身存在，解析失败可能是链接的目标不存在。
	// 只有路径本身缺失时才允许调用者创建新文件。
	if _, statErr := os.Lstat(absolute); !errors.Is(statErr, os.ErrNotExist) {
		if statErr != nil {
			return absolute, statErr
		}
		return absolute, err
	}
	directory, name := filepath.Split(absolute)
	parent, err := resolveExisting(directory)

	if errors.Is(err, os.ErrNotExist) {
		return absolute, nil
	}
	if err != nil {
		return absolute, err
	}
	return filepath.Join(parent, name), nil
}

// absolutePath 保留 Unix 路径中软链接后的 ..，由文件系统按链接指向的目录取上级。
// filepath.Abs 会先清理 ..，可能选中另一个同名文件。Windows 沿用系统的路径规则。
func absolutePath(path string) (string, error) {
	if runtime.GOOS == "windows" {
		return filepath.Abs(path)
	}
	if filepath.IsAbs(path) {
		return path, nil
	}
	directory, err := os.Getwd()

	if err != nil {
		return "", err
	}
	return directory + "/" + path, nil
}

// EqualFold 监听目录项移除后无法再核对文件身份。使用完整 Unicode 折叠匹配事件，
// 包括 macOS 接受的 Straße 与 STRASSE 等不同长度的拼写。
func EqualFold(first, second string) bool {
	if strings.EqualFold(first, second) {
		return true
	}
	// 纯 ASCII 的比较结果已确定，遍历标签时无需为每个文件名分配折叠后的字符串。
	if utf8.RuneCountInString(first) == len(first) && utf8.RuneCountInString(second) == len(second) {
		return false
	}
	fold := cases.Fold()
	return fold.String(norm.NFC.String(first)) == fold.String(norm.NFC.String(second))
}

// SameTarget 比较已打开的路径与本次解析的目录项。外部改名可能只改变了大小写，
// 此时重新核对磁盘上的实际拼写，避免合并区分大小写的两个目录项。
func SameTarget(opened, resolved string) bool {
	if opened == resolved {
		return true
	}
	openedDir, openedName := filepath.Split(opened)
	resolvedDir, resolvedName := filepath.Split(resolved)

	if !EqualFold(openedName, resolvedName) || !EqualFold(openedDir, resolvedDir) {
		return false
	}
	actual, err := resolveExisting(opened)
	return err == nil && actual == resolved
}

// LinksTo 只在原路径已变成软链接时重新解析。硬链接有独立的目录项，仍按路径区分。
func LinksTo(path, resolved string) bool {
	info, err := os.Lstat(path)

	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return false
	}
	target, err := resolveExisting(path)
	return err == nil && target == resolved
}
