package app

import (
	"errors"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/locales"
)

type closeChoice uint8

const (
	closeCancel closeChoice = iota
	closeSave
	closeDontSave
)

type fileReadChoice uint8

const (
	fileReadKeepOpen fileReadChoice = iota
	fileReadSaveAs
	fileReadCloseTab
)

// diskChangeChoice 表示磁盘内容的比较结果或用户选择。
type diskChangeChoice uint8

const (
	diskChangeKeepChanges diskChangeChoice = iota
	diskChangeReload
	diskChangeAlreadyMatched
	diskChangeNeedsConfirmation
)

// dialogs 隔离原生对话框，测试可以注入自己的实现。
type dialogs interface {
	Open(options mygo.OpenDialogOptions) (string, error)
	Confirm(options mygo.MessageOptions) (mygo.MessageResult, error)
	Save(parent *mygo.Window, defaultPath string) (string, error)
	ConfirmClose(parent *mygo.Window, name string) (closeChoice, error)
	ConfirmDiskChange(parent *mygo.Window, name string) (diskChangeChoice, error)
	ConfirmFileReadFailure(parent *mygo.Window, name string, isMissing, hasContents bool) (fileReadChoice, error)
	ShowSettingsError(title string, settingsErr error, isRestoreAvailable bool) (bool, error)
	ShowUpdate(parent *mygo.Window, current, latest string) (bool, error)
	Error(parent *mygo.Window, title string, err error) error
}

type nativeDialogs struct{}

// Confirm 显示系统确认对话框，使用调用方定义的按钮与默认选择。
func (nativeDialogs) Confirm(options mygo.MessageOptions) (mygo.MessageResult, error) {
	return mygo.Dialog.Message(options)
}

// Open 选择单个文件或目录，取消时返回空路径。
func (nativeDialogs) Open(options mygo.OpenDialogOptions) (string, error) {
	paths, err := mygo.Dialog.Open(options)

	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

// Save 选择保存路径，取消时返回空路径。
func (nativeDialogs) Save(parent *mygo.Window, defaultPath string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Parent:      parent,
		Title:       locales.DialogSaveAsTitle(),
		DefaultPath: defaultPath,
	})
}

// ConfirmClose 询问用户要保存、放弃修改还是取消关闭。
func (nativeDialogs) ConfirmClose(parent *mygo.Window, name string) (closeChoice, error) {
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent:             parent,
		Type:               mygo.MessageWarning,
		Title:              locales.DialogSaveChangesTitle(),
		Message:            locales.DialogSaveChanges(name),
		Buttons:            []string{locales.DialogSave(), locales.DialogDontSave(), locales.DialogCancel()},
		DefaultButton:      0,
		CancelButton:       2,
		DestructiveButtons: []int{1},
	})
	if err != nil {
		return closeCancel, err
	}
	switch result.Button {
	case 0:
		return closeSave, nil
	case 1:
		return closeDontSave, nil
	default:
		return closeCancel, nil
	}
}

// ConfirmDiskChange 询问用户要重新加载磁盘内容还是保留本地修改。
func (nativeDialogs) ConfirmDiskChange(parent *mygo.Window, name string) (diskChangeChoice, error) {
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent:        parent,
		Type:          mygo.MessageWarning,
		Title:         locales.DialogFileChangedTitle(),
		Message:       locales.DialogFileChanged(name),
		Buttons:       []string{locales.DialogReload(), locales.DialogKeepChanges()},
		DefaultButton: 0,
		CancelButton:  1,
	})
	if err != nil || result.Button != 0 {
		return diskChangeKeepChanges, err
	}
	return diskChangeReload, nil
}

// ConfirmFileReadFailure 在文件缺失或权限不足时，根据可用正文提供另存或关闭。
func (nativeDialogs) ConfirmFileReadFailure(parent *mygo.Window, name string, isMissing, hasContents bool) (fileReadChoice, error) {
	options := mygo.MessageOptions{
		Parent:  parent,
		Type:    mygo.MessageWarning,
		Title:   locales.DialogReadOnlyTitle(),
		Message: locales.DialogReadOnly(name),
		Detail:  locales.DialogNoFileContents(),
		Buttons: []string{locales.DialogCloseTab(), locales.DialogKeepOpen()},
	}
	if isMissing {
		options.Title = locales.DialogFileNotFoundTitle()
		options.Message = locales.DialogFileNotFound(name)
	}
	action := fileReadCloseTab

	if hasContents {
		options.Detail = locales.DialogSaveCopy()
		options.Buttons[0] = locales.DialogSaveAs()
		action = fileReadSaveAs
	}
	actionIndex, keepOpenIndex := 0, 1

	if runtime.GOOS == "darwin" {
		// AppKit 从右向左放置 NSAlert 按钮，让“保持打开”仍位于右侧。
		options.Buttons[0], options.Buttons[1] = options.Buttons[1], options.Buttons[0]
		actionIndex, keepOpenIndex = keepOpenIndex, actionIndex
	}
	options.DefaultButton = keepOpenIndex
	options.CancelButton = keepOpenIndex
	result, err := mygo.Dialog.Message(options)

	if err != nil || result.Button != actionIndex {
		return fileReadKeepOpen, err
	}
	return action, nil
}

// ShowSettingsError 显示独立的启动错误提示，并返回用户是否选择恢复配置。
func (nativeDialogs) ShowSettingsError(title string, settingsErr error, isRestoreAvailable bool) (bool, error) {
	options := mygo.MessageOptions{
		Type:    mygo.MessageError,
		Title:   "Textend",
		Message: title,
		Detail:  settingsErr.Error(),
		Buttons: []string{locales.DialogQuit()},
	}
	if runtime.GOOS == "darwin" {
		// 独立的 AppKit 警告框会显示应用图标。
		options.Type = mygo.MessageWarning
	}
	if isRestoreAvailable {
		options.Detail += "\n\n" + locales.DialogRestoreDefaultsWarning()
		options.Buttons = append(options.Buttons, locales.DialogRestoreDefaults())
		options.DestructiveButtons = []int{1}
	}
	result, err := mygo.Dialog.Message(options)
	return err == nil && isRestoreAvailable && result.Button == 1, err
}

// ShowUpdate 展示检查结果，只有用户选择查看发布页时才返回 true。
func (nativeDialogs) ShowUpdate(parent *mygo.Window, current, latest string) (bool, error) {
	options := updateMessage(current, latest)
	options.Parent = parent
	result, err := mygo.Dialog.Message(options)
	return err == nil && len(options.Buttons) > 1 && result.Button == 0, err
}

// Error 只返回对话框本身的错误。
func (nativeDialogs) Error(parent *mygo.Window, title string, err error) error {
	options := errorMessage(title, err)
	options.Parent = parent
	_, dialogErr := mygo.Dialog.Message(options)
	return dialogErr
}

// macOS 在 Message 非空时不显示 Title，错误摘要和技术详情分别放在正文和说明中。
func errorMessage(summary string, err error) mygo.MessageOptions {
	var detail string

	if recovery, ok := errors.AsType[*fileio.RecoveryError](err); ok {
		detail = locales.DialogRecoveryFailed(recovery.Path, recovery.BackupPath) + "\n\n" + recovery.Err.Error()
	} else {
		detail = err.Error()
	}
	return mygo.MessageOptions{
		Type:    mygo.MessageError,
		Title:   "Textend",
		Message: summary,
		Detail:  detail,
		Buttons: []string{locales.DialogOk()},
	}
}
