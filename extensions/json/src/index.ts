import { defineLanguageServer, useExtension } from '@textend/core';

type SchemaStore = typeof import('@textend/extension-schemastore');

interface Settings {
  enabled: boolean;
  settings: { json: { schemas: SchemaStore['schemas'] } };
}

const server = defineLanguageServer({
  languages: ['json', 'jsonc'],
  rootMarkers: ['.git'],
});
const extension = useExtension<Settings>();
const store = useExtension('@textend/extension-schemastore');
let catalog: Promise<SchemaStore> | undefined;

async function update(reload: boolean) {
  const current = extension.settings();

  if (!current?.enabled || !current.settings?.json?.schemas || !store.active()) {
    if (catalog) {
      catalog = undefined;
      server.resetConfig();
    }
    return;
  }
  if (reload || !catalog) catalog = import('@textend/extension-schemastore');
  const request = catalog;
  const schemas = (await request.catch(() => undefined))?.schemas;

  // 读取期间可能重载了目录，也可能保存了新的用户关联。
  if (request !== catalog || current !== extension.settings()) return;

  if (!schemas) {
    catalog = undefined;
    server.resetConfig();
    return;
  }
  const { settings } = current;
  server.setConfig({
    ...settings,
    json: { ...settings.json, schemas: [...settings.json.schemas, ...schemas] },
  });
}

store.onChange(event => update(event === 'ready'));
extension.onSettingsChange(() => update(false));
