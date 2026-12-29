package fileio

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
)

// ErrTargetChanged 表示确认保存后目标被替换、删除、创建或改写，需要重新核对磁盘内容。
var ErrTargetChanged = errors.New("save target changed on disk")

// RecoveryError 表示原地写入和恢复均失败，BackupPath 指向保留的完整备份。
type RecoveryError struct {
	Path       string
	BackupPath string
	Err        error
}

func (e *RecoveryError) Error() string {
	return fmt.Sprintf("restore %q (backup %q): %v", e.Path, e.BackupPath, e.Err)
}

func (e *RecoveryError) Unwrap() error { return e.Err }

// Save 将已编码的文档写入解析后的路径。expected 是核对磁盘时的文件信息，nil 表示新文件。
// 普通保存保留原文件的身份，另存始终写出新文件。
func Save(path string, data []byte, isSaveAs bool, expected os.FileInfo) (os.FileInfo, error) {
	return save(path, bytes.NewReader(data), isSaveAs, expected)
}

// save 先保护目标的原始字节，再按操作写入。恢复失败时保留完整备份。
func save(path string, source io.Reader, isSaveAs bool, expected os.FileInfo) (os.FileInfo, error) {
	var backup string
	var mode *os.FileMode

	if expected != nil {
		// 文件移走后原路径可能变成指向它的软链接。普通保存核对链接指向的文件，
		// 另存还必须在替换前检查目录项本身，不能覆盖未解析的软链接。
		info, err := CheckAccess(path)
		isReadOnly := errors.Is(err, os.ErrPermission)

		if errors.Is(err, os.ErrNotExist) || (info != nil && !matchesTarget(info, expected, false)) {
			return nil, &os.PathError{Op: "save", Path: path, Err: ErrTargetChanged}
		}
		if err != nil && !(isSaveAs && isReadOnly) {
			return nil, err
		}
		if !isReadOnly {
			permissions := info.Mode().Perm()
			mode = &permissions
		}
		backup, err = backupFile(path, isSaveAs && isReadOnly)

		if err != nil {
			return nil, fmt.Errorf("back up %q: %w", path, err)
		}
	} else if err := checkReplacement(path, nil); err != nil {
		return nil, err
	}
	var err error
	isInPlace := !isSaveAs && expected != nil

	if isInPlace {
		var hasChanged bool
		hasChanged, err = writeInPlace(path, source, expected, false)

		if err != nil && hasChanged {
			if restoreErr := restoreFile(path, backup, expected); restoreErr != nil {
				return nil, &RecoveryError{Path: path, BackupPath: backup, Err: errors.Join(err, restoreErr)}
			}
		}
	} else {
		err = replaceDocument(path, source, mode, expected)
	}
	if backup != "" {
		_ = os.Remove(backup)
	}
	if err != nil {
		return nil, err
	}
	info, err := StatRegular(path)

	// 原文件已写完。若路径已指向其他文件，不能将它登记为保存结果，也不能用备份覆盖它。
	if err == nil && isInPlace && !os.SameFile(info, expected) {
		return nil, &os.PathError{Op: "save", Path: path, Err: ErrTargetChanged}
	}
	return info, err
}

// checkReplacement 检查将被替换的目录项，拒绝误覆盖新出现的文件。
func checkReplacement(path string, expected os.FileInfo) error {
	info, err := writeTarget(path)

	if err != nil {
		return err
	}
	if !matchesTarget(info, expected, false) {
		return &os.PathError{Op: "save", Path: path, Err: ErrTargetChanged}
	}
	return nil
}

// matchesTarget 保存前核对文件身份和版本，恢复已被部分改写的原文件时只核对身份。
func matchesTarget(info, expected os.FileInfo, isRestoring bool) bool {
	if info == nil || expected == nil {
		return info == nil && expected == nil
	}
	if !os.SameFile(info, expected) {
		return false
	}
	return isRestoring || info.Size() == expected.Size() && info.ModTime().Equal(expected.ModTime())
}

// backupFile 保存未经解码的磁盘原文。若明确另存到不可读的原文件，
// 旧文件本身保留到最后一步替换，写入失败不会触碰它的内容。
func backupFile(path string, isReadOnlyReplacement bool) (string, error) {
	original, err := os.Open(path)

	if isReadOnlyReplacement && errors.Is(err, os.ErrPermission) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer original.Close()
	mode := os.FileMode(0o600)
	return writeTemp(path, &mode, func(writer io.Writer) error {
		_, err := io.Copy(writer, original)
		return err
	})
}

// replaceDocument 新文件同步并关闭后再次确认被替换的目录项。
func replaceDocument(path string, source io.Reader, mode *os.FileMode, expected os.FileInfo) error {
	name, err := writeTemp(path, mode, func(writer io.Writer) error {
		_, err := io.Copy(writer, source)
		return err
	})

	if err != nil {
		return err
	}
	if err = checkReplacement(path, expected); err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		_ = os.Remove(name)
	}
	return err
}

// restoreFile 从完整备份恢复原文件，其他硬链接也同步恢复。
func restoreFile(path, backup string, expected os.FileInfo) error {
	original, err := os.Open(backup)

	if err != nil {
		return err
	}
	defer original.Close()
	_, err = writeInPlace(path, original, expected, true)
	return err
}

// writeInPlace 打开后核实文件身份再写，避免提前截断。恢复时原文的长度和时间可能已变化。
// 返回是否修改过文件，供调用者判断是否需要恢复。
func writeInPlace(path string, source io.Reader, expected os.FileInfo, isRestoring bool) (hasChanged bool, err error) {
	file, err := os.OpenFile(path, os.O_RDWR, 0)

	if err != nil {
		return false, err
	}
	defer func() {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}()
	info, err := file.Stat()

	if err != nil {
		return false, err
	}
	if !matchesTarget(info, expected, isRestoring) {
		return false, &os.PathError{Op: "save", Path: path, Err: ErrTargetChanged}
	}
	written, err := io.Copy(file, source)

	if err != nil {
		return written != 0, err
	}
	if err := file.Truncate(written); err != nil {
		return written != 0, err
	}
	return written != 0 || info.Size() != 0, file.Sync()
}
