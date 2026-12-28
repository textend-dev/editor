import { defineLanguage } from '@textend/core';

const javascript = import.meta.resolve('../languages/javascript.json');
const typescript = import.meta.resolve('../languages/typescript.json');

defineLanguage({
  id: 'javascript',
  name: 'JavaScript',
  src: javascript,
  files: ['*.js', '*.mjs', '*.cjs'],
});

defineLanguage({
  id: 'javascriptreact',
  name: 'JSX',
  src: javascript,
  files: ['*.jsx'],
});

defineLanguage({
  id: 'typescript',
  name: 'TypeScript',
  src: typescript,
  files: ['*.ts', '*.mts', '*.cts'],
});

defineLanguage({
  id: 'typescriptreact',
  name: 'TSX',
  src: typescript,
  files: ['*.tsx'],
});
