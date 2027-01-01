package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/textend-dev/editor/internal/settings"
	"github.com/textend-dev/editor/locales"
)

func TestTabSidebar(t *testing.T) {
	for _, side := range []string{"left", "right"} {
		t.Run(side, func(t *testing.T) {
			app, _ := newTestApp(t)

			if err := app.settings.Set([]settings.Change{{Path: []string{"tabs", "position"}, Value: side}, {Path: []string{"tabs", "width"}, Value: 200}}); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			app.openFiles("", writeTestFile(t, dir, "alpha.go"), writeTestFile(t, dir, "bravo.go"))
			alpha, bravo := app.session.layout.tabs()[0], app.session.layout.current()
			tester := ui.NewTester(app.View, 900, 600)
			defer tester.Close()
			tester.Frame()
			rail, left := float32(controlHeight/2), float32(0)

			if side == "right" {
				rail, left = 900-rail, 700
			}
			check := func(w float32, label string, visible bool) {
				t.Helper()
				bounds, found := tester.Find(locales.EditorLabel())
				_, shown := tester.Find(label)

				if !found || bounds.W != 900-w || shown != visible {
					t.Fatalf("sidebar width %v, %s visible=%v, got editor %v, visible=%v, %v", w, label, visible, bounds, shown, tester.Texts())
				}
			}
			editor := func(item *tab) {
				t.Helper()

				if app.session.layout.current() != item || !tester.Focused(locales.EditorLabel()) {
					t.Fatalf("want editor focus on %s, current %s, search focus=%t", item.content.title(), app.session.layout.current().content.title(), tester.Focused(locales.TabSearch()))
				}
			}
			check(200, locales.TabUnpin(), true)
			clickSetting(t, tester, locales.TabUnpin())
			check(controlHeight, "alpha.go", false)
			editor(bravo)
			tester.MoveTo(ui.Point{X: rail, Y: 15})
			tester.Advance(time.Second)
			check(controlHeight, locales.TabPin(), false)
			tester.ClickAt(ui.Point{X: rail, Y: 45})
			editor(alpha)
			tester.Advance(time.Second)
			check(controlHeight, locales.TabPin(), false)
			tester.MoveTo(ui.Point{X: 450, Y: 100})
			tester.Advance(time.Second)
			check(controlHeight, locales.TabPin(), false)
			tester.MoveTo(ui.Point{X: rail, Y: 75})
			tester.Advance(100 * time.Millisecond)
			check(controlHeight, locales.TabPin(), false)
			tester.Advance(100 * time.Millisecond)
			check(controlHeight, locales.TabPin(), true)
			editor(alpha)
			tester.MoveTo(ui.Point{X: left + 80, Y: 75})
			check(controlHeight, locales.TabPin(), true)
			tester.MoveTo(ui.Point{X: 450, Y: 100})
			check(controlHeight, locales.TabPin(), false)
			tester.ClickAt(ui.Point{X: rail, Y: 15})
			tester.MoveTo(ui.Point{X: 450, Y: 100})

			if !tester.Focused(locales.TabSearch()) {
				t.Fatalf("collapsed search did not focus %v", tester.Texts())
			}
			tester.Type("BRAV")
			check(controlHeight, "alpha.go", false)
			check(controlHeight, locales.TabClearSearch(), true)
			tester.Key(0, ui.KeyEscape)
			check(controlHeight, locales.TabPin(), false)
			editor(alpha)
			tester.ClickAt(ui.Point{X: rail, Y: 15})
			tester.Type("无")
			check(controlHeight, locales.TabNoMatches(), true)
			tester.Key(0, ui.KeyBackspace)
			check(controlHeight, locales.TabPin(), true)
			clickSetting(t, tester, locales.TabPin())
			check(200, locales.TabUnpin(), true)

			if !tester.Focused(locales.TabSearch()) {
				t.Fatal("pinning lost the input")
			}
			tester.Type(".GO")
			tester.Key(0, ui.KeyDown)

			if app.session.layout.current() != alpha {
				t.Fatal("arrows switched tabs")
			}
			tester.Key(0, ui.KeyEnter)
			editor(bravo)
			check(200, locales.TabUnpin(), true)
			tester.ClickAt(ui.Point{X: left + 70, Y: 15})
			tester.Type("alpha")
			check(200, "bravo.go", false)
			tester.ClickAt(ui.Point{X: left + 48, Y: 45})
			editor(alpha)
			tester.ClickAt(ui.Point{X: left + controlHeight/2, Y: 15})
			tester.Type("bravo")
			clickSetting(t, tester, locales.TabClearSearch())
			editor(alpha)
			tester.ClickAt(ui.Point{X: left + 70, Y: 15})
			clickSetting(t, tester, locales.TabUnpin())
			editor(alpha)
			check(controlHeight, locales.TabPin(), false)

			if app.settings.Current().Tabs.Width != 200 || alpha.document().Editor.Buffer.String() != "alpha.go" || bravo.document().Editor.Buffer.String() != "bravo.go" {
				t.Fatal("sidebar operations changed settings or editor contents")
			}
		})
	}
}

