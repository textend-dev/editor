package extension

import (
	"strconv"
	"testing"
	"time"

	"github.com/MoeForge/moejs"
)

func TestExtensionImport(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	store := extensionDir(t, "schemastore", "")
	writeFile(t, store, "package.json", `{"name":"@textend/extension-schemastore","textend":{"id":"schemastore","name":"SchemaStore"},"exports":"./main.ts"}`)
	writeFile(t, store, "main.ts", `
		export { lookup, patterns } from './catalog.ts';
		export default 'private';
		export const schemas = [{ revision: 0 }];
		export async function run(report) { report(++schemas[0].revision); }
		export async function refresh() {}
		export async function find() { return null; }
		export async function fail() { throw Error('catalog failed'); }
		export async function invalid() { return [{ url: undefined }]; }
	`)
	writeFile(t, store, "catalog.ts", `
		export const patterns = ['package.json'];
		let calls = 0;
		export async function lookup(options: { files: string[] }, url: string) {
			options.files.push(...patterns);
			return { files: options.files, url, calls: ++calls };
		}
	`)
	provider := addSource(t, loader, store, Development)

	for index, id := range []string{"json", "yaml"} {
		revision := strconv.Itoa(index + 1)
		checkImport(t, importProbe(t, loader, provider), revision)
		dir := extensionDir(t, id, "")
		writeFile(t, dir, "static.ts", `export { lookup } from '@textend/extension-schemastore';`)
		writeFile(t, dir, "main.ts", `
			const [api, again] = await Promise.all([
				import('@textend/extension-schemastore'),
				import('@textend/extension-schemastore'),
			]);

			if (api !== again || api !== await import('@textend/extension-schemastore') ||
				'default' in api || Object.getPrototypeOf(api) !== null || !Object.isFrozen(api)) throw Error('invalid exports');

			const options = { files: ['custom.json'] };
			api.patterns.push('local');
			const result = await api.lookup(options, 'schema.json');

			if (api.patterns.length !== 2 || options.files.length !== 1 ||
				result.files.join() !== 'custom.json,package.json' || result.url !== 'schema.json' ||
				await api.refresh() !== undefined || await api.find() !== null) throw Error('shared data or invalid result');

			const responses = await Promise.allSettled([
				api.lookup({ files: [() => {}] }, 'invalid'),
				api.invalid(),
				api.fail(),
				import('./static.ts'),
			]);

			if (responses.some(item => item.status !== 'rejected') ||
				!responses[2].reason.message.includes('catalog failed')) throw Error('missing rejection');

			export function run() { return [api.schemas[0].revision, result.calls].join(); }
		`)
		name := addSource(t, loader, dir, Development)
		checkContext(t, loader, name, revision+","+revision)
	}
	checkContext(t, loader, "textend-extension-json", "1,1")
}

// 调用方等待结果时仍能响应反向调用，两个事件循环都不会同步等待对方。
func TestExtensionImportReentry(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	client := extensionDir(t, "client", "")
	store := extensionDir(t, "store", "")
	writeFile(t, client, "main.ts", `
		export async function file() { return 'package.json'; }
		export async function run(report) {
			const { lookup } = await import('textend-extension-store');
			report(await lookup());
		}
	`)
	writeFile(t, store, "main.ts", `
		export async function lookup() {
			const { file } = await import('textend-extension-client');
			return await file();
		}
	`)
	name := addSource(t, loader, client, Development)
	addSource(t, loader, store, Development)
	checkImport(t, importProbe(t, loader, name), "package.json")
}

// importProbe 只在各自的事件循环内调用 run，通过本地回调确定异步操作的先后顺序。
func importProbe(t *testing.T, loader *Loader, name string) <-chan string {
	t.Helper()
	result := make(chan string, 1)
	runOnBackground(t, loader.entries[name].state.(*background), func(runtime *moejs.Runtime, hook moejs.Hook) error {
		report := runtime.Function("report", 1, func(_ *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
			result <- moejs.Arg(args, 0).String()
			return moejs.Undefined(), nil
		})
		_, err := runtime.Call(hook, report)
		return err
	})
	return result
}

