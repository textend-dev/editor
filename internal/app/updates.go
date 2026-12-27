package app

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/textend-dev/editor/locales"
	"golang.org/x/mod/semver"
)

const releasesURL = "https://github.com/textend-dev/editor/releases"

// latestRelease 从 GitHub 的最新发布链接读取版本标签，不下载页面正文。
func latestRelease(releases string) (string, error) {
	client := http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := client.Head(releases + "/latest")

	if err != nil {
		return "", fmt.Errorf("contact GitHub: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode < 300 || response.StatusCode >= 400 {
		return "", fmt.Errorf("unexpected response from GitHub: %s", response.Status)
	}
	location, err := response.Location()

	if err != nil {
		return "", fmt.Errorf("read GitHub release link: %w", err)
	}
	tag, ok := strings.CutPrefix(location.String(), releases+"/tag/")

	if !ok || !semver.IsValid(tag) {
		return "", fmt.Errorf("unexpected GitHub release link: %s", location)
	}
	return tag, nil
}

// checkForUpdates 复用正在进行的查询，将结果交给最后一次请求的窗口。
func (app *App) checkForUpdates(window *mygo.Window) error {
	app.updateWindow = app.parentWindow(window)

	if app.isCheckingUpdates {
		return nil
	}
	app.isCheckingUpdates = true

	go func() {
		latest, err := latestRelease(releasesURL)
		mygo.RunOnMain(func() { app.finishUpdateCheck(latest, err) })
	}()
	return nil
}

// finishUpdateCheck 在主线程显示结果，窗口已关闭时丢弃本次提示。
func (app *App) finishUpdateCheck(latest string, err error) {
	window := app.updateWindow
	app.isCheckingUpdates = false
	app.updateWindow = nil

	if app.isQuitting || app.window.native != window {
		return
	}
	if err != nil {
		_ = app.showError(window, locales.ErrorCheckForUpdates(), err)
		return
	}
	current := mygo.App.Version()

	if mygo.IsDev() {
		current = ""
	}
	shouldOpen, err := app.dialogs.ShowUpdate(window, current, latest)

	if err != nil {
		_ = app.showError(window, locales.ErrorShowUpdate(), err)
		return
	}
	if shouldOpen {
		if err := mygo.Shell.OpenExternal(releasesURL + "/tag/" + latest); err != nil {
			_ = app.showError(window, locales.ErrorOpenRelease(), err)
		}
	}
}

// updateMessage 比较构建版本与发布标签，开发版只显示可用版本。
func updateMessage(current, latest string) mygo.MessageOptions {
	options := mygo.MessageOptions{
		Title:   "Textend",
		Type:    mygo.MessageInfo,
		Buttons: []string{locales.DialogOk()},
	}
	version := "v" + strings.TrimPrefix(current, "v")

	if semver.IsValid(version) {
		options.Detail = locales.UpdateCurrentVersion(version)

		if semver.Compare(latest, version) <= 0 {
			options.Message = locales.UpdateUpToDate()
			return options
		}
	}
	options.Message = locales.UpdateAvailable(latest)
	options.Buttons = []string{locales.UpdateViewRelease(), locales.DialogCancel()}
	options.CancelButton = 1
	return options
}