func TestTabHoverAfterRowRemoval(t *testing.T) {
	for _, side := range []string{"left", "right"} {
		for _, action := range []string{"close", "filter"} {
			t.Run(side+"/"+action, func(t *testing.T) {
				app, _ := newTestApp(t)

				if err := app.settings.Set([]settings.Change{{Path: []string{"tabs", "position"}, Value: side}}); err != nil {
					t.Fatal(err)
				}
				dir := t.TempDir()
				app.openFiles("", writeTestFile(t, dir, "alpha.go"), writeTestFile(t, dir, "bravo.go"))
				tester := ui.NewTester(app.View, 900, 600)
				defer tester.Close()
				clickSetting(t, tester, locales.TabUnpin())
				rail := float32(controlHeight / 2)

				if side == "right" {
					rail = 900 - rail
				}

				if action == "close" {
					tester.MoveTo(ui.Point{X: rail, Y: 75})
					tester.Advance(200 * time.Millisecond)
					clickSetting(t, tester, locales.MenuCloseTab())

					if app.session.tabCount() != 1 {
						t.Fatal("未关闭末行标签")
					}
				} else {
					tester.ClickAt(ui.Point{X: rail, Y: 15})
					tester.Type("bravo")
					tester.MoveTo(ui.Point{X: rail, Y: 45})
					tester.Type("x")

					if !tester.HasExactText(locales.TabNoMatches()) {
						t.Fatal("搜索未移除悬停行")
					}
				}
				tester.MoveTo(ui.Point{X: 450, Y: 100})

				if action == "filter" {
					tester.Key(0, ui.KeyEscape)
				}
				if tester.HasExactText("alpha.go") {
					t.Fatal("移出侧栏或退出搜索后应收起侧栏")
				}
				tester.MoveTo(ui.Point{X: rail, Y: 45})
				tester.Advance(200 * time.Millisecond)

				if !tester.HasExactText("alpha.go") || !tester.Focused(locales.EditorLabel()) {
					t.Fatal("移除悬停行后，首次悬停应展开侧栏并保留编辑器焦点")
				}
			})
		}
	}
}

