package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/textend-dev/editor/internal/text"
)

const testUTF8BOM = "\xef\xbb\xbf"

func TestSaveUsesCurrentDiskUTF8BOM(t *testing.T) {
	const body = "original text\n"
	const draft = "edited text\n"

	for _, testCase := range []struct {
		name            string
		originalPrefix  string
		externalPrefix  string
		encodingLabel   string
		hasWatcherEvent bool
	}{
		{name: "watcher receives addition", externalPrefix: testUTF8BOM, encodingLabel: "UTF-8 BOM", hasWatcherEvent: true},
		{name: "save discovers removal", originalPrefix: testUTF8BOM, encodingLabel: "UTF-8"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			app.window.hasFocus = func() bool { return true }
			watcher := newFakeWatcherHub()
			app.session.watcher.watchFile = watcher.watch
			path := filepath.Join(t.TempDir(), "notes.txt")

			if err := os.WriteFile(path, []byte(testCase.originalPrefix+body), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := app.openDocument(nil, path, "Could not Open"); err != nil {
				t.Fatal(err)
			}
			doc := app.session.activeDoc()
			doc.Editor.Buffer.Set(draft)

			if err := os.WriteFile(path, []byte(testCase.externalPrefix+body), 0o600); err != nil {
				t.Fatal(err)
			}
			if testCase.hasWatcherEvent {
				watcher.notify(t, doc.Path)

				if label := text.EncodingLabel(doc); label != testCase.encodingLabel || doc.Editor.Buffer.String() != draft || !doc.IsDirty() {
					t.Errorf("after external update, encoding = %q, buffer = %q, dirty = %t", label, doc.Editor.Buffer.String(), doc.IsDirty())
				}
			}
			if err := app.saveActive(nil); err != nil {
				t.Fatal(err)
			}
			assertUTF8BOMDiskText(t, path, testCase.externalPrefix+draft)

			if label := text.EncodingLabel(doc); label != testCase.encodingLabel || doc.IsDirty() || dialogs.diskChangePrompts != 0 || len(dialogs.errors) != 0 {
				t.Errorf("after save, encoding = %q, dirty = %t, prompts = %d, errors = %v", label, doc.IsDirty(), dialogs.diskChangePrompts, dialogs.errors)
			}
		})
	}
}

// TestSessionRestoreUsesCurrentDiskUTF8BOM 验证恢复时接受外部修改过的 BOM。
func TestSessionRestoreUsesCurrentDiskUTF8BOM(t *testing.T) {
	const body = "unchanged text\r\n"

	for _, testCase := range []struct {
		name           string
		originalPrefix string
		externalPrefix string
		encodingLabel  string
	}{
		{name: "addition", externalPrefix: testUTF8BOM, encodingLabel: "UTF-8 BOM"},
		{name: "removal", originalPrefix: testUTF8BOM, encodingLabel: "UTF-8"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			original, _ := newTestApp(t)
			path := filepath.Join(t.TempDir(), "notes.txt")

			if err := os.WriteFile(path, []byte(testCase.originalPrefix+body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := original.session.open(path); err != nil {
				t.Fatal(err)
			}
			if err := original.saveSession(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(testCase.externalPrefix+body), 0o600); err != nil {
				t.Fatal(err)
			}

			restored, _ := newTestApp(t)
			restored.sessionStore = original.sessionStore

			if isRestored, err := restored.restoreSession(); !isRestored || err != nil {
				t.Fatalf("restoreSession = (%v, %v), want (true, nil)", isRestored, err)
			}
			doc := restored.session.activeDoc()

			if label, actual := text.EncodingLabel(doc), text.WithLineEndings(doc.Editor.Buffer); label != testCase.encodingLabel || actual != body || doc.IsDirty() {
				t.Errorf("after restore, encoding = %q, buffer = %q, dirty = %t", label, actual, doc.IsDirty())
			}
			if err := restored.saveActive(nil); err != nil {
				t.Fatal(err)
			}
			assertUTF8BOMDiskText(t, path, testCase.externalPrefix+body)
		})
	}
}

func TestSavePreservesReopenedUTF8BOMOnUnchangedDisk(t *testing.T) {
	const body = "original text\n"

	for _, testCase := range []struct {
		encoding       string
		originalPrefix string
		wantPrefix     string
	}{
		{encoding: "UTF-8", originalPrefix: testUTF8BOM},
		{encoding: "UTF-8 BOM", wantPrefix: testUTF8BOM},
	} {
		t.Run(testCase.encoding, func(t *testing.T) {
			app, dialogs := newTestApp(t)
			path := filepath.Join(t.TempDir(), "notes.txt")

			if err := os.WriteFile(path, []byte(testCase.originalPrefix+body), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := app.openDocument(nil, path, "Could not Open"); err != nil {
				t.Fatal(err)
			}
			if err := app.applyEncoding(nil, false, testCase.encoding); err != nil {
				t.Fatal(err)
			}
			assertUTF8BOMDiskText(t, path, testCase.originalPrefix+body)

			if err := app.saveActive(nil); err != nil {
				t.Fatal(err)
			}
			assertUTF8BOMDiskText(t, path, testCase.wantPrefix+body)

			if label := text.EncodingLabel(app.session.activeDoc()); label != testCase.encoding || len(dialogs.errors) != 0 {
				t.Errorf("chosen encoding = %q, want %q, errors = %v", label, testCase.encoding, dialogs.errors)
			}
		})
	}
}

// assertUTF8BOMDiskText 比较包含 BOM 和逐行行尾的完整文件内容。
func assertUTF8BOMDiskText(t *testing.T, path, want string) {
	t.Helper()

	if actual, err := os.ReadFile(path); err != nil || string(actual) != want {
		t.Errorf("disk = (%q, %v), want (%q, nil)", actual, err, want)
	}
}
