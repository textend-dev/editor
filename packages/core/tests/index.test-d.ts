import {
  defineLanguage,
  defineLanguageServer,
  defineLocale,
  defineTheme,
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

const server: LanguageServerOptions = {
  languages: ['typescript'],
  rootMarkers: [['tsconfig.json', 'jsconfig.json'], 'package.json'],
  excludeFeatures: ['formatting'],
};
defineLanguageServer(server);

// @ts-expect-error Server options come from the extension's root settings.
server.section = 'other';

// @ts-expect-error Only known language features can be excluded.
server.excludeFeatures = ['unknown'];

// @ts-expect-error Host bindings are private to the SDK.
import.meta.registerLocale;
// @ts-expect-error
import.meta.registerTheme;
// @ts-expect-error
import.meta.registerLanguage;
// @ts-expect-error
import.meta.registerLanguageServer;
