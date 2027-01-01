package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/extension"
)

func TestTabIconsFollowLanguageMode(t *testing.T) {
	app, dialogs := newTestApp(t)
	app.initExtensions(t.TempDir())
	defer app.extensions.stop()
	callbacks := extensionCallbacks(app.extensions)
	dir := t.TempDir()
	app.openFiles("", writeTestFile(t, dir, "go.work.sum"))
	background := app.session.layout.current()

	if background.icon() != iconFileText {
		t.Fatal("未安装语言扩展时应显示纯文本图标")
	}
	if err := app.openSettings(nil); err != nil {
		t.Fatal(err)
	}
	if app.session.layout.current().icon() != iconSettings {
		t.Fatal("设置页图标错误")
	}
	dialogs.openPath = "../../extensions/language-go"
	app.installExtension(extension.Development)
	receiveExtension(t, callbacks)
	revision := app.window.revision.Peek()
	receiveExtension(t, callbacks)

	if len(dialogs.errors) != 0 {
		t.Fatal(dialogs.errors)
	}
	if background.icon() != iconFileCheck || app.window.revision.Peek() == revision {
		t.Fatal("只更新后台文档的语言时未刷新 go.work.sum 图标")
	}
	app.openFiles("", writeTestFile(t, dir, "go.sum"))
	item := app.session.layout.current()

	if item.icon() != background.icon() {
		t.Fatal("go.sum 和 go.work.sum 应使用相同图标")
	}

	for _, test := range []struct {
		key  modeKey
		want *ui.SVG
	}{
		{modeKey{"language-go", "go.mod"}, iconFileSettings},
		{modeKey{"language-go", "go.work"}, iconStack},
		{modeKey{"language-go", "go"}, iconFileCode},
		{modeKey{}, iconFileText},
	} {
		app.selectLanguage(test.key)

		if item.icon() != test.want {
			t.Errorf("手动切换到模式 %q 后图标错误", test.key.modeID)
		}
	}
	if err := app.openExtensions(nil); err != nil {
		t.Fatal(err)
	}
	if app.session.layout.current().icon() != iconExtensions {
		t.Fatal("扩展页图标错误")
	}
}
