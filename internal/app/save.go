package app

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/internal/text"
	"github.com/textend-dev/editor/locales"
)

func (app *App) saveActive(window *mygo.Window) error {
	doc := app.session.activeDoc()

	if doc == nil || doc.Editor.ReadOnly {
		return nil
	}
	return app.saveDocument(window, doc, "")
}

func (app *App) saveActiveAs(window *mygo.Window) error {
	doc := app.session.activeDoc()

	if doc == nil {
		return nil
	}
	return app.saveDocumentAs(window, doc, "")
}

// saveDocument 首次保存选定目标后，后续普通保存等待该文档登记路径。
func (app *App) saveDocument(window *mygo.Window, doc *text.Document, encodingID string) error {
	if doc.Path == "" || doc.Editor.ReadOnly {
		item := app.session.tabFor(doc)

		if item == nil {
			return nil
		}
		if item.content.(*textPage).pendingSaveAs == 0 {
			return app.saveDocumentAs(window, doc, encodingID)
		}
	}
	return app.queueSave(window, doc, "", encodingID)
}

// chooseSavePath 让用户为当前文档选择保存位置，取消时返回空路径。
func (app *App) chooseSavePath(window *mygo.Window, item *tab) (string, error) {
	app.session.focus(item)
	defaultPath := item.document().Path

	if defaultPath == "" {
		defaultPath = "Untitled.txt"

		if home, err := os.UserHomeDir(); err == nil {
			defaultPath = filepath.Join(home, defaultPath)
		}
	}
	path, err := app.dialogs.Save(app.parentWindow(window), defaultPath)

	if err != nil {
		return "", app.showError(window, locales.ErrorSave(), err)
	}
	return path, nil
}

// saveDocumentAs 记录系统窗口确认的目标。选回原路径仍按另存写出新文件。
func (app *App) saveDocumentAs(window *mygo.Window, doc *text.Document, encodingID string) error {
	item := app.session.tabFor(doc)

	if item == nil || !doc.CanSaveAs() {
		return nil
	}
	// 系统保存窗口等待用户确认时，之前打开的文件可能读完。此时不能复用正在另存的空白页。
	var untitled *textPage

	if doc.Path == "" {
		untitled = item.content.(*textPage)
		untitled.pendingSaveAs++
	}
	path, err := app.chooseSavePath(window, item)

	if err == nil && path != "" {
		err = app.queueSave(window, doc, path, encodingID)

		if err == nil && untitled != nil {
			return app.session.files.submit(func() error {
				untitled.pendingSaveAs--
				return nil
			})
		}
	}
	if untitled != nil {
		untitled.pendingSaveAs--
	}
	return err
}

// saveRequest 固定发起操作时的正文和目标。保存期间仍可输入、撤销或切换标签。
type saveRequest struct {
	window     *mygo.Window
	doc        *text.Document
	snapshot   text.Snapshot
	encodingID string
	title      string
	path       string
	expected   os.FileInfo
	statErr    error
	isSaveAs   bool
}

// selectTarget 在系统窗口确认时记录目标版本。排队期间新出现的文件没有经过覆盖确认。
func (request *saveRequest) selectTarget(path string) error {
	target, err := fileio.ResolveTarget(path)

	if err != nil {
		return err
	}
	request.path = target
	request.isSaveAs = true
	request.expected, request.statErr = fileio.StatRegular(target)
	return nil
}

// queueSave 只提交请求。关闭流程等待保存完成后，按文档是否仍有改动决定能否关闭。
func (app *App) queueSave(window *mygo.Window, doc *text.Document, saveAsPath, encodingID string) error {
	request := saveRequest{window: window, doc: doc, title: locales.ErrorSave(), encodingID: encodingID}

	if saveAsPath != "" {
		if err := request.selectTarget(saveAsPath); err != nil {
			return app.showError(window, request.title, err)
		}
	} else if encodingID != "" {
		request.title = locales.ErrorSaveWithEncoding()
	}
	// 取快照时结束撤销分组，避免合并保存前和写盘期间的输入。
	bufferSnapshot := doc.Editor.Buffer.Snapshot()
	doc.Editor.Buffer.EndGroup()
	version := doc.ReloadVersion
	return app.session.files.submit(func() error {
		if !app.session.contains(doc) {
			return errDocumentNotOpen
		}
		if doc.ReloadVersion != version {
			return nil
		}
		// 首次另存未成功，排在它后面的普通保存没有可写回的路径。
		if !request.isSaveAs && doc.Path == "" {
			return nil
		}
		snapshot, err := doc.PrepareSave(bufferSnapshot, encodingID)

		if err != nil {
			return app.showError(window, request.title, err)
		}
		request.snapshot = snapshot

		if request.isSaveAs {
			return app.prepareSaveAs(request)
		}
		request.path = doc.Path
		return app.prepareSave(request)
	})
}

