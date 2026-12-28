import { defineLanguageServer } from '@textend/core';

defineLanguageServer({
  languages: ['javascript', 'javascriptreact', 'typescript', 'typescriptreact'],
  rootMarkers: [
    ['pnpm-lock.yaml', 'yarn.lock', 'package-lock.json', 'bun.lock'],
    'package.json',
    '.git',
  ],
});
