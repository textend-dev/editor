import {
  defineLanguage,
  defineLanguageServer,
  defineLocale,
  defineTheme,
  useApp,
  useExtension,
  type LanguageServerOptions,
} from '@textend/core';

defineLocale({ id: 'zh', src: import.meta.resolve('../locales/zh.json') });
defineTheme({
  id: 'dusk',
  name: 'Dusk',
  appearance: 'dark',
  src: import.meta.resolve('../themes/dusk.json'),
});
defineLanguage({
  id: 'typescript',
  name: 'TypeScript',
  src: import.meta.resolve('../languages/typescript.json'),
  files: ['*.ts'],
});

const options: LanguageServerOptions = {
  languages: ['typescript'],
  rootMarkers: [['tsconfig.json', 'jsconfig.json'], 'package.json'],
};
const server = defineLanguageServer(options);
server.setConfig({ typescript: { preferences: { includePackageJsonAutoImports: 'on' } } });
server.setConfig({});
server.resetConfig();
// @ts-expect-error Only resetConfig removes an override.
server.setConfig(undefined);
// @ts-expect-error Server configuration must be an object.
server.setConfig([]);
// @ts-expect-error Reset takes no arguments.
server.resetConfig({});

// @ts-expect-error Server options come from the extension's root settings.
options.section = 'other';

// @ts-expect-error Marker groups contain file or directory names.
options.rootMarkers = [['package.json', 1]];

const app = useApp();
app.settings().editor.lineNumbers satisfies 'on' | 'relative' | 'off';
app.onSettingsChange((current, previous) => {
  current.tabs.width satisfies number;
  previous.files.hotExit satisfies 'onExit' | 'onExitAndWindowClose' | 'off';
  // @ts-expect-error Settings are read-only, including nested properties.
  current.editor.fontFamily = 'Mono';
});

interface JsonSettings {
  arguments: string[];
  settings: {
    json: { schemas: { url: string; fileMatch: string[] }[] };
  };
}

const extension = useExtension<JsonSettings>();
const json = useExtension<JsonSettings>('@textend/extension-json');
json satisfies typeof extension;
json.enabled() satisfies boolean;
json.active() satisfies boolean;
json.onChange(async event => {
  event satisfies 'ready' | 'unavailable';
});
json.onSettingsChange((current, previous) => {
  current?.settings.json.schemas[0]?.url satisfies string | undefined;
  // @ts-expect-error Nested arrays in earlier snapshots are also read-only.
  previous?.settings.json.schemas[0]?.fileMatch.push('*.json');
  // @ts-expect-error Array elements cannot be edited in place.
  current!.settings.json.schemas[0]!.url = '';
});
// @ts-expect-error Settings can be unavailable.
extension.settings().arguments;
// @ts-expect-error A settings snapshot exposes read-only arrays.
extension.settings()!.arguments[0] = '--stdio';
// @ts-expect-error Without a settings type, the result is unknown.
useExtension().settings()?.command;

// @ts-expect-error Host bindings are private to the SDK.
import.meta.app;
// @ts-expect-error
import.meta.extension;
// @ts-expect-error
import.meta.registerLocale;
// @ts-expect-error
import.meta.registerTheme;
// @ts-expect-error
import.meta.registerLanguage;
// @ts-expect-error
import.meta.registerLanguageServer;