// prepareSaveAs 等前一次操作登记路径后再查找标签。目标已在别处打开时只聚焦。
func (app *App) prepareSaveAs(request saveRequest) error {
	other := app.session.byTarget(request.path)

	if other != nil && other != request.doc {
		app.session.activate(other)
		return nil
	}
	if request.statErr != nil && !errors.Is(request.statErr, os.ErrNotExist) {
		return app.showError(request.window, request.title, request.statErr)
	}
	if other == nil {
		return app.writeSnapshot(request)
	}
	return app.prepareSave(request)
}

// prepareSave 按标签原路径核对磁盘正文。原路径变成软链接时，另存仍写入用户确认的实际目标。
func (app *App) prepareSave(request saveRequest) error {
	doc := request.doc
	path, encoding, baseline := doc.Path, doc.Encoding, doc.Stamp
	// 轮到本次保存时，只有快照仍是当前版本才能直接用 MyGo 的修改标记。
	isOrdinary := !request.isSaveAs && request.encodingID == ""
	isCurrent := doc.Editor.Buffer.Version() == request.snapshot.Text.Version()
	isUnchanged := isOrdinary && isCurrent && !doc.IsDirty()
	read := app.session.watcher.readDiskVersion
	return app.session.files.run(func() func() error {
		version, err := read(path, encoding)

		if err == nil && isOrdinary && !isCurrent {
			isUnchanged = version.stamp.MatchesText(request.snapshot.Text)
		}
		return func() error {
			if doc.Path != path || doc.Stamp != baseline || !app.session.contains(doc) {
				return nil
			}
			if err != nil {
				return app.saveUnavailable(request, err)
			}
			// 另存即使选回原路径，也只能替换系统窗口确认时的那份文件。
			if !request.isSaveAs {
				request.expected = version.info
			}
			result, err := app.reconcileDiskChange(request.window, doc, path, version)

			if err != nil || result == diskCheckStopSave {
				return err
			}
			if result == diskCheckSynced {
				// 核对期间的输入已与磁盘一致，撤销应能回到这份正文。
				doc.Editor.Buffer.EndGroup()

				if isOrdinary {
					return nil
				}
				request.snapshot.Text = doc.Editor.Buffer.Snapshot()
			}
			if request.encodingID == "" {
				request.snapshot.BOM = baseline.SaveBOMAfter(version.stamp, request.snapshot.BOM)

				if isUnchanged && request.snapshot.BOM == doc.Stamp.HasBOM {
					app.session.watcher.add(doc)
					return nil
				}
			}
			return app.writeSnapshot(request)
		}
	})
}

// saveUnavailable 在普通保存中沿用原有的文件提示。已确认的另存允许替换只读文件。
func (app *App) saveUnavailable(request saveRequest, err error) error {
	switch {
	case request.isSaveAs && (isDiskFileMissing(err) || errors.Is(err, os.ErrPermission)):
		return app.writeSnapshot(request)
	case isDiskFileMissing(err):
		// 补选路径仍是同一次保存，沿用原快照，不能重新排到后续保存之后。
		path, err := app.chooseSavePath(request.window, app.session.tabFor(request.doc))

		if err != nil || path == "" {
			return err
		}
		if err := request.selectTarget(path); err != nil {
			return app.showError(request.window, request.title, err)
		}
		return app.prepareSaveAs(request)
	case errors.Is(err, os.ErrPermission):
		app.applyDiskAccessFailure(request.doc, err)
		return app.showFileAccessWarning(request.window, request.doc)
	default:
		return app.showError(request.window, request.title, err)
	}
}

// writeSnapshot 在后台写盘并核对其他路径的文件身份。另存替换目标后不会改变其他目录项。
func (app *App) writeSnapshot(request saveRequest) error {
	doc := request.doc
	var paths []string

	if !request.isSaveAs {
		for item := range app.session.layout.all {
			if other := item.document(); other != nil && other != doc && other.Path != "" {
				paths = append(paths, other.Path)
			}
		}
	}

	return app.session.files.run(func() func() error {
		stamp, err := request.snapshot.Write(request.path, request.isSaveAs, request.expected)
		linked := paths[:0]

		if err == nil {
			for _, path := range paths {
				if info, err := fileio.StatRegular(path); err == nil && os.SameFile(request.expected, info) {
					linked = append(linked, path)
				}
			}
		}
		return func() error {
			if err != nil {
				return app.showError(request.window, request.title, err)
			}
			target := app.session.tabFor(doc)

			if target == nil {
				return nil
			}
			page := target.content.(*textPage)
			doc.Commit(request.path, request.snapshot, stamp)

			if request.isSaveAs {
				page.manualMode = nil
				app.bindLanguage(page)
				app.recordRecent(doc)
			}
			page.binding.Saved(request.snapshot.Text)
			app.session.watcher.add(doc)
			app.onDocumentSynced(doc)
			app.session.notify()

			for _, path := range linked {
				if other := app.session.byStoredPath(path); other != nil {
					app.handleDiskChange(other, path)
				}
			}
			return nil
		}
	})
}
