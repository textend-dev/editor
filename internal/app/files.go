package app

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui/editor"
	"github.com/textend-dev/editor/internal/fileio"
	"github.com/textend-dev/editor/internal/text"
	"github.com/textend-dev/editor/locales"
)

// documentTitle 只翻译无路径文档的占位标题，保留用户文件名的原始拼写。
func documentTitle(doc *text.Document) string {
	if doc.Path == "" {
		return locales.TabUntitled()
	}
	return filepath.Base(doc.Path)
}

// loadDocument 打开文件和恢复草稿共用同一份编辑器设置，复用空白页时保留已挂载的状态。
func (app *App) loadDocument(doc *text.Document, content text.Content) {
	if doc.Editor == nil {
		doc.Editor = &editor.State{ScrollMargin: -1, TabSize: defaultTabSize}
		app.configureEditor(doc.Editor, app.settings.Current().Editor)
	}
	mode := app.fileLanguage(content.Path)
	doc.Load(content, mode.Language)

	if item := app.session.tabFor(doc); item != nil {
		app.bindServers(item.content.(*textPage), mode)
	}
}

// applyLineEnding 在行尾转换后刷新状态栏和标签。
func (app *App) applyLineEnding(doc *text.Document, ending string) {
	if doc != nil && doc.ConvertLineEndings(ending) {
		app.invalidateWindow()
	}
}

func (app *App) applyEncoding(window *mygo.Window, isSave bool, encodingID string) error {
	doc := app.session.activeDoc()

	if doc == nil || doc.Editor.ReadOnly {
		return nil
	}
	if isSave {
		return app.saveDocument(window, doc, encodingID)
	}
	if doc.Path == "" {
		if info, ok := text.FindEncoding(encodingID); ok {
			doc.SetEncodingPreset(info)
		}
		return nil
	}
	return app.reopen(window, doc, encodingID, locales.ErrorReopenWithEncoding())
}

// reopen 在后台解码，只替换用户请求时的正文版本。
func (app *App) reopen(window *mygo.Window, doc *text.Document, encoding, title string) error {
	queue := &app.session.files
	buffer := doc.Editor.Buffer
	version := buffer.Version()
	return queue.submit(func() error {
		// 连续重开时，前一次重开也会换掉正文。只阻止覆盖请求后留下的新草稿。
		if buffer != doc.Editor.Buffer || (version != buffer.Version() && doc.IsDirty()) {
			return nil
		}
		path, startVersion := doc.Path, buffer.Version()
		return queue.run(func() func() error {
			content, err := text.Read(path, encoding)
			return func() error {
				if !app.session.contains(doc) || doc.Path != path || buffer != doc.Editor.Buffer || startVersion != buffer.Version() {
					return nil
				}
				if err != nil {
					return app.showError(window, title, err)
				}
				doc.ResetEncoding(content)
				app.session.notify()
				return nil
			}
		})
	})
}

func (app *App) openFile(window *mygo.Window) error {
	path, err := app.dialogs.Open(mygo.OpenDialogOptions{Parent: app.parentWindow(window), Title: locales.DialogOpenFile()})

	if err != nil {
		return app.showError(window, locales.ErrorOpen(), err)
	}
	if path == "" {
		return nil
	}
	return app.openDocument(window, path, locales.ErrorOpen())
}

// openFiles 按顺序打开系统或拖放传入的文件。单个文件失败时提示错误，继续处理其余文件。
func (app *App) openFiles(workingDir string, args ...string) {
	if len(args) == 0 {
		return
	}
	app.closeOverlay()

	for _, arg := range args {
		path, err := resolveFilePath(arg, workingDir)

		if err != nil {
			_ = app.showError(app.window.native, locales.ErrorOpen(), err)
			continue
		}
		_ = app.openDocument(app.window.native, path, locales.ErrorOpen())
	}
}

// resolveFilePath 解析 Linux 桌面入口传入的文件 URL，相对路径以发起进程的目录为准。
func resolveFilePath(arg, workingDir string) (string, error) {
	if strings.HasPrefix(arg, "file://") {
		data, err := transfer.URLData(arg)

		if err != nil {
			return "", err
		}
		paths, err := data.Files()

		if err != nil || len(paths) != 1 {
			return "", fmt.Errorf("invalid local file URL: %q", arg)
		}
		return paths[0], nil
	}
	if workingDir != "" && !filepath.IsAbs(arg) {
		// 保留软链接后的 ..，稍后由 ResolveTarget 按文件系统的实际路径解析。
		return workingDir + string(os.PathSeparator) + arg, nil
	}
	return arg, nil
}

// openDocument 打开或聚焦一个路径，并统一注册文件监听。
func (app *App) openDocument(window *mygo.Window, path, errorTitle string) error {
	// 复用当前页时布局不变。发起打开时从分隔线取回焦点，避免异步读完后抢焦点。
	app.window.focusContent()
	return app.openAt(window, path, errorTitle, nil)
}

// openAt 打开成功后在目标文档执行定位，异步读取失败时保留原选区。
func (app *App) openAt(window *mygo.Window, path, errorTitle string, locate func(*text.Document)) error {
	queue := &app.session.files
	return queue.submit(func() error {
		target, err := fileio.ResolveTarget(path)

		if err != nil && target == "" {
			return app.showError(window, errorTitle, err)
		}
		finish := func(doc *text.Document) {
			app.extensions.bindSettings(doc, target, false)
			app.session.activate(doc)
			app.recordRecent(doc)
			app.session.watcher.add(doc)

			if locate != nil {
				locate(doc)
			}
		}
		if doc := app.session.byTarget(target); doc != nil {
			finish(doc)
			return nil
		}
		blank := app.session.activeDoc()
		return queue.run(func() func() error {
			content, err := text.Read(target, "")
			return func() error {
				if doc := app.session.byTarget(target); doc != nil {
					finish(doc)
					return nil
				}
				if err != nil {
					return app.showError(window, errorTitle, err)
				}
				finish(app.session.attach(content, blank))

				// 刚打开的正文可能已包含尚未送达的外部修改，之后的磁盘核对会判定内容相同。
				if entry := app.session.watcher.settings; entry != nil && fileio.SameTarget(target, entry.path) {
					app.reloadSettings()
				}
				return nil
			}
		})
	})
}

// recordRecent 只记录用户主动打开或另存的文件。历史写入失败不影响文件操作。
func (app *App) recordRecent(doc *text.Document) {
	if _, isSettings := app.documentTarget(doc); isSettings {
		return
	}
	if err := app.addRecentDocument(doc.Path); err != nil {
		log.Printf("textend: record recent document: %v", err)
	}
}

func (app *App) detectActiveEncoding(window *mygo.Window) error {
	doc := app.session.activeDoc()

	if doc == nil || doc.Path == "" || doc.Editor.ReadOnly {
		return nil
	}
	return app.reopen(window, doc, "", locales.ErrorDetectEncoding())
}

func (app *App) parentWindow(window *mygo.Window) *mygo.Window {
	if window != nil {
		return window
	}
	return app.window.native
}

// showError 显示原生错误对话框，并返回原错误。
func (app *App) showError(window *mygo.Window, title string, err error) error {
	if app.dialogs != nil {
		_ = app.dialogs.Error(app.parentWindow(window), title, err)
	}
	return err
}
