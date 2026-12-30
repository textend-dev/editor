package extension

import (
	"fmt"
	"testing"

	"github.com/MoeForge/moejs"
	"github.com/textend-dev/editor/internal/settings"
)

// checkContext 在订阅方的事件循环中读取入口记录的结果，排在已投递的通知之后。
func checkContext(t *testing.T, loader *Loader, name, want string) {
	t.Helper()
	state := loader.entries[name].state.(*background)
	runOnBackground(t, state, func(runtime *moejs.Runtime, hook moejs.Hook) error {
		result, err := runtime.Call(hook)

		if err == nil && result.String() != want {
			return fmt.Errorf("got %q, want %q", result.String(), want)
		}
		return err
	})
}

func TestSettingsSnapshots(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	config := settings.New("light").Current()
	loader.SetAppSettings(config)
	const own = "textend-extension-example"
	values := func(pattern string) map[string]any {
		return map[string]any{"schemas": []any{map[string]any{"fileMatch": []any{pattern}}}}
	}
	loader.SetExtensionSettings(own, values("*.json"))
	dir := extensionDir(t, "example", "")
	writeFile(t, dir, "main.ts", `
		import { useApp, useExtension } from '@textend/core';

		const app = useApp();
		const ext = useExtension();
		const initial = ext.settings();
		const match = settings => settings.schemas[0].fileMatch[0];
		if (app !== useApp() || ext !== useExtension('textend-extension-example') ||
			initial !== ext.settings() || match(initial) !== '*.json' || app.settings().tabs.width !== 160) {
			throw Error('unexpected initial context');
		}

		const events = [];
		let last = initial;
		let prior;
		app.onSettingsChange((current, previous) => {
			if (app.settings() === current) events.push(previous.tabs.width + '>' + current.tabs.width);
		});
		ext.onSettingsChange((current, previous) => {
			if (ext.settings() === current && previous === last) events.push(match(previous) + '>' + match(current));
			last = current;
			prior = previous;
		});
		ext.onSettingsChange((current, previous) => {
			if (last !== current || prior !== previous) events.push('different snapshots');
		});
		export function run() { return match(initial) + '|' + events.join(','); }
	`)
	addSource(t, loader, dir, Development)
	checkContext(t, loader, own, "*.json|")
	loader.SetAppSettings(config)
	config.Tabs.Width = 222
	loader.SetAppSettings(config)
	loader.SetExtensionSettings(own, values("*.json"))
	loader.SetExtensionSettings(own, values("*.jsonc"))
	loader.SetExtensionSettings(own, values("*.yaml"))
	checkContext(t, loader, own, "*.json|160>222,*.json>*.jsonc,*.jsonc>*.yaml")
}

func TestExtensionContext(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	provider := extensionDir(t, "json", "")
	const name = "textend-extension-json"
	dir := extensionDir(t, "subscriber", "")
	writeFile(t, dir, "main.ts", `
		import { useExtension } from '@textend/core';

		const json = useExtension('textend-extension-json');
		const events = [];
		json.onChange(async event => {
			await Promise.resolve();
			events.push(event + ' ' + json.enabled() + ' ' + json.active());
		});
		json.onSettingsChange((current, previous) => events.push(previous?.size + '>' + current?.size));
		export function run() { return events.splice(0).join(',') + '|' + json.settings()?.size; }
	`)
	owner := addSource(t, loader, dir, Development)
	check := func(want string) {
		t.Helper()
		checkContext(t, loader, owner, want)
	}
	check("|undefined")

	if _, err := loader.Add(t.Context(), provider, Development); err != nil {
		t.Fatal(err)
	}
	loader.SetExtensionSettings(name, map[string]any{"size": 4})
	writeFile(t, provider, "main.ts", "throw Error('failed')")

	if loader.Enable(t.Context(), name) == nil {
		t.Fatal("enabled broken entry")
	}
	check("undefined>4|4")
	writeFile(t, provider, "main.ts", `
		import { useExtension } from '@textend/core';

		const events = [];
		useExtension().onChange(event => { events.push(event); });
		export function run() { return events.join(','); }
	`)

	if err := loader.Enable(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	check("ready true true|4")
	checkContext(t, loader, name, "ready")

	if err := loader.Reload(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	check("ready true true|4")
	checkContext(t, loader, name, "ready")

	if err := loader.Reload(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	check("ready true true|4")

	if _, err := loader.Install(t.Context(), npmArchive(t, name, "json"), nil); err != nil {
		t.Fatal(err)
	}
	check("|4")

	for _, source := range []Source{Release, Development} {
		if err := loader.Switch(t.Context(), name, source); err != nil {
			t.Fatal(err)
		}
		check("ready true true|4")
	}
	writeFile(t, provider, "main.ts", "throw Error('reload failed')")

	if loader.Reload(t.Context(), name) == nil {
		t.Fatal("reload succeeded")
	}
	check("unavailable true false|4")

	if err := loader.Disable(name); err != nil {
		t.Fatal(err)
	}
	loader.SetExtensionSettings(name, map[string]any{"size": 5})
	check("4>5|5")
	writeFile(t, provider, "main.ts", "export {}")

	if err := loader.Enable(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	check("ready true true|5")

	if err := loader.Disable(name); err != nil {
		t.Fatal(err)
	}
	check("unavailable false false|5")

	if err := loader.Enable(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	if err := loader.Uninstall(name); err != nil {
		t.Fatal(err)
	}
	check("ready true true,5>undefined,unavailable false false|undefined")

	if err := loader.Disable(owner); err != nil {
		t.Fatal(err)
	}
	if len(loader.contexts.views) != 0 {
		t.Fatal("retained stopped subscriber")
	}
}
