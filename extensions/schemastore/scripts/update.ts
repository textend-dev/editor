import { file, write } from 'bun';

const catalogUrl = 'https://www.schemastore.org/api/json/catalog.json';
const response = await fetch(catalogUrl);

if (!response.ok) {
  throw new Error(`Failed to fetch ${catalogUrl} (HTTP ${response.status})`);
}
const { schemas } = await response.json() as { schemas: { fileMatch?: string[]; url: string }[] };
const entries = schemas
  .filter(({ fileMatch }) => fileMatch?.length)
  .map(({ fileMatch, url }) => `  ${JSON.stringify({ fileMatch, url })},`);

const template = await file(`${import.meta.dir}/catalog.ts.tpl`).text();
const source = template
  .replace('__CATALOG_URL__', catalogUrl)
  .replace('__ENTRIES__', () => entries.join('\n'));

await write(`${import.meta.dir}/../src/catalog.ts`, source);
