package app

import (
	"context"
	"errors"
	"os"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
	"github.com/textend-dev/editor/locales"
)

// showExtensionError 手动操作失败时由系统显示错误，列表只显示当前加载状态。
func (app *App) showExtensionError(err error) {
	if err != nil {
		app.showError(nil, locales.ErrorExtension(), err)
	}
}

func (app *App) visitRepository(address string) {
	app.showExtensionError(mygo.Shell.OpenExternal(address))
}

// installExtension 选择本地归档或开发目录。取消选择不改变页面和安装记录。
func (app *App) installExtension(source extension.Source) {
	options := mygo.OpenDialogOptions{Parent: app.window.native}

	if source == extension.Development {
		options.Title = locales.ExtensionsLoadDevelopment()
		options.Directory = true
	} else {
		options.Title = locales.ExtensionsInstall()
		options.Filters = []mygo.FileFilter{{Name: "tar.gz", Extensions: []string{"tgz", "gz"}}}
	}
	path, err := app.dialogs.Open(options)

	if err != nil || path == "" {
		app.showExtensionError(err)
		return
	}
	app.extensions.run("", manageExtension, func(ctx context.Context, loader *extension.Loader) (string, error) {
		if source == extension.Development {
			return loader.Add(ctx, path, source)
		}
		archive, err := os.Open(path)

		if err != nil {
			return "", err
		}
		defer archive.Close()
		return loader.Install(ctx, archive, nil)
	}, app.showExtensionError)
}

func reloadAction(packageName string) extensionAction {
	return func(ctx context.Context, loader *extension.Loader) (string, error) {
		return packageName, loader.Reload(ctx, packageName)
	}
}

// extensionMenu 状态按钮和右键共用菜单。启用选择决定重试方式，加载错误只改变操作顺序。
func (app *App) extensionMenu(menu *ui.Menu, status extension.Status) {
	menu.Style(style.Radius(0))
	menu.ItemStyle(style.Height(28), style.Radius(0), style.FontSize(12))
	packageName := status.Selected().PackageName
	add := func(label string, operation extensionOperation, action extensionAction) *ui.MenuItem {
		return menu.Item(label).OnClick(func() {
			app.extensions.run(packageName, operation, action, app.showExtensionError)
		})
	}

	if status.IsEnabled {
		disable := func(_ context.Context, loader *extension.Loader) (string, error) {
			return packageName, loader.Disable(packageName)
		}
		reload := reloadAction(packageName)

		if status.HasLoadError {
			add(locales.DialogReload(), reloadExtension, reload)
			add(locales.ExtensionsDisable(), disableExtension, disable)
		} else {
			add(locales.ExtensionsDisable(), disableExtension, disable)
			add(locales.DialogReload(), reloadExtension, reload)
		}
	} else {
		menu.Item(locales.ExtensionsEnable()).OnClick(func() {
			app.extensions.enable(packageName, app.showExtensionError)
		})
	}

	if status.Development.Directory != "" && status.Release.Directory != "" {
		label, operation := locales.ExtensionsSwitchDevelopment(), switchToDevelopment

		if status.Source == extension.Development {
			label, operation = locales.ExtensionsSwitchRelease(), switchToRelease
		}
		target := operation.switchTarget()
		item := add(label, operation, func(ctx context.Context, loader *extension.Loader) (string, error) {
			return packageName, loader.Switch(ctx, packageName, target)
		})

		if target == extension.Release {
			item.Trailing(status.Release.Version)
		}
	}
	menu.Separator()

	if app.extensions.settings[packageName] != nil {
		menu.Item(locales.MenuSettings()).OnClick(func() {
			openPage(app, app.newSettingsPage).showExtension(status.Selected().ID)
		})
	}
	if status.Development.Directory == "" {
		menu.Item(locales.ExtensionsUninstall()).OnClick(func() { app.removeExtension(status, false) })
		return
	}
	job := app.extensions.progress.Get()[packageName]
	canUnlink := job == nil || status.Source == extension.Development && (job.operation == reloadExtension || job.operation == switchToDevelopment)
	menu.Item(locales.ExtensionsUnlink()).Disabled(!canUnlink).OnClick(func() { app.removeExtension(status, true) })
}

// removeExtension 只在卸载正式版时询问是否一并删除已有配置。解除关联永远保留源码和配置。
func (app *App) removeExtension(status extension.Status, isUnlink bool) {
	pkg := status.Selected()
	name := extensionName(pkg.Manifest)
	operation := uninstallExtension
	settings := app.extensions.settingsPath(pkg.ID)
	options := mygo.MessageOptions{
		Parent: app.window.native, Type: mygo.MessageWarning, Title: locales.ExtensionsTitle(),
		Buttons: []string{locales.DialogUninstall(), locales.DialogCancel()}, DefaultButton: 1, CancelButton: 1,
	}

	if isUnlink {
		options.Message = locales.DialogUnlinkExtension(name)
		options.Detail = locales.DialogKeepSource()
		options.Buttons[0] = locales.DialogUnlink()

		if status.Release.Directory != "" {
			options.Detail = locales.DialogKeepRelease(status.Release.Version)
			operation = unlinkActive

			if status.Source == extension.Release {
				operation = unlinkInactive
			}
		}
	} else {
		options.Message = locales.DialogUninstallExtension(name)
		options.DestructiveButtons = []int{0}

		if status.Development.Directory != "" {
			options.Detail = locales.DialogRemoveRelease()
		}

		if info, err := os.Stat(settings); pkg.ID != "" && err == nil && info.Mode().IsRegular() {
			options.CheckboxLabel = locales.DialogDeleteExtensionSettings()
		}
	}
	result, err := app.dialogs.Confirm(options)

	if err != nil || result.Button != 0 {
		app.showExtensionError(err)
		return
	}
	app.extensions.run(pkg.PackageName, operation, func(ctx context.Context, loader *extension.Loader) (string, error) {
		if isUnlink {
			return pkg.PackageName, loader.Unlink(ctx, pkg.PackageName)
		}
		err := loader.Uninstall(pkg.PackageName)

		if err == nil && options.CheckboxLabel != "" && result.CheckboxChecked {
			err = os.Remove(settings)

			if errors.Is(err, os.ErrNotExist) {
				err = nil
			}
		}
		return pkg.PackageName, err
	}, app.showExtensionError)
}
