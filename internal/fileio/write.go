// Package fileio 处理文件身份、文档保存和应用数据的原子写入。
package fileio

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Write 以指定权限原子替换应用索引或草稿。
func Write(path string, mode os.FileMode, write func(io.Writer) error) error {
	return writeFile(path, &mode, write)
}

// WriteBytes 写入已解析的目标路径，保留已有文件权限，新文件使用系统创建权限。
func WriteBytes(path string, data []byte) error {
	return writeBytes(path, data, true)
}

// WriteNewFileBytes 按系统的新文件权限写入字节，原子替换目标。
func WriteNewFileBytes(path string, data []byte) error {
	return writeBytes(path, data, false)
}

// writeBytes 检查将被重命名覆盖的目录项本身，避免替换软链或管道。
func writeBytes(path string, data []byte, preserveMode bool) error {
	info, err := writeTarget(path)
	if err != nil {
		return err
	}
	var exactMode *os.FileMode
	if info != nil && preserveMode {
		mode := info.Mode().Perm()
		exactMode = &mode
	}
	return writeFile(path, exactMode, func(writer io.Writer) error {
		_, err := writer.Write(data)
		return err
	})
}

// writeTarget 检查被写入的目录项本身，不允许替换未解析的软链接或特殊文件。
func writeTarget(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)

	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err == nil && !info.Mode().IsRegular() {
		return nil, &os.PathError{Op: "write", Path: path, Err: ErrNotRegularFile}
	}
	return info, err
}

// writeFile 仅在临时文件完整写入、同步并关闭后替换目标。
func writeFile(path string, exactMode *os.FileMode, write func(io.Writer) error) error {
	name, err := writeTemp(path, exactMode, write)

	if err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// writeTemp 写好同目录的临时文件或备份，失败时清理未完成的文件。
// exactMode 为 nil 时采用系统的新文件权限。
func writeTemp(path string, exactMode *os.FileMode, write func(io.Writer) error) (string, error) {
	createMode := os.FileMode(0o666)

	if exactMode != nil {
		createMode = 0o600
	}
	name := filepath.Join(filepath.Dir(path), ".textend-"+rand.Text())
	file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, createMode)

	if err != nil {
		return "", err
	}
	err = write(file)

	if err == nil && exactMode != nil {
		err = file.Chmod(*exactMode)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}
