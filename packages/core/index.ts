declare global {
  interface ImportMeta {
    /** Resolves a path relative to this module and returns a `textend://` resource URL. */
    resolve(specifier: string): string;
  }
}

export interface LocaleOptions {
  /** Display language tag, such as `zh`. Textend reserves `en` for English. */
  id: string;
  /** URL of the translations JSON file, obtained with `import.meta.resolve()`. */
  src: string;
}

export interface ThemeOptions {
  /** Unique theme ID. Textend reserves `light` and `dark` for its built-in themes. */
  id: string;
  /** Name shown in the theme picker. */
  name: string;
  /** Built-in theme that supplies any colors the variant omits. */
  appearance: 'light' | 'dark';
  /** URL of the theme JSON file, obtained with `import.meta.resolve()`. */
  src: string;
}

export interface LanguageOptions {
  /** Language ID, unique within this extension. */
  id: string;
  /** Name shown in the status bar and language picker. */
  name: string;
  /** URL of the grammar JSON file, obtained with `import.meta.resolve()`. */
  src: string;
  /** File names or glob patterns to match. Omit to allow manual selection only. */
  files?: string[];
}

export type LanguageFeature =
  | 'diagnostics'
  | 'completion'
  | 'hover'
  | 'definition'
  | 'formatting'
  | 'semanticTokens'
  | 'foldingRange';

export interface LanguageServerOptions {
  /** One or more language IDs declared by this extension with `defineLanguage()`. */
  languages: string[];
  /** Key of the server configuration object in this extension's settings. */
  section: string;
  /**
   * File or directory names that identify the project root, in priority order.
   * Group names in an array to give them equal priority. The nearest ancestor
   * matching the first applicable group wins. Without a match, Textend uses
   * single-file mode.
   */
  rootMarkers?: (string | string[])[];
  /** Features to ignore from this server, even if it supports them. */
  excludeFeatures?: LanguageFeature[];
}

// 宿主只在 SDK 模块的 import.meta 上注入这些绑定。
interface HostBindings {
  registerLocale(id: string, src: string): void;
  registerTheme(id: string, name: string, appearance: ThemeOptions['appearance'], src: string): void;
  registerLanguage(id: string, name: string, src: string, ...files: string[]): void;
  registerLanguageServer(options: LanguageServerOptions & { rootMarkers: string[][] }): void;
}

const host = import.meta as ImportMeta & HostBindings;

/** Adds a display language to the editor during extension activation. */
export function defineLocale({ id, src }: LocaleOptions): void {
  host.registerLocale(id, src);
}

/** Defines one theme variant. Call once per variant during extension activation. */
export function defineTheme({ id, name, appearance, src }: ThemeOptions): void {
  host.registerTheme(id, name, appearance, src);
}

/** Defines a document language, its grammar and optional file patterns during extension activation. */
export function defineLanguage({ id, name, src, files = [] }: LanguageOptions): void {
  if (!Array.isArray(files)) throw new TypeError('defineLanguage requires files to be an array');
  host.registerLanguage(id, name, src, ...files);
}

/** Associates a language server with this extension's languages during activation. */
export function defineLanguageServer({
  languages,
  section,
  rootMarkers = [],
  excludeFeatures = [],
}: LanguageServerOptions): void {
  if (!Array.isArray(languages) || !Array.isArray(rootMarkers) || !Array.isArray(excludeFeatures)) {
    throw new TypeError('defineLanguageServer requires languages, rootMarkers and excludeFeatures to be arrays');
  }
  host.registerLanguageServer({
    languages,
    section,
    rootMarkers: rootMarkers.map(marker => typeof marker === 'string' ? [marker] : marker),
    excludeFeatures,
  });
}
