# SchemaStore

Provides [SchemaStore](https://www.schemastore.org/) file patterns and schema URLs to [Textend](https://github.com/textend-dev/editor) extensions.

Enable **SchemaStore** alongside **JSON** to associate schemas with matching JSON and JSONC files. The language server fetches the schemas and decides how to apply overlapping matches. Disabling SchemaStore leaves your own associations in place.

## Extension API

Import `schemas` when SchemaStore is ready. Repeat the import after each reload to get the latest mappings.

```ts
const { schemas } = await import('@textend/extension-schemastore');
```

The array contains one `{ fileMatch, url }` entry for each schema with file patterns, in the original [catalog](https://www.schemastore.org/api/json/catalog.json) order.

The catalog is distributed under the Apache License 2.0. See [NOTICE](NOTICE) for attribution and the full license text.
