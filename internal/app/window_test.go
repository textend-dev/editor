package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/text"
)

type fakeDialogs struct {
	openOptions               mygo.OpenDialogOptions
	confirmOptions            mygo.MessageOptions
	confirmResult             mygo.MessageResult
	openPath                  string
	savePath                  string
	saveDefaultPath           string
	beforeSave                func()
	beforeClose               func(string)
	closeChoices              []closeChoice
	diskChangeChoices         []diskChangeChoice
	diskChangePrompts         int
	diskChangeError           error
	fileReadPrompts           []bool
	fileReadChoice            fileReadChoice
	settingsRestorePrompts    []bool
	isSettingsRestoreSelected bool
	updatePrompts             []string
	errors                    []string
}

// Open 返回测试预设的打开路径。
func (dialogs *fakeDialogs) Open(options mygo.OpenDialogOptions) (string, error) {
	dialogs.openOptions = options
	return dialogs.openPath, nil
}

// Confirm 记录确认内容并返回预设选择。
func (dialogs *fakeDialogs) Confirm(options mygo.MessageOptions) (mygo.MessageResult, error) {
	dialogs.confirmOptions = options
	return dialogs.confirmResult, nil
}

// Save 记录建议路径，允许测试模拟另存窗口打开期间的变化。
func (dialogs *fakeDialogs) Save(_ *mygo.Window, defaultPath string) (string, error) {
	dialogs.saveDefaultPath = defaultPath

	if dialogs.beforeSave != nil {
		dialogs.beforeSave()
	}
	return dialogs.savePath, nil
}

// ConfirmClose 按顺序返回预设的关闭选项，未指定时取消关闭。
func (dialogs *fakeDialogs) ConfirmClose(_ *mygo.Window, name string) (closeChoice, error) {
	if dialogs.beforeClose != nil {
		dialogs.beforeClose(name)
	}
	if len(dialogs.closeChoices) == 0 {
		return closeCancel, nil
	}
	choice := dialogs.closeChoices[0]
	dialogs.closeChoices = dialogs.closeChoices[1:]
	return choice, nil
}

// ConfirmDiskChange 记录磁盘冲突提示，按顺序返回预设的选择。
func (dialogs *fakeDialogs) ConfirmDiskChange(*mygo.Window, string) (diskChangeChoice, error) {
	dialogs.diskChangePrompts++

	if dialogs.diskChangeError != nil {
		return diskChangeKeepChanges, dialogs.diskChangeError
	}
	if len(dialogs.diskChangeChoices) == 0 {
		return diskChangeKeepChanges, nil
	}
	choice := dialogs.diskChangeChoices[0]
	dialogs.diskChangeChoices = dialogs.diskChangeChoices[1:]
	return choice, nil
}

// ConfirmFileReadFailure 记录提示时文档是否有可用正文。
func (dialogs *fakeDialogs) ConfirmFileReadFailure(_ *mygo.Window, _ string, _ bool, hasContents bool) (fileReadChoice, error) {
	dialogs.fileReadPrompts = append(dialogs.fileReadPrompts, hasContents)
	return dialogs.fileReadChoice, nil
}

// ShowSettingsError 记录设置错误，并模拟用户是否选择恢复默认值。
func (dialogs *fakeDialogs) ShowSettingsError(_ string, _ error, isRestoreAvailable bool) (bool, error) {
	dialogs.settingsRestorePrompts = append(dialogs.settingsRestorePrompts, isRestoreAvailable)
	return isRestoreAvailable && dialogs.isSettingsRestoreSelected, nil
}

// ShowUpdate 记录显示的版本并关闭提示。
func (dialogs *fakeDialogs) ShowUpdate(_ *mygo.Window, _, latest string) (bool, error) {
	dialogs.updatePrompts = append(dialogs.updatePrompts, latest)
	return false, nil
}

// Error 保留错误标题和内容供测试核对。
func (dialogs *fakeDialogs) Error(_ *mygo.Window, title string, err error) error {
	dialogs.errors = append(dialogs.errors, title+": "+err.Error())
	return nil
}

type fakeWatcherHub struct {
	callbacks map[string]func()
	unwatched map[string]int
}

// newFakeWatcherHub 创建可手动投递文件事件的测试监听器。
func newFakeWatcherHub() *fakeWatcherHub {
	return &fakeWatcherHub{
		callbacks: make(map[string]func()),
		unwatched: make(map[string]int),
	}
}

// watch 记录路径回调，并返回用于核对取消订阅次数的函数。
func (hub *fakeWatcherHub) watch(path string, onChange func()) (func(), error) {
	hub.callbacks[path] = onChange
	return func() {
		hub.unwatched[path]++
		delete(hub.callbacks, path)
	}, nil
}

