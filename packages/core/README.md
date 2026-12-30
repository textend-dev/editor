# @textend/core

TypeScript declarations for Textend extensions. The editor provides the module at runtime, so you can ship your TypeScript source and resources directly.

## Install

Add the SDK as a development dependency. It declares TypeScript `^7.0.2` as a peer dependency. These examples use Bun, but you can use your preferred package manager. To try an unpublished version, [install a local archive](#build-the-sdk-locally).

```sh
bun add --dev @textend/core
```

Include the SDK in your extension’s `tsconfig.json` so TypeScript recognizes `import.meta.resolve()` even in files that don’t import the SDK.

```json
{
  "compilerOptions": {
    "module": "ESNext",
    "moduleResolution": "bundler",
    "lib": ["ESNext"],
    "types": ["@textend/core"],
    "strict": true,
    "noEmit": true
  }
}
```

## Define extension features

Call the functions you need at the top level of your extension’s `.ts` entry or a module it imports. Resource paths resolve relative to the module that calls `import.meta.resolve()`. For example, `src/index.ts` can load a translation from `locales/zh.json` at the package root.

```ts
import { defineLocale } from '@textend/core';

defineLocale({ id: 'zh', src: import.meta.resolve('../locales/zh.json') });
```

See the [Chinese language pack](https://github.com/textend-dev/editor/tree/develop/extensions/locale-zh) for a complete example with a manifest, entry file and translations.

Use `defineTheme()` for each theme variant and `defineLanguage()` for each document language.

Each extension can register one language server. Call `defineLanguageServer()` once with all supported language IDs in `languages` and optional `rootMarkers`. Textend discovers the server’s capabilities over LSP. Declare server options such as `enabled`, `command` and `arguments` as top-level properties in your extension’s `schema.json`.

The server returned by `defineLanguageServer()` lets you replace the entire LSP `settings` object with `server.setConfig(config)`. The override applies to existing and future connections without restarting the server or writing to the user’s settings file. `server.setConfig({})` sends an empty object. Call `server.resetConfig()` to resume following the latest user settings, including changes saved while the override was active.

You can call the four declaration functions before or after a top-level `await` while the entry is loading. Textend starts enabled extensions concurrently and applies each extension’s definitions together once its entry succeeds. If another active extension already owns a display language tag or theme ID, the entire registration fails.

## Read settings and watch for changes

Use `useApp()` for application settings and `useExtension<T>()` for your own extension. To read another extension’s settings, pass its full npm package name. The type `T` describes that extension’s settings and defaults to `unknown`.

```ts
import { useApp, useExtension } from '@textend/core';

const app = useApp();
const json = useExtension<{ command: string }>('@textend/extension-json');

const font = app.settings().editor.fontFamily;
const command = json.settings()?.command;
```

Both contexts provide `onSettingsChange((current, previous) => …)`. Read the initial snapshot with `settings()`. The callback runs only when the effective settings change. By then, `settings()` returns `current`. Treat snapshots and their nested objects and arrays as read-only. Textend reuses each snapshot as `previous` on the next change.

An extension’s settings remain readable when it’s disabled. If settings are unavailable, `settings()` returns `undefined`. Use `enabled()` to check the user’s choice and `active()` to check whether the background instance is running.

Subscribe with `onChange(callback)` to receive `ready` for an active instance and each successful replacement, or `unavailable` when it stops without a replacement. The subscription takes effect immediately. Events arrive asynchronously, even while your entry is suspended at a top-level `await`. All subscriptions end when your extension stops.

## Call another extension

Extensions can export named async functions and constants. Use a dynamic `import()` with the provider’s full npm package name. For type hints, add the provider to your workspace or install it as a development dependency. TypeScript reads its exports directly.

At runtime, Textend calls the active instance of the provider. If it hasn’t started yet or has stopped, imports and calls reject. Subscribe to `onChange()` to find out when the provider becomes available. Textend never installs or enables it automatically.

Pass JSON values for arguments, results and constants. Each side gets its own copy. An async function can also return nothing (`Promise<void>`). Keep callbacks local to your extension.

Repeated imports from the same provider instance share one snapshot. When `onChange()` reports `ready` after a reload, call `import()` again to see the current exports. Constants you already hold keep their previous values.

Pending calls reject when the provider stops. Saved function references use the new instance once it’s ready.

## Build the SDK locally

In the editor repository, TypeScript resolves `@textend/core` directly to `packages/core/src/index.ts`. After `bun ci`, you can edit the SDK and run `bun run typecheck` without building it first.

To try the SDK in a separate extension, run these commands from the repository root. The second command checks the workspace and packs the SDK. Core’s `prepack` script generates `dist/index.d.ts` just before packing.

```sh
bun ci
bun scripts/pack.ts @textend/core@0.3.0
```

In your extension directory, install the archive from the editor’s `build/` directory.

```sh
bun add --dev /path/to/editor/build/textend-core-0.3.0.tgz
```

## License

[MIT](https://github.com/textend-dev/editor/blob/develop/LICENSE)
