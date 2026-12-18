package extension

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Install 从本地文件或市场响应流安装 tar.gz。市场传入所选清单以核对 ID 和版本，本地传 nil。
// 调用方负责关闭输入流。返回非空 ID 表示已安装，即使首次启用失败也可重试。
func (loader *Loader) Install(ctx context.Context, archive io.Reader, listing *Manifest) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.MkdirAll(loader.directory, 0700); err != nil {
		return "", fmt.Errorf("create extensions directory: %w", err)
	}
	directory, err := os.OpenRoot(loader.directory)

	if err != nil {
		return "", err
	}
	defer directory.Close()
	staging := ".install-" + rand.Text()

	if err := directory.Mkdir(staging, 0700); err != nil {
		return "", err
	}
	defer directory.RemoveAll(staging)
	source, err := unpack(ctx, archive, directory, staging)

	if err != nil {
		return "", fmt.Errorf("unpack extension: %w", err)
	}

	// 用相对目录句柄跨越重命名，清单和 Lua 入口始终来自同一个目录。
	root, err := directory.OpenRoot(source)

	if err != nil {
		return "", err
	}
	manifest, err := readRelease(root, listing)

	if err != nil {
		root.Close()
		return "", err
	}
	if err := ctx.Err(); err != nil {
		root.Close()
		return "", err
	}
	if err := directory.Rename(source, manifest.ID); err != nil {
		root.Close()
		return "", fmt.Errorf("install extension %q: %w", manifest.ID, err)
	}
	candidate := Package{Directory: filepath.Join(loader.directory, manifest.ID), Manifest: manifest}
	id, err := loader.attach(ctx, candidate, Release, root)

	if id == "" {
		return "", errors.Join(err, directory.RemoveAll(manifest.ID))
	}
	return id, err
}

// readRelease 在移入安装目录前核对清单和入口，Lua 执行结果只影响启用状态。
func readRelease(root *os.Root, listing *Manifest) (Manifest, error) {
	manifest, err := ReadManifest(root.FS(), Release)

	if err != nil {
		return Manifest{}, err
	}
	if listing != nil && (manifest.ID != listing.ID || manifest.Version != listing.Version) {
		return Manifest{}, fmt.Errorf("expected extension %q %s, got %q %s", listing.ID, listing.Version, manifest.ID, manifest.Version)
	}
	info, err := root.Stat("main.lua")

	if err != nil {
		return Manifest{}, err
	}
	if !info.Mode().IsRegular() {
		return Manifest{}, errors.New("main.lua must be a regular file")
	}
	return manifest, nil
}

// unpack 只解开一层 GitHub 源码目录。普通本地归档也可直接在根目录提供清单。
func unpack(ctx context.Context, archive io.Reader, directory *os.Root, staging string) (string, error) {
	root, err := directory.OpenRoot(staging)

	if err != nil {
		return "", err
	}
	defer root.Close()
	compressed, err := gzip.NewReader(archive)

	if err != nil {
		return "", err
	}
	defer compressed.Close()

	if err := extract(ctx, tar.NewReader(compressed), root); err != nil {
		return "", err
	}

	// tar 结束时 gzip 可能尚未读到校验尾，必须读完才能接受下载结果。
	if _, err := io.Copy(io.Discard, compressed); err != nil {
		return "", err
	}
	files, err := fs.ReadDir(root.FS(), ".")

	if err != nil {
		return "", err
	}
	if len(files) == 1 && files[0].IsDir() {
		return filepath.Join(staging, files[0].Name()), nil
	}
	return staging, nil
}

// extract 只在临时目录内创建普通文件和目录。
func extract(ctx context.Context, archive *tar.Reader, root *os.Root) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := archive.Next()

		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}

		// Git 在全局 PAX 头中写入提交信息，不对应实际文件。
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name := strings.TrimPrefix(strings.TrimSuffix(header.Name, "/"), "./")
		path, err := filepath.Localize(name)

		if err != nil || strings.ContainsAny(name, `\:`) {
			return fmt.Errorf("invalid extension path %q", header.Name)
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(path, 0700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := root.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return err
			}
			file, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)

			if err != nil {
				return err
			}
			_, copyErr := io.Copy(file, archive)

			if err := errors.Join(copyErr, file.Close()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported extension archive entry %q", header.Name)
		}
	}
}
