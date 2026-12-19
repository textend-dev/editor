package app

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/hotexit"
	"github.com/textend-dev/editor/locales"
)

// TestSessionRestoresExtensionsSplit 验证界面页与草稿同屏时各自保留身份，重新打开扩展页只切换焦点。
func TestSessionRestoresExtensionsSplit(t *testing.T) {
	original, _ := newTestApp(t)
	draft := original.session.activeDoc()
	draft.Editor.Buffer.Set("unsaved text")
	draft.Editor.Select(1, 4)
	layout := &original.session.layout
	textTab := layout.current()

	if err := original.openExtensions(nil); err != nil {
		t.Fatal(err)
	}
	extensionsTab := layout.current()

	if !layout.split(extensionsTab, textTab, splitLeft) {
		t.Fatal("could not split Extensions beside the draft")
	}
	layout.visible().split.firstPercent = 38
	expected := layout.saveGroups()

	if err := original.saveSession(); err != nil {
		t.Fatal(err)
	}
	restarted, _ := newTestApp(t)
	restarted.sessionStore = original.sessionStore

	if isRestored, err := restarted.restoreSession(); err != nil || !isRestored {
		t.Fatalf("restoreSession = (%v, %v)", isRestored, err)
	}
	layout = &restarted.session.layout
	restoredExtensionsTab := layout.current()

	if _, ok := restoredExtensionsTab.content.(*extensionsPage); !ok || restarted.session.activeDoc() != nil || !reflect.DeepEqual(layout.saveGroups(), expected) {
		t.Fatal("lost Extensions, split order, divider position or focus")
	}
	restoredTextTab := layout.visible().split.second.tab
	doc := restoredTextTab.document()

	if doc == nil || !doc.IsDirty() || doc.Editor.Buffer.String() != "unsaved text" || doc.Editor.Selection() != draft.Editor.Selection() {
		t.Fatal("the neighboring draft or selection was not restored")
	}
	tester := ui.NewTester(restarted.View, 1000, 600)
	defer tester.Close()

	if !tester.Focused(locales.ExtensionsTitle()) || doc.Editor.Focused() {
		t.Fatal("the restored Extensions pane did not receive keyboard focus")
	}
	tester.ClickAt(tabCenter(1))

	if !doc.Editor.Focused() {
		t.Fatal("could not focus the restored draft")
	}
	if err := restarted.openExtensions(nil); err != nil {
		t.Fatal(err)
	}
	tester.Frame()

	if layout.current() != restoredExtensionsTab || !tester.Focused(locales.ExtensionsTitle()) || !reflect.DeepEqual(layout.saveGroups(), expected) {
		t.Fatal("opening Extensions again did not focus the restored pane")
	}
}

// TestSessionRestoresOnlyExtensions 验证只保留扩展页时，退出不清空会话，重开不生成空白文档。
func TestSessionRestoresOnlyExtensions(t *testing.T) {
	original, _ := newTestApp(t)

	if err := original.openExtensions(nil); err != nil {
		t.Fatal(err)
	}
	extensionsTab := original.session.layout.current()

	if err := original.closeOtherTabs(nil, extensionsTab); err != nil {
		t.Fatal(err)
	}
	if !original.prepareQuit(false) {
		t.Fatal("could not quit with only Extensions open")
	}
	state, err := original.sessionStore.Load()

	if err != nil || state == nil || len(state.Tabs) != 1 {
		t.Fatalf("expected one saved page, got (%+v, %v)", state, err)
	}
	saved := state.Tabs[0]

	if saved.TabID != extensionsTab.id || saved.Page != extensionsPageID || saved.Text != nil || saved.DraftID != "" {
		t.Fatalf("unexpected data in saved Extensions tab: %+v", saved)
	}
	restarted, _ := newTestApp(t)
	restarted.sessionStore = original.sessionStore

	if isRestored, err := restarted.restoreSession(); err != nil || !isRestored {
		t.Fatalf("restoreSession = (%v, %v)", isRestored, err)
	}
	restarted.ensureTab()
	current := restarted.session.layout.current()

	if _, ok := current.content.(*extensionsPage); !ok || current.id != extensionsTab.id || restarted.session.tabCount() != 1 {
		t.Fatal("expected only the original Extensions tab after restart")
	}
}

