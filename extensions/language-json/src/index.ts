import { defineLanguage } from '@textend/core';

defineLanguage({
  id: 'json',
  name: 'JSON',
  src: import.meta.resolve('../languages/json.json'),
  files: ['*.json', '*.webmanifest'],
});

defineLanguage({
  id: 'jsonc',
  name: 'JSONC',
  src: import.meta.resolve('../languages/jsonc.json'),
  files: ['*.jsonc', 'tsconfig.json', 'tsconfig.*.json', 'jsconfig.json', 'jsconfig.*.json'],
});
