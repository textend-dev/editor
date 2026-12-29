import { defineLanguageServer } from '@textend/core';

defineLanguageServer({
  languages: ['json', 'jsonc'],
  rootMarkers: ['.git'],
});