// TestSessionRestoresSplitGroups 验证后台和活动组合的层级、比例、焦点及监听启动顺序。
func TestSessionRestoresSplitGroups(t *testing.T) {
	original, _ := newTestApp(t)
	directory := t.TempDir()

	for _, name := range []string{"one", "two", "three", "four", "five", "six"} {
		path := filepath.Join(directory, name)

		if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		doc, err := original.session.open(path)

		if err != nil {
			t.Fatal(err)
		}
		doc.Editor.Buffer.Set("draft " + name)
		doc.Editor.Select(1, 3)
	}
	layout := &original.session.layout
	items := layout.tabs()
	layout.split(items[1], items[0], splitRight)
	layout.split(items[2], items[1], splitRight)
	layout.visible().split.firstPercent = 40
	layout.visible().split.second.split.firstPercent = 63
	layout.activate(items[1])
	layout.split(items[4], items[3], splitTop)
	layout.visible().split.firstPercent = 47
	layout.activate(items[3])
	expected := layout.saveGroups()

	if err := original.saveSession(); err != nil {
		t.Fatal(err)
	}
	restarted, _ := newTestApp(t)
	restarted.sessionStore = original.sessionStore
	hub := newFakeWatcherHub()
	restarted.session.watcher.watchFile = func(path string, onChange func()) (func(), error) {
		if !reflect.DeepEqual(restarted.session.layout.saveGroups(), expected) || len(restarted.session.documents()) != len(items) {
			t.Fatal("file watches started before the layout, focus and all documents were restored")
		}
		return hub.watch(path, onChange)
	}

	if isRestored, err := restarted.restoreSession(); err != nil || !isRestored {
		t.Fatalf("restoreSession = (%v, %v)", isRestored, err)
	}
	restored := &restarted.session.layout
	ordered := restored.tabs()

	if len(hub.callbacks) != 6 || len(ordered) != 6 || restored.current() != ordered[4] || restored.groups[0].focused != ordered[1] {
		t.Fatal("restore lost a file watch, tab or remembered focus")
	}
	for index, previous := range layout.tabs() {
		current := ordered[index]

		if current.id != previous.id || current.document().Editor.Buffer.String() != previous.document().Editor.Buffer.String() ||
			current.document().Editor.Selection() != previous.document().Editor.Selection() || !current.document().IsDirty() {
			t.Fatalf("restored leaf %d lost its identity, draft or selection", index)
		}
	}
	restored.activate(ordered[1])
	restored.close(ordered[1])
	branch := restored.visible().split

	if branch.first.tab != ordered[0] || branch.second.tab != ordered[2] || branch.firstPercent != 40 || restored.current() != ordered[2] {
		t.Fatal("closing the restored middle tab should retain the outer divider and promote the right pane")
	}
}

// TestSessionCloseMiddleColumn 验证外观相同的三栏在恢复前后都按父子关系补位，按侧栏顺序聚焦。
func TestSessionCloseMiddleColumn(t *testing.T) {
	for _, test := range []struct {
		name         string
		isLeftPair   bool
		firstPercent float32
	}{
		{"A (B C)", false, 40},
		{"(A B) C", true, 70},
	} {
		t.Run(test.name, func(t *testing.T) {
			original, _ := newTestApp(t)
			directory := t.TempDir()

			for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
				if _, err := original.session.open(writeTestFile(t, directory, name)); err != nil {
					t.Fatal(err)
				}
			}
			layout := &original.session.layout
			items := layout.tabs()
			first, middle, last := items[0], items[1], items[2]
			layout.split(last, first, splitRight)

			if test.isLeftPair {
				layout.split(middle, first, splitRight)
				layout.visible().split.first.split.firstPercent = 40.0 / 70 * 100
			} else {
				layout.split(middle, last, splitLeft)
			}
			layout.visible().split.firstPercent = test.firstPercent

			if err := original.saveSession(); err != nil {
				t.Fatal(err)
			}
			checkClose := func(app *App) {
				t.Helper()
				// 除去侧栏和外层分隔线，剩余 1000px。内层分隔线只占所在两栏的 1px。
				tester := ui.NewTester(app.View, 1161, 630)
				defer tester.Close()
				tester.Frame()
				check := func(focusID string, expected ...float32) {
					t.Helper()
					var widths []float32

					for _, item := range tester.AccessAll() {
						if item.Name == locales.EditorLabel() {
							widths = append(widths, item.Bounds.W)
						}
					}
					if !slices.EqualFunc(widths, expected, func(got, want float32) bool { return got >= want-1 && got <= want }) {
						t.Fatalf("got column widths %v, want %v before the inner divider", widths, expected)
					}
					active := app.session.layout.current()

					if active.id != focusID || !active.document().Editor.Focused() {
						t.Fatalf("expected keyboard focus on %q, active tab is %q", focusID, active.id)
					}
				}
				check(middle.id, 400, 300, 300)
				tester.Key(ui.Cmd, ui.KeyW)
				check(last.id, test.firstPercent*10, 1000-test.firstPercent*10)
				outer := app.session.layout.visible().split

				if outer.firstPercent != test.firstPercent || outer.first.tab.id != first.id || outer.second.tab.id != last.id {
					t.Fatalf("expected A and C to retain the outer split at %g%%", test.firstPercent)
				}
			}
			checkClose(original)
			restarted, _ := newTestApp(t)
			restarted.sessionStore = original.sessionStore

			if restored, err := restarted.restoreSession(); !restored || err != nil {
				t.Fatalf("restoreSession = (%v, %v)", restored, err)
			}
			checkClose(restarted)
		})
	}
}

