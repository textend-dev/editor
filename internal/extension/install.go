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

	"golang.org/x/mod/semver"
)

// Install 从本地文件或市场响应流安装 tar.gz。市场传入所选清单以核对包名和版本，本地传 nil。
// 调用方负责关闭输入流，安装成功后由宿主发起启用。
func (loader *Loader) Install(ctx context.Context, archive io.Reader, listing *Manifest) (string, error) {
	return loader.install(ctx, archive, listing, nil)
}

// CanUpdate 只有选中正式版且市场版本优先级更高时才提供更新。
func (installation Installation) CanUpdate(listing Manifest) bool {
	return installation.Source == Release && installation.Release.PackageName == listing.PackageName &&
		installation.Release.Version != "" && semver.Compare("v"+listing.Version, "v"+installation.Release.Version) > 0
}

// Update 下载排队结束后重新核对目标，保留开发目录、启用选择和用户配置。
func (loader *Loader) Update(ctx context.Context, archive io.Reader, listing Manifest) (string, error) {
	current, err := loader.find(listing.PackageName)

	if err != nil {
		return "", err
	}
	if !current.CanUpdate(listing) {
		return "", fmt.Errorf("cannot update %q to %s", listing.PackageName, listing.Version)
	}
	return loader.install(ctx, archive, &listing, current)
}

// install 首次安装和更新共用解包、清单和入口检查。只有显式更新才会传入已有记录。
func (loader *Loader) install(ctx context.Context, archive io.Reader, listing *Manifest, current *entry) (string, error) {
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

	root, err := directory.OpenRoot(source)

	if err != nil {
		return "", err
	}
	manifest, err := readRelease(root, listing)
	root.Close()

	if err != nil {
		return "", err
	}
	if err := loader.checkID(manifest); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if current != nil {
		return loader.replaceRelease(ctx, directory, source, manifest, current)
	}
	packageName := manifest.PackageName
	scope, _, isScoped := strings.Cut(packageName, "/")
	isNewScope := false

	if isScoped {
		err := directory.Mkdir(scope, 0700)

		if err != nil && !errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("create extension scope %q: %w", scope, err)
		}
		isNewScope = err == nil
	}
	var installed string

	if err = directory.Rename(source, packageName); err != nil {
		err = fmt.Errorf("install extension %q: %w", packageName, err)
	} else {
		candidate := Package{Directory: filepath.Join(loader.directory, packageName), Manifest: manifest}
		installed, err = loader.attach(ctx, candidate, Release)

		if installed == "" {
			err = errors.Join(err, directory.RemoveAll(packageName))
		}
	}
	if isNewScope && installed == "" {
		err = errors.Join(err, directory.Remove(scope))
	}
	return installed, err
}

// replaceRelease 先移出旧目录，新目录就位后再清理旧文件。重载沿用原启用状态。
func (loader *Loader) replaceRelease(ctx context.Context, directory *os.Root, source string, manifest Manifest, current *entry) (string, error) {
	name := manifest.PackageName

	if err := loader.checkReleaseRemoval(directory, name); err != nil {
		return "", err
	}
	previous := ".previous-" + rand.Text()

	if err := directory.Rename(name, previous); err != nil {
		return "", fmt.Errorf("move previous release of %q: %w", name, err)
	}
	if err := directory.Rename(source, name); err != nil {
		return "", errors.Join(fmt.Errorf("update %q: %w", name, err), directory.Rename(previous, name))
	}
	current.Release.Manifest = manifest
	current.hasLoadError = false
	var loadErr error

	if current.IsEnabled {
		loadErr = loader.load(ctx, current, false)
	}
	return name, errors.Join(loadErr, directory.RemoveAll(previous))
}

// readRelease 在移入安装目录前核对清单、入口和市场选中的确切版本。
func readRelease(root *os.Root, listing *Manifest) (Manifest, error) {
	manifest, err := ReadManifest(root.FS(), Release)

	if err != nil {
		return Manifest{}, err
	}
	if err := manifest.checkEntry(root.FS()); err != nil {
		return Manifest{}, err
	}
	if listing != nil && (manifest.PackageName != listing.PackageName || manifest.Version != listing.Version) {
		return Manifest{}, fmt.Errorf("expected extension %q %s, got %q %s", listing.PackageName, listing.Version, manifest.PackageName, manifest.Version)
	}
	return manifest, nil
}

// unpack 去掉 npm 的 package/ 或源码归档唯一的外层目录。也接受直接放在根目录的清单。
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
