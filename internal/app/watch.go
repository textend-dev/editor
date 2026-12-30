package app

import (
	"errors"
	"os"

	"github.com/egoist/mygo"
	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/internal/text"
	"github.com/textend-dev/editor/locales"
)

// fileWatcher 让会话中的文档和应用设置共享父目录监听。
type fileWatcher struct {
	onChange         func(*text.Document, string)
	entries          map[*text.Document]*watchEntry
	settings         *watchEntry
	directoryWatches map[string]*directoryWatch
	watchFile        watchFunc
	readFile         func(string) ([]byte, error)
}

func newFileWatcher(onChange func(*text.Document, string)) fileWatcher {
	return fileWatcher{
		onChange:         onChange,
		entries:          make(map[*text.Document]*watchEntry),
		directoryWatches: make(map[string]*directoryWatch),
		readFile:         os.ReadFile,
	}
}

type watchFunc func(path string, onChange func()) (stop func(), err error)

type watchEntry struct {
	document *text.Document
	path     string
	onChange func()
	stop     func()
}

// close 释放已启动的监听。启动期间被替换的订阅由注册方在返回时释放。
func (entry *watchEntry) close() {
	if entry != nil && entry.stop != nil {
		entry.stop()
	}
}

// diskVersion 是一次磁盘读取取得的正文和对应指纹。
type diskVersion struct {
	info  os.FileInfo
	text  string
	stamp text.Stamp
}

// diskCheckResult 表示保存前核对后如何继续。
type diskCheckResult uint8

const (
	diskCheckUnchanged diskCheckResult = iota
	diskCheckSynced
	diskCheckStopSave
)

// subscribeSettings 在恢复会话前订阅，关闭文档和重建会话都保留这份监听。
func (watcher *fileWatcher) subscribeSettings(path string, onChange func(), watchRoot string) error {
	entry := &watchEntry{path: path, onChange: onChange}
	watcher.settings = entry
	err := watcher.start(entry, watchRoot)

	if watcher.settings != entry {
		entry.close()
	} else if err != nil || entry.stop == nil {
		watcher.stopSettings()
	}
	return err
}

func (watcher *fileWatcher) stopSettings() {
	watcher.settings.close()
	watcher.settings = nil
}

func (watcher *fileWatcher) start(entry *watchEntry, watchRoot string) (err error) {
	if watcher.watchFile == nil {
		entry.stop, err = watcher.watchNativeFile(entry, watchRoot)
	} else {
		entry.stop, err = watcher.watchFile(entry.path, entry.onChange)
	}
	return err
}

// add 监听文档路径。另存为改变路径后，先建立新监听，再释放旧监听。
func (watcher *fileWatcher) add(doc *text.Document) {
	watcher.subscribe(doc, "")
}

// subscribe 从指定祖先重新监听时，还会用正文补查重新注册前的改动。
func (watcher *fileWatcher) subscribe(doc *text.Document, watchRoot string) {
	if doc == nil || doc.Path == "" {
		return
	}
	path := doc.Path
	previous := watcher.entries[doc]

	if previous != nil && previous.path == path {
		return
	}
	if watchRoot != "" {
		defer watcher.onChange(doc, path)
	}
	if watcher.settings != nil && fileio.SameTarget(path, watcher.settings.path) {
		watcher.remove(doc)
	} else {
		// WatchFiles 等待初始快照时会分发主线程事件。先记录订阅，避免重入时重复启动。
		entry := &watchEntry{document: doc, path: path, onChange: func() { watcher.onChange(doc, path) }}
		watcher.entries[doc] = entry
		err := watcher.start(entry, watchRoot)
		previous.close()

		if watcher.entries[doc] != entry {
			entry.close()
			return
		}
		if err != nil || entry.stop == nil || doc.Path != path {
			watcher.remove(doc)
			return
		}
	}
	if watchRoot != "" {
		return
	}
	// MyGo 的初始快照不发送事件。这里只核对大小和修改时间，避免每次打开都读两遍全文。
	// 保留这两项的改写可能暂时漏检，保存前仍会核对磁盘正文。
	switch info, err := fileio.StatRegular(path); {
	case err == nil && (doc.Missing || !doc.Stamp.SameTimeAndSize(info)),
		isDiskFileMissing(err) && !doc.Missing,
		errors.Is(err, os.ErrPermission) && !doc.Editor.ReadOnly:
		watcher.onChange(doc, path)
	}
}

func (watcher *fileWatcher) remove(doc *text.Document) {
	entry := watcher.entries[doc]
	delete(watcher.entries, doc)
	entry.close()
}

func (watcher *fileWatcher) close() {
	for doc := range watcher.entries {
		watcher.remove(doc)
	}
}

// isDiskFileMissing 报告路径上是否已没有标签要读取的普通文件。
func isDiskFileMissing(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, fileio.ErrNotRegularFile)
}