// TestSessionLayoutUsesTabIDs 验证内容记录独立于布局顺序，组内焦点按 ID 关联。
func TestSessionLayoutUsesTabIDs(t *testing.T) {
	app, _ := newTestApp(t)
	layout, items := layoutWithTabs("one", "two", "three")
	layout.split(items[1], items[0], splitRight)
	state := layout.saveGroups()

	for _, id := range []string{"three", "two", "one"} {
		state.Tabs = append(state.Tabs, hotexit.Tab{
			TabID: id,
			Text:  &hotexit.Text{Encoding: "UTF-8", Dirty: true},
			WriteDraft: func(writer io.Writer) error {
				_, err := io.WriteString(writer, id)
				return err
			},
		})
	}

	if err := app.sessionStore.Save(state); err != nil {
		t.Fatal(err)
	}
	if restored, err := app.restoreSession(); !restored || err != nil {
		t.Fatalf("restoreSession = (%v, %v)", restored, err)
	}
	var ids []string

	for item := range app.session.layout.all {
		if text := item.document().Editor.Buffer.String(); text != item.id {
			t.Fatalf("tab %q restored another tab's draft %q", item.id, text)
		}
		ids = append(ids, item.id)
	}
	if !slices.Equal(ids, []string{"one", "two", "three"}) || app.session.layout.current().id != "two" {
		t.Fatalf("unexpected layout order or focus, got %v", ids)
	}
}

// TestSessionRejectsBrokenLayouts 验证每份内容只能出现一次，损坏的分屏不会替换当前会话。
func TestSessionRejectsBrokenLayouts(t *testing.T) {
	for _, test := range []struct {
		name        string
		breakLayout func(*hotexit.State)
	}{
		{"empty layout", func(state *hotexit.State) { *state = hotexit.State{} }},
		{"unknown leaf", func(state *hotexit.State) { state.Groups[0].Root.Split.First.TabID = "absent" }},
		{"duplicate leaf", func(state *hotexit.State) { state.Groups[1].Root.TabID = "two" }},
		{"orphaned tab", func(state *hotexit.State) { state.Groups = state.Groups[:1] }},
		{"missing focus", func(state *hotexit.State) { state.Groups[0].FocusedID = "" }},
		{"foreign focus", func(state *hotexit.State) { state.Groups[0].FocusedID = "three" }},
		{"standalone focus", func(state *hotexit.State) { state.Groups[1].FocusedID = "three" }},
		{"unknown group", func(state *hotexit.State) { state.Active = 2 }},
		{"mixed node", func(state *hotexit.State) { state.Groups[0].Root.TabID = "one" }},
		{"invalid percentage", func(state *hotexit.State) { state.Groups[0].Root.Split.FirstPercent = 100 }},
		{"duplicate extensions page", func(state *hotexit.State) {
			for index := range 2 {
				state.Tabs[index].Page = extensionsPageID
				state.Tabs[index].Text = nil
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, _ := newTestApp(t)
			original := app.session.activeDoc()
			layout, items := layoutWithTabs("one", "two", "three")
			layout.split(items[1], items[0], splitBottom)
			state := layout.saveGroups()

			for _, item := range items {
				state.Tabs = append(state.Tabs, hotexit.Tab{TabID: item.id, Text: &hotexit.Text{Encoding: "UTF-8"}})
			}
			test.breakLayout(&state)

			if err := app.sessionStore.Save(state); err != nil {
				t.Fatal(err)
			}
			if restored, err := app.restoreSession(); restored || err == nil || app.sessionStore != nil || app.session.activeDoc() != original {
				t.Fatalf("restoreSession = (%v, %v), expected original session protected", restored, err)
			}
		})
	}
}

// TestSessionDraftSnapshot 验证写草稿使用获取选区时的正文与逐行行尾。
func TestSessionDraftSnapshot(t *testing.T) {
	app, _ := newTestApp(t)
	doc := app.session.activeDoc()
	doc.Editor.Buffer.Reset("old\r\ntext\r")
	saved := saveTextTab("saved", doc)
	doc.Editor.Buffer.Set("later edit")
	var output bytes.Buffer

	if err := saved.WriteDraft(&output); err != nil || output.String() != "old\r\ntext\r" {
		t.Fatalf("draft = (%q, %v), expected the original mixed line endings", output.String(), err)
	}
}
