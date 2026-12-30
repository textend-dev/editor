import { defineLanguageServer } from '@textend/core';

defineLanguageServer({
  languages: ['go', 'go.mod', 'go.work', 'go.sum'],
  rootMarkers: ['go.work', 'go.mod', '.git'],
});