func checkImport(t *testing.T, result <-chan string, want string) {
	t.Helper()

	select {
	case got := <-result:
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %q", want)
	}
}

func TestExtensionImportReload(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	store := extensionDir(t, "store", "")
	client := extensionDir(t, "client", "")
	writeFile(t, client, "main.ts", `
		let first;
		export async function run(report) {
			let api;

			try {
				api = await import('textend-extension-store');
			} catch (error) {
				if (!first) return report(error.message.includes('version') ? 'invalid' : 'missing');
				return first.read().then(() => report('stale'), () => report('unavailable'));
			}
			first ??= api;
			report([api.version, 'extra' in api, first.version, await first.read()].join());
		}
	`)
	caller := addSource(t, loader, client, Development)
	check := func(want string) {
		t.Helper()
		checkImport(t, importProbe(t, loader, caller), want)
	}
	check("missing")
	writeFile(t, store, "main.ts", `
		export let version;
		export async function read() { return version; }
		export function run(report) {
			version = 1;
			report('ready');
		}
	`)
	provider := addSource(t, loader, store, Development)
	check("invalid")
	checkImport(t, importProbe(t, loader, provider), "ready")
	check("1,false,1,1")

	if err := loader.Disable(provider); err != nil {
		t.Fatal(err)
	}
	check("unavailable")
	writeFile(t, store, "main.ts", `export const version = 2, extra = true; export async function read() { return version; }`)

	if err := loader.Enable(t.Context(), provider); err != nil {
		t.Fatal(err)
	}
	check("2,true,1,2")
	writeFile(t, store, "main.ts", `export const version = 3; export async function read() { return version; }`)

	if err := loader.Reload(t.Context(), provider); err != nil {
		t.Fatal(err)
	}
	check("3,false,1,3")
	writeFile(t, store, "main.ts", `throw Error('cannot reload')`)

	if loader.Reload(t.Context(), provider) == nil {
		t.Fatal("reloaded broken entry")
	}
	check("unavailable")
	writeFile(t, store, "main.ts", `export const version = 4, extra = true; export async function read() { return version; }`)

	if err := loader.Reload(t.Context(), provider); err != nil {
		t.Fatal(err)
	}
	check("4,true,1,4")

	if err := loader.Reload(t.Context(), caller); err != nil {
		t.Fatal(err)
	}
	check("4,true,4,4")
}

func TestExtensionImportPending(t *testing.T) {
	loader := openPackages(t, t.TempDir())
	store := extensionDir(t, "store", "")
	client := extensionDir(t, "client", "")
	writeFile(t, store, "main.ts", `
		let started, release;
		let requests = 0;
		export async function run(report) {
			started = report;
			release?.();
		}
		export async function wait() {
			started(String(++requests));
			await new Promise(resolve => release = resolve);
		}
	`)
	writeFile(t, client, "main.ts", `
		const { wait } = await import('textend-extension-store');
		export async function run(report) {
			await wait().then(() => report('finished'), () => report('cancelled'));
		}
	`)
	provider := addSource(t, loader, store, Development)
	caller := addSource(t, loader, client, Development)
	start := func(wantCount string) <-chan string {
		t.Helper()
		started := importProbe(t, loader, provider)
		result := importProbe(t, loader, caller)
		checkImport(t, started, wantCount)
		return result
	}
	pending := start("1")

	if err := loader.Reload(t.Context(), provider); err != nil {
		t.Fatal(err)
	}
	checkImport(t, pending, "cancelled")
	pending = start("1")

	if err := loader.Disable(provider); err != nil {
		t.Fatal(err)
	}
	checkImport(t, pending, "cancelled")

	if err := loader.Enable(t.Context(), provider); err != nil {
		t.Fatal(err)
	}
	abandoned := start("1")

	if err := loader.Reload(t.Context(), caller); err != nil {
		t.Fatal(err)
	}
	fresh := start("2")
	importProbe(t, loader, provider)
	checkImport(t, fresh, "finished")

	select {
	case <-abandoned:
		t.Fatal("stopped caller received a result")
	default:
	}
}