// readDiskVersion 检查原文件仍能读写，再以文档当前编码解码正文。
func (watcher *fileWatcher) readDiskVersion(path, encodingID string) (diskVersion, error) {
	info, err := fileio.CheckAccess(path)

	if err != nil {
		return diskVersion{info: info}, err
	}
	return watcher.readDiskVersionWithInfo(path, encodingID, info)
}

// readDiskVersionWithInfo 读取已检查的普通文件，保留实际的编码标记和磁盘基线。
func (watcher *fileWatcher) readDiskVersionWithInfo(path, encodingID string, info os.FileInfo) (diskVersion, error) {
	data, err := watcher.readFile(path)

	if err != nil {
		return diskVersion{info: info}, err
	}
	body, hasBOM, err := text.Decode(encodingID, data)

	if err != nil {
		return diskVersion{info: info}, err
	}
	return diskVersion{info: info, text: body, stamp: text.NewStamp(info, body, hasBOM)}, nil
}

// handleDiskChange 处理监听发现的磁盘变化，区分文件缺失与权限不足。
func (app *App) handleDiskChange(doc *text.Document, path string) {
	queue := &app.session.files
	_ = queue.submit(func() error {
		if doc.Path != path || !app.session.contains(doc) {
			return nil
		}
		encoding := doc.Encoding
		read := app.session.watcher.readDiskVersion
		return queue.run(func() func() error {
			version, err := read(path, encoding)
			return func() error {
				if doc.Path != path || !app.session.contains(doc) {
					return nil
				}
				if err != nil {
					app.applyDiskAccessFailure(doc, err)
					err = app.showFileAccessWarning(app.window.native, doc)
					return err
				}
				_, err = app.reconcileDiskChange(app.window.native, doc, path, version)
				return err
			}
		})
	})
}

// applyDiskAccessFailure 共用监听与激活检查的文件状态更新，保留已有正文。
func (app *App) applyDiskAccessFailure(doc *text.Document, err error) {
	switch {
	case isDiskFileMissing(err):
		doc.DiskChangePending = false

		if doc.Missing {
			return
		}
		doc.Missing = true
		doc.SetAccessLocked(false)
		doc.HasPendingAccessWarning = !doc.HasFileContents()
		app.updateSaveMenu()
		app.invalidateWindow()
	case errors.Is(err, os.ErrPermission):
		doc.DiskChangePending = false
		app.lockFileAccess(doc)
	}
}

// reconcileDiskChange 共用于文件监听和保存前核对，返回本次保存能否继续。
func (app *App) reconcileDiskChange(window *mygo.Window, doc *text.Document, path string, version diskVersion) (diskCheckResult, error) {
	app.clearDiskUnavailable(doc)

	if doc.Stamp.Hash == version.stamp.Hash {
		doc.DiskChangePending = false
		hasBOM := doc.BOM
		doc.SyncDiskStamp(version.stamp)

		if doc.BOM != hasBOM {
			app.invalidateWindow()
		}
		return diskCheckUnchanged, nil
	}

	choice := classifyDiskChange(doc.IsDirty(), version.text, func() string {
		return text.WithLineEndings(doc.Editor.Buffer)
	})
	result := diskCheckSynced

	if choice == diskChangeNeedsConfirmation {
		result = diskCheckStopSave
		doc.DiskChangePending = true

		if app.window.isFileDialogOpen || !app.canShowFileDialog(doc) {
			return result, nil
		}
		app.window.isFileDialogOpen = true

		defer func() { app.window.isFileDialogOpen = false }()
		baseline := doc.Stamp
		var err error
		choice, err = app.dialogs.ConfirmDiskChange(app.parentWindow(window), documentTitle(doc))

		if doc.Path != path || !app.session.contains(doc) {
			return result, nil
		}
		if err == nil && choice == diskChangeReload {
			// 弹窗期间文件可能已再次写入。以确认之后的读盘结果为准。
			version, err = app.session.watcher.readDiskVersion(path, doc.Encoding)

			if errors.Is(err, os.ErrPermission) {
				app.window.isFileDialogOpen = false
				app.applyDiskAccessFailure(doc, err)
				err = app.showFileAccessWarning(window, doc)
				return result, err
			}
		} else if doc.Stamp != baseline || doc.Missing || doc.Editor.ReadOnly {
			return result, nil
		}
		if err != nil {
			if app.canShowFileDialog(doc) {
				_ = app.showError(window, locales.ErrorResolveFileChange(), err)
			}
			return result, err
		}
		app.clearDiskUnavailable(doc)
	}
	app.acceptDiskChange(doc, version.text, version.stamp, choice)
	return result, nil
}

// clearDiskUnavailable 在确认文件可读写后恢复标签的可用状态。
func (app *App) clearDiskUnavailable(doc *text.Document) {
	if doc.Missing || doc.Editor.ReadOnly {
		doc.Missing = false
		doc.HasPendingAccessWarning = false
		doc.SetAccessLocked(false)
		app.updateSaveMenu()
		app.invalidateWindow()
	}
}