func TestTabSearchPaths(t *testing.T) {
	app, _ := newTestApp(t)
	dir := t.TempDir()

	for _, path := range []string{"json/src", "typescript/src", "go/src", "go/test"} {
		src := filepath.Join(dir, path)

		if err := os.MkdirAll(src, 0700); err != nil {
			t.Fatal(err)
		}
		app.openFiles("", writeTestFile(t, src, "index.ts"))
	}
	target := app.session.layout.tabs()[0].document()
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	clickSetting(t, tester, locales.TabSearch())
	tester.Type("INDEX")

	if !tester.HasExactText(filepath.Join("go", "src")) || !tester.HasExactText("test") {
		t.Fatalf("同名文件应显示足以区分的目录：%v", tester.Texts())
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("src")

	for _, name := range []string{"json", "typescript", "go"} {
		if !tester.HasExactText(name) {
			t.Fatalf("missing %s: %v", name, tester.Texts())
		}
	}
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type(filepath.Join("JSON", "src"))
	tester.Key(0, ui.KeyEnter)

	if doc := app.session.activeDoc(); doc != target || !doc.Editor.Focused() {
		t.Fatalf("wrong document or focus: %v", doc.Path)
	}
}

func TestTabSearchSaveAs(t *testing.T) {
	app, dialogs := newTestApp(t)
	dir := t.TempDir()

	for _, folder := range []string{"one", "two", "three"} {
		if err := os.Mkdir(filepath.Join(dir, folder), 0700); err != nil {
			t.Fatal(err)
		}
	}
	first := writeTestFile(t, filepath.Join(dir, "one"), "index.ts")
	second := writeTestFile(t, filepath.Join(dir, "two"), "index.ts")
	app.openFiles("", first, second)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	clickSetting(t, tester, locales.TabSearch())
	tester.Type(".ts")
	tester.ClickAt(ui.Point{X: 420, Y: 180})

	if !tester.HasExactText("one") || !tester.HasExactText("two") {
		t.Fatalf("同名文件缺少目录：%v", tester.Texts())
	}
	// 搜索词、命中的标签及顺序始终不变，只有路径和重名关系发生变化。
	saveAs := func(folder, name string) {
		t.Helper()
		dialogs.savePath = filepath.Join(dir, folder, name)
		tester.Key(ui.Cmd|ui.Shift, ui.KeyS)
		saved, err := filepath.EvalSymlinks(dialogs.savePath)

		if err != nil || app.session.activeDoc().Path != saved || !tester.HasExactText(".ts") {
			t.Fatalf("另存为 %s 后路径为 %q，错误 %v，界面 %v", dialogs.savePath, app.session.activeDoc().Path, err, tester.Texts())
		}
	}
	saveAs("three", "index.ts")

	if !tester.HasExactText("one") || !tester.HasExactText("three") || tester.HasExactText("two") {
		t.Errorf("重名文件换目录后应更新提示：%v", tester.Texts())
	}
	saveAs("three", "myindex.ts")

	if tester.HasExactText("one") || tester.HasExactText("three") {
		t.Errorf("解除重名后应移除两行目录：%v", tester.Texts())
	}
	saveAs("three", "index.ts")

	if !tester.HasExactText("one") || !tester.HasExactText("three") {
		t.Errorf("再次重名后应显示两行目录：%v", tester.Texts())
	}
}

func TestTabSearchSelection(t *testing.T) {
	for _, action := range []string{"save-as", "split", "edit-query"} {
		t.Run(action, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			dir := t.TempDir()
			app.openFiles("", writeTestFile(t, dir, "notes.txt"), writeTestFile(t, dir, "one.go"),
				writeTestFile(t, dir, "two.go"), writeTestFile(t, dir, "three.go"))
			layout := &app.session.layout
			tabs := layout.tabs()
			app.selectTab(tabs[0])
			tester := ui.NewTester(app.View, 900, 600)
			defer tester.Close()
			clickSetting(t, tester, locales.TabSearch())
			tester.Type(".go")
			want := tabs[1]

			switch action {
			case "save-as":
				dialogs.savePath = filepath.Join(dir, "notes.go")
				tester.Key(ui.Cmd|ui.Shift, ui.KeyS)

				if !tester.HasExactText("notes.go") || !tester.Focused(locales.TabSearch()) {
					t.Fatal("另存为后新结果应排在原候选前，焦点留在搜索框")
				}
			case "split":
				tester.Key(0, ui.KeyDown)
				tester.Key(0, ui.KeyUp)
				tester.Drag(tabCenter(2), ui.Point{X: 886, Y: 180})

				if layout.visible().split == nil || layout.tabs()[1] != tabs[3] || !tabs[3].document().Editor.Focused() {
					t.Fatal("分屏后 three.go 应移到 one.go 之前并取得编辑焦点")
				}
				clickSetting(t, tester, locales.TabSearch())
			case "edit-query":
				tester.Key(0, ui.KeyBackspace)
				tester.Key(0, ui.KeyBackspace)
				want = tabs[0]
			}
			tester.Key(0, ui.KeyEnter)

			if layout.current() != want || !want.document().Editor.Focused() {
				t.Fatalf("Enter 应聚焦 %s，实际为 %s", want.content.title(), layout.current().content.title())
			}
		})
	}
}

