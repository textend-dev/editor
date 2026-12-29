# @textend/core

TypeScript declarations for Textend extensions. The editor provides the module at runtime, so you can ship your TypeScript source and resources directly.

Use Core 0.2.0 with the version of Textend built from the same source. Textend v0.2.1 and earlier lack these APIs.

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

All four functions return `void`. Textend applies the definitions together once the entry finishes successfully and removes them when the extension stops.

## Build the SDK locally

In the editor repository, TypeScript resolves `@textend/core` directly to `packages/core/src/index.ts`. After `bun ci`, you can edit the SDK and run `bun run typecheck` without building it first.

To try the SDK in a separate extension, run these commands from the repository root. The second command checks the workspace and packs the SDK. Core’s `prepack` script generates `dist/index.d.ts` just before packing.

```sh
bun ci
bun scripts/pack.ts @textend/core@0.2.0
```

In your extension directory, install the archive from the editor’s `build/` directory.

```sh
bun add --dev /path/to/editor/build/textend-core-0.2.0.tgz
```

## License

[MIT](https://github.com/textend-dev/editor/blob/develop/LICENSE)