// notify 向指定路径投递一次文件变化事件，未注册监听时使测试失败。
func (hub *fakeWatcherHub) notify(t *testing.T, path string) {
	t.Helper()
	callback := hub.callbacks[path]

	if callback == nil {
		t.Fatalf("no active watcher for %q", path)
	}
	callback()
}

// newTestApp 使用临时目录和模拟对话框创建测试应用。
func newTestApp(t *testing.T) (*App, *fakeDialogs) {
	t.Helper()
	app := New()
	dialogs := &fakeDialogs{}
	app.dialogs = dialogs
	app.addRecentDocument = func(string) error { return nil }
	app.session.watcher.watchFile = newFakeWatcherHub().watch
	t.Cleanup(app.session.watcher.close)
	app.setDataDir(t.TempDir())

	if err := os.Mkdir(filepath.Dir(app.settings.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	app.ensureTab()
	return app, dialogs
}

// TestOpenRecentMenu 验证打开文件命令后紧跟原生最近文件子菜单。
func TestOpenRecentMenu(t *testing.T) {
	app, _ := newTestApp(t)

	for _, menu := range app.menu().Items() {
		if menu.Label != "File" {
			continue
		}
		for index, item := range menu.Submenu {
			if item.Role == mygo.RoleOpenRecent && index > 0 && menu.Submenu[index-1].ID == openFileMenuID {
				return
			}
		}
	}
	t.Fatal("expected Open Recent after Open File")
}

// TestReadOnlyTabSaveMenu 验证只读标签的保存与另存菜单状态。
func TestReadOnlyTabSaveMenu(t *testing.T) {
	app, _ := newTestApp(t)
	content := text.Content{
		Encoding:     "UTF-8",
		Path:         filepath.Join(t.TempDir(), "locked.txt"),
		AccessLocked: true,
	}
	doc, err := restoreTestDocument(app.session, content, "locked-tab")

	if err != nil {
		t.Fatal(err)
	}
	menu := app.menu()

	for _, id := range []string{saveMenuID, saveAsMenuID} {
		if item := menu.ItemByID(id); item == nil || item.IsEnabled() {
			t.Errorf("%s should be disabled on a read-only tab without contents", id)
		}
	}
	// 已读到的空文件可以另存，恢复时从未读到正文的空标签不可以。
	doc.Stamp = text.NewStamp(nil, "", false)

	if item := app.menu().ItemByID(saveAsMenuID); item == nil || !item.IsEnabled() {
		t.Fatal("Save As should be enabled on a read-only tab with cached contents")
	}
}

// TestSidebarKeepsEditorFocused 验证侧栏空白区、活动标签和新建按钮都保留编辑器焦点。
func TestSidebarKeepsEditorFocused(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Frame()
	editor := app.session.activeDoc().Editor

	if !editor.Focused() {
		t.Fatal("editor should be focused initially")
	}
	tester.ClickAt(ui.Point{X: 40, Y: 300})

	if !editor.Focused() {
		t.Error("clicking empty sidebar area lost editor focus")
	}
	for _, label := range []string{"Untitled", "New Tab"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		if !editor.Focused() {
			t.Errorf("clicking %q lost editor focus", label)
		}
	}
}

// TestClickingOtherAreasKeepsEditorFocused 验证静态状态项和状态栏空白区都保留正文焦点。
func TestClickingOtherAreasKeepsEditorFocused(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)

	for _, label := range []string{"Ln 1, Col 1", "Spaces: 2"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		if !app.session.activeDoc().Editor.Focused() {
			t.Fatalf("clicking %q lost editor focus", label)
		}
	}
	tester.ClickAt(ui.Point{X: 200, Y: 585})
	tester.Type("中文")

	if got := app.session.activeDoc().Editor.Buffer.String(); got != "中文" {
		t.Fatalf("typing after clicking the empty status area produced %q", got)
	}
}

// TestTabMenuKeepsFindFocus 验证退出标签菜单后，输入仍进入查找框。
func TestTabMenuKeepsFindFocus(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	t.Cleanup(tester.Close)
	tester.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tester.Type("find")
	tester.Key(0, ui.KeyEnter)

	if err := tester.RightClick("Untitled"); err != nil {
		t.Fatal(err)
	}
	tester.CloseMenu()
	tester.Type("needle")
	editor := app.session.activeDoc().Editor

	if editor.FindQuery().Text != "needle" || editor.Buffer.Len() != 0 {
		t.Fatal("typing after dismissing the tab menu should stay in the find field")
	}
}