func TestTabSearchScroll(t *testing.T) {
	layout, items, tester := dragTabs(t, 40)
	initial, _ := tester.Find("6.txt")
	tester.Scroll(ui.Point{X: 52, Y: 150}, 0, 105)
	before, ok := tester.Find("6.txt")

	if !ok || initial.Y-before.Y != 105 {
		t.Fatalf("not scrolled: %v", before)
	}
	clickSetting(t, tester, locales.TabSearch())
	tester.Key(0, ui.KeyUp)
	tester.Key(0, ui.KeyEscape)

	if after, ok := tester.Find("6.txt"); !ok || after.Y != before.Y {
		t.Fatalf("scroll after ↑ and Escape: %v, want %v", after, before)
	}
	clickSetting(t, tester, locales.TabSearch())
	tester.Type("31.txt")
	tester.Key(0, ui.KeyEscape)

	if after, ok := tester.Find("6.txt"); !ok || after.Y != before.Y {
		t.Fatalf("scroll changed from %v to %v", before, after)
	}

	for range 2 {
		clickSetting(t, tester, locales.TabSearch())
		tester.Type("31.txt")
		tester.Key(0, ui.KeyEnter)

		if _, ok := tester.Find("31.txt"); !ok || layout.current() != items[31] {
			t.Fatal("did not reveal the chosen tab")
		}
	}
}

func TestTabSearchActions(t *testing.T) {
	for _, side := range []string{"left", "right"} {
		t.Run(side, func(t *testing.T) {
			app, _ := newTestApp(t)

			if err := app.settings.Set([]settings.Change{{Path: []string{"tabs", "position"}, Value: side}}); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			app.openFiles("", writeTestFile(t, dir, "alpha.go"), writeTestFile(t, dir, "bravo.go"))
			tester := ui.NewTester(app.View, 900, 600)
			defer tester.Close()
			tester.SetSystemMenus(true)
			clickSetting(t, tester, locales.TabSearch())
			check := func(enabled bool) {
				t.Helper()

				if err := tester.RightClick("alpha.go"); err != nil {
					t.Fatal(err)
				}
				_, closeVisible := tester.Find(locales.MenuCloseTab())
				menuVisible := len(tester.Menu()) > 0

				if closeVisible != enabled || menuVisible != enabled {
					t.Fatalf("标签操作可用应为 %t，关闭按钮 %t，菜单 %v", enabled, closeVisible, tester.Menu())
				}
				tester.CloseMenu()

				if !tester.Focused(locales.TabSearch()) || app.session.layout.current().content.title() != "bravo.go" {
					t.Fatal("右键改变了搜索焦点或活动标签")
				}
			}
			check(true)
			tester.Type("  ")
			check(true)
			tester.Type(".go")
			check(false)
			tester.Key(ui.Cmd, ui.KeyA)
			tester.Key(0, ui.KeyBackspace)
			check(true)
		})
	}
}

func TestTabSearchClose(t *testing.T) {
	for _, test := range []struct {
		name     string
		active   int
		selected int
		want     string
	}{
		{"before", 0, 1, "bravo.go"},
		{"selected", 1, 1, "charlie.go"},
		{"after", 2, 1, "bravo.go"},
		{"last", 2, 2, "bravo.go"},
	} {
		t.Run(test.name, func(t *testing.T) {
			app, _ := newTestApp(t)
			dir := t.TempDir()
			app.openFiles("", writeTestFile(t, dir, "alpha.go"), writeTestFile(t, dir, "bravo.go"), writeTestFile(t, dir, "charlie.go"))
			app.selectTab(app.session.layout.tabs()[test.active])
			tester := ui.NewTester(app.View, 900, 600)
			defer tester.Close()
			clickSetting(t, tester, locales.TabSearch())
			tester.Type(".go")

			for range test.selected {
				tester.Key(0, ui.KeyDown)
			}
			tester.Key(ui.Cmd, ui.KeyW)

			if !tester.Focused(locales.TabSearch()) || app.session.tabCount() != 2 {
				t.Fatal("关闭活动标签后应保留搜索焦点")
			}
			tester.Key(0, ui.KeyEnter)

			if got := app.session.layout.current().content.title(); got != test.want || !tester.Focused(locales.EditorLabel()) {
				t.Fatalf("Enter 应聚焦 %s，实际为 %s，编辑器焦点 %t", test.want, got, tester.Focused(locales.EditorLabel()))
			}
		})
	}
}