// classifyDiskChange 为监听和会话恢复判断新的磁盘版本是否需要确认。
func classifyDiskChange(isDirty bool, diskText string, currentText func() string) diskChangeChoice {
	if !isDirty {
		return diskChangeReload
	}
	if currentText() == diskText {
		return diskChangeAlreadyMatched
	}
	return diskChangeNeedsConfirmation
}

// lockFileAccess 将权限错误反映到现有标签和编辑器，保留正文与草稿。
func (app *App) lockFileAccess(doc *text.Document) {
	if !doc.Editor.ReadOnly {
		doc.Missing = false
		doc.SetAccessLocked(true)
		app.updateSaveMenu()
		app.invalidateWindow()
	}
}

// canShowFileDialog 要求文件所在的标签和窗口同时激活。
func (app *App) canShowFileDialog(doc *text.Document) bool {
	return !app.isQuitting && app.session.activeDoc() == doc && app.window.hasFocus()
}

// checkActiveFile 在标签或窗口激活时复查文件状态并处理待显示的提示。
func (app *App) checkActiveFile() {
	if app.hasPendingSettingsError && app.window.hasFocus() {
		app.reloadSettings()
	}
	doc := app.session.activeDoc()

	if doc == nil || doc.Path == "" || app.window.isFileDialogOpen || !app.canShowFileDialog(doc) {
		return
	}
	if doc.DiskChangePending {
		app.handleDiskChange(doc, doc.Path)
		return
	}
	// MyGo 的 WatchFiles 不报告纯权限变化，例如单独执行 chmod。
	// 切回窗口、激活标签或保存时重新检查权限。
	// MyGo 提供元数据事件后，权限变化也可由目录监听触发复查。
	// https://github.com/egoist/mygo/blob/beea32641a893b65b0b4091575ce8a3039fbfae2/watch.go#L21-L26
	// https://github.com/egoist/mygo/blob/beea32641a893b65b0b4091575ce8a3039fbfae2/watch_test.go#L1412-L1430
	if _, err := fileio.CheckAccess(doc.Path); err != nil {
		app.applyDiskAccessFailure(doc, err)
	} else if doc.Editor.ReadOnly || doc.Missing {
		app.handleDiskChange(doc, doc.Path)
		return
	}
	app.showFileAccessWarning(app.window.native, doc)
}

// showFileAccessWarning 只为活动标签显示一次原生提示，并返回另存为的结果。
func (app *App) showFileAccessWarning(window *mygo.Window, doc *text.Document) error {
	if app.window.isFileDialogOpen || !doc.HasPendingAccessWarning || !app.canShowFileDialog(doc) {
		return nil
	}
	doc.HasPendingAccessWarning = false
	path := doc.Path
	hasContents := doc.HasFileContents()
	app.window.isFileDialogOpen = true
	choice, err := app.dialogs.ConfirmFileReadFailure(app.parentWindow(window), documentTitle(doc), doc.Missing, hasContents)
	app.window.isFileDialogOpen = false

	if err != nil || doc.Path != path || (!doc.Missing && !doc.Editor.ReadOnly) || !app.session.contains(doc) {
		return err
	}
	switch choice {
	case fileReadSaveAs:
		return app.saveDocumentAs(window, doc, "")
	case fileReadCloseTab:
		if !doc.HasFileContents() {
			return app.closeTab(window, app.session.tabFor(doc))
		}
	}
	return nil
}

// acceptDiskChange 接受磁盘基线和 BOM，按选择重载正文或保留草稿。
func (app *App) acceptDiskChange(doc *text.Document, diskText string, diskStamp text.Stamp, choice diskChangeChoice) {
	switch choice {
	case diskChangeReload:
		// 更新磁盘基线前区分真实空文件与空占位。首次读到正文时，空占位不进入撤销历史。
		if doc.HasFileContents() {
			doc.ReloadText(diskText)
		} else {
			doc.Editor.Buffer.Reset(diskText)
		}
	case diskChangeAlreadyMatched, diskChangeKeepChanges:
		// 系统确认框等待期间，正文可能已变。
		doc.IsMarkedDirty = choice == diskChangeKeepChanges && text.WithLineEndings(doc.Editor.Buffer) != diskText

		if !doc.IsMarkedDirty {
			doc.Editor.Buffer.MarkSaved()
		}
	}
	doc.SyncDiskStamp(diskStamp)
	doc.DiskChangePending = false

	if !doc.IsMarkedDirty {
		app.onDocumentSynced(doc)
	}
	app.invalidateWindow()
}

// invalidateWindow 通知界面读取最新的文档和设置。
func (app *App) invalidateWindow() {
	app.window.revision.Update(func(revision uint64) uint64 { return revision + 1 })
}
