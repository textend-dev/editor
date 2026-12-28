import { defineLanguageServer } from '@textend/core';

defineLanguageServer({
  languages: ['javascript', 'javascriptreact', 'typescript', 'typescriptreact'],
  section: 'languageServer',
  rootMarkers: [
    ['pnpm-lock.yaml', 'yarn.lock', 'package-lock.json', 'bun.lock'],
    'package.json',
    '.git',
  ],
});