func TestTabSearchRestore(t *testing.T) {
	app, _ := newTestApp(t)
	app.openFiles("", writeTestFile(t, t.TempDir(), "中文.txt"))
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	clickSetting(t, tester, locales.TabUnpin())
	tester.ClickAt(ui.Point{X: controlHeight / 2, Y: 15})
	tester.Compose("zhong", 5)
	tester.Key(0, ui.KeyEnter)

	if !tester.Focused(locales.TabSearch()) {
		t.Fatal("IME enter took focus")
	}
	tester.Type("中")

	if _, ok := tester.Find("中文.txt"); !ok {
		t.Fatal("missing committed result")
	}
	if err := app.saveSession(); err != nil {
		t.Fatal(err)
	}
	restored, _ := newTestApp(t)
	restored.sessionStore = app.sessionStore

	if ok, err := restored.restoreSession(); !ok || err != nil {
		t.Fatal(err)
	}
	next := ui.NewTester(restored.View, 900, 600)
	defer next.Close()

	if rect, ok := next.Find(locales.EditorLabel()); !ok || rect.X != controlHeight || !next.Focused(locales.EditorLabel()) {
		t.Fatalf("unexpected restored sidebar %v: %v", rect, next.Texts())
	}
	if _, ok := next.Find(locales.TabClearSearch()); ok {
		t.Fatal("session restored search")
	}
}

func TestTabSearchActivate(t *testing.T) {
	for _, action := range []string{"new", "split", "drop"} {
		t.Run(action, func(t *testing.T) {
			app, _ := newTestApp(t)
			dir := t.TempDir()
			app.openFiles("", writeTestFile(t, dir, "alpha.go"), writeTestFile(t, dir, "bravo.go"))
			tester := ui.NewTester(app.View, 900, 600)
			defer tester.Close()
			clickSetting(t, tester, locales.TabSearch())
			tester.Type("alpha")
			want := "Zalpha.go"

			switch action {
			case "new":
				want = "Z"
				tester.Key(ui.Cmd, ui.KeyN)
			case "split":
				tester.Drag(tabCenter(0), ui.Point{X: 890, Y: 140})
			case "drop":
				tester.Drag(tabCenter(0), ui.Point{X: 460, Y: 140})
			}
			isSplit := app.session.layout.visible().split != nil

			if isSplit != (action == "split") {
				t.Fatalf("搜索结果的分屏状态与操作 %s 不符", action)
			}
			tester.Type("Z")
			doc := app.session.activeDoc()

			if _, ok := tester.Find(locales.TabClearSearch()); ok != isSplit || !doc.Editor.Focused() || doc.Editor.Buffer.String() != want {
				t.Fatalf("focus or query after %s: %v, %q", action, tester.Texts(), doc.Editor.Buffer.String())
			}
		})
	}
}

