package app

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestLatestRelease(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		status   int
		location string
		want     string
		hasError bool
	}{
		{"published", 302, "/releases/tag/v1.10.0", "v1.10.0", false},
		{"missing tag", 302, "/releases", "", true},
		{"foreign host", 302, "https://example.org/releases/tag/v1.0.0", "", true},
		{"different repository", 302, "/other/releases/tag/v1.0.0", "", true},
		{"invalid tag", 302, "/releases/tag/nightly", "", true},
		{"missing location", 302, "", "", true},
		{"unexpected page", 200, "", "", true},
		{"rate limited", 403, "", "", true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodHead || r.URL.Path != "/releases/latest" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				if testCase.location != "" {
					w.Header().Set("Location", testCase.location)
				}
				w.WriteHeader(testCase.status)
			}))
			defer server.Close()

			got, err := latestRelease(server.URL + "/releases")

			if got != testCase.want || (err != nil) != testCase.hasError {
				t.Fatalf("latestRelease = %q, %v", got, err)
			}
		})
	}
}

func TestUpdateMessage(t *testing.T) {
	for _, testCase := range []struct {
		current, latest, message string
		hasReleaseLink           bool
	}{
		{"v1.2.3", "v1.2.3", "Textend is up to date.", false},
		{"1.10.0", "v1.9.0", "Textend is up to date.", false},
		{"1.9.0", "v1.10.0", "Textend v1.10.0 is available.", true},
		{"1.0.0-beta.1", "v1.0.0", "Textend v1.0.0 is available.", true},
		{"", "v0.1.0", "Textend v0.1.0 is available.", true},
	} {
		options := updateMessage(testCase.current, testCase.latest)
		buttons := []string{"OK"}

		if testCase.hasReleaseLink {
			buttons = []string{"View Release", "Cancel"}
		}
		if options.Message != testCase.message || !slices.Equal(options.Buttons, buttons) || options.CancelButton != len(buttons)-1 {
			t.Errorf("current %q, latest %q: %q %v, cancel %d", testCase.current, testCase.latest, options.Message, options.Buttons, options.CancelButton)
		}
	}
}

// TestUpdateMessageLocale 验证中文提示中的版本号以及查看发布页和取消按钮的顺序。
func TestUpdateMessageLocale(t *testing.T) {
	tester := ui.NewTester(func() {}, 100, 100)
	t.Cleanup(tester.Close)
	installChinesePack(t)
	tester.SetLocale("zh")
	defer tester.SetLocale("")

	options := updateMessage("0.1.0", "v0.2.0")

	if options.Message != "发现新版本 Textend v0.2.0。" || options.Detail != "当前版本为 Textend v0.1.0。" ||
		!slices.Equal(options.Buttons, []string{"查看发布页", "取消"}) || options.CancelButton != 1 {
		t.Fatalf("unexpected update dialog: %+v", options)
	}
}

// TestUpdateCheckAfterWindowReopens 验证重开窗口后丢弃旧窗口的更新结果。
func TestUpdateCheckAfterWindowReopens(t *testing.T) {
	app, dialogs := newTestApp(t)
	item := app.menu().ItemByID("check-updates")
	commands := app.resolvePalette("check-updates", app.paletteContext()).Items

	if item == nil || item.Click == nil || len(commands) != 1 || commands[0].Run == nil {
		t.Fatal("missing update menu item or palette command")
	}

	// 模拟关窗时仍在查询，重开后只有再次请求才应收到结果。
	app.isCheckingUpdates = true
	app.updateWindow = &mygo.Window{}
	app.window.native = &mygo.Window{}
	app.finishUpdateCheck("v1.0.0", nil)

	if len(dialogs.updatePrompts) != 0 || app.isCheckingUpdates {
		t.Fatal("stale result reached the new window or blocked a new request")
	}
	app.isCheckingUpdates = true
	item.Click(item, app.window.native)
	app.window.native = &mygo.Window{}

	if err := commands[0].Run(nil); err != nil {
		t.Fatal(err)
	}
	app.finishUpdateCheck("v1.1.0", nil)

	if !slices.Equal(dialogs.updatePrompts, []string{"v1.1.0"}) || app.isCheckingUpdates || app.updateWindow != nil {
		t.Fatal("expected one result for the last requesting window")
	}
	app.isCheckingUpdates = true
	item.Click(item, app.window.native)
	app.finishUpdateCheck("", errors.New("offline"))

	if len(dialogs.errors) != 1 || len(dialogs.updatePrompts) != 1 || app.isCheckingUpdates {
		t.Fatal("failed check should show only the error and allow another check")
	}
}
