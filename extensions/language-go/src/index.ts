import { defineLanguage } from '@textend/core';

const mod = import.meta.resolve('../languages/mod.json');

defineLanguage({
  id: 'go',
  name: 'Go',
  src: import.meta.resolve('../languages/go.json'),
  files: ['*.go'],
});

defineLanguage({
  id: 'go.mod',
  name: 'Go Module',
  src: mod,
  files: ['go.mod'],
});

defineLanguage({
  id: 'go.work',
  name: 'Go Workspace',
  src: mod,
  files: ['go.work'],
});

defineLanguage({
  id: 'go.sum',
  name: 'Go Checksum',
  src: import.meta.resolve('../languages/sum.json'),
  files: ['go.sum', 'go.work.sum'],
});