func TestTabSearchSplit(t *testing.T) {
	for _, side := range []string{"left", "right"} {
		t.Run(side, func(t *testing.T) {
			app, _ := newTestApp(t)

			if err := app.settings.Set([]settings.Change{{Path: []string{"tabs", "position"}, Value: side}}); err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			app.openFiles("", writeTestFile(t, dir, "alpha.go"), writeTestFile(t, dir, "bravo.go"), writeTestFile(t, dir, "other.txt"))
			layout := &app.session.layout
			items := layout.tabs()
			tester := ui.NewTester(app.View, 600, 600)
			defer tester.Close()
			x := func(distance float32) float32 {
				if side == "right" {
					return 600 - distance
				}
				return distance
			}
			clickSetting(t, tester, locales.TabUnpin())
			tester.ClickAt(ui.Point{X: x(controlHeight / 2), Y: 15})
			tester.Type(".go")

			// 扣除展开的侧栏后，可见宽度为 440px，前 88px 用于分屏。
			from := ui.Point{X: x(64), Y: 45}
			edge := ui.Point{X: x(165), Y: 270}
			before := tester.Image().RGBAAt(int(x(500)), 440)
			tester.Press(from, 0)
			tester.MoveTo(ui.Point{X: x(249), Y: 270})

			if tester.Image().RGBAAt(int(x(500)), 440) == before {
				t.Fatal("超出可见区域的 20% 后应整区高亮")
			}
			tester.MoveTo(ui.Point{X: x(247), Y: 270})

			if tester.Image().RGBAAt(int(x(500)), 440) != before {
				t.Fatal("进入可见边缘后应只高亮靠侧栏的半区")
			}
			tester.Key(0, ui.KeyEscape)
			tester.Release(edge)

			if layout.current() != items[2] || !tester.Focused(locales.TabSearch()) || !tester.HasExactText(".go") {
				t.Fatal("取消拖动应保留原标签、搜索词和搜索焦点")
			}
			for _, item := range items[:2] {
				row, ok := tester.Find(item.content.title())

				if !ok {
					t.Fatalf("缺少搜索结果 %s", item.content.title())
				}
				tester.Drag(row.Center(), edge)
				tester.Type("Z")
				editor := item.document().Editor

				if !tester.HasExactText(".go") || tester.HasExactText("other.txt") || !editor.Focused() || editor.Buffer.String() != "Z"+item.content.title() {
					t.Fatalf("分屏后应保留过滤并聚焦 %s，实际为 %v", item.content.title(), tester.Texts())
				}
			}
			root := layout.visible().split

			if root == nil || root.isVertical || len(layout.groups) != 1 {
				t.Fatal("两次拖放应将三个标签组合为左右分屏")
			}
			near, far := root.first, root.second

			if side == "right" {
				near, far = far, near
			}
			if far.tab != items[2] || near.split == nil || near.split.isVertical || (near.split.first.tab == items[1]) != (side == "left") {
				t.Fatal("第二次拖放应继续拆分靠侧栏的区域")
			}
			tester.Key(0, ui.KeyEscape)

			if tester.HasExactText(".go") || tester.HasExactText("alpha.go") || !items[1].document().Editor.Focused() {
				t.Fatal("退出搜索应收起侧栏并保留最后一个分屏的焦点")
			}
			tester.ClickAt(ui.Point{X: x(controlHeight / 2), Y: 15})
			tester.Type("alpha")

			if !tester.HasExactText("alpha.go") || tester.HasExactText("bravo.go") || tester.HasExactText("other.txt") {
				t.Fatal("组合内只显示匹配的标签")
			}
			tester.Key(0, ui.KeyEnter)

			if layout.visible().split != root || !items[0].document().Editor.Focused() {
				t.Fatal("激活匹配项应保留整组分屏并聚焦命中的标签")
			}
		})
	}
}

func TestTabSearchPage(t *testing.T) {
	app, _ := newTestApp(t)
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	clickSetting(t, tester, locales.TabSearch())
	tester.Type("un")
	tester.Key(ui.Cmd, ui.KeyComma)

	if tester.Focused(locales.TabSearch()) {
		t.Fatal("opening Settings left input in tab search")
	}
	clickSetting(t, tester, locales.TabSearch())
	tester.Type("setting")
	tester.Key(0, ui.KeyEnter)

	if _, ok := app.session.layout.current().content.(*settingsPage); !ok || !app.window.activeContent.FocusWithin() {
		t.Fatalf("failed to focus UI tab %v", tester.Texts())
	}
}

func TestTabSearchBlur(t *testing.T) {
	app, _ := newTestApp(t)
	dir := t.TempDir()
	app.openFiles("", writeTestFile(t, dir, "alpha.go"), writeTestFile(t, dir, "bravo.go"))
	current := app.session.layout.current()
	tester := ui.NewTester(app.View, 900, 600)
	defer tester.Close()
	clickSetting(t, tester, locales.TabSearch())
	tester.Key(0, ui.KeyDown)
	tester.ClickAt(ui.Point{X: 400, Y: 140})
	clickSetting(t, tester, locales.TabSearch())
	tester.Key(0, ui.KeyEnter)

	if app.session.layout.current() != current || !tester.Focused(locales.TabSearch()) {
		t.Fatal("refocusing an empty search kept the previous selection")
	}
}
