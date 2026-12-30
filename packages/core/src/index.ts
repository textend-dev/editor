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

export interface LanguageServerOptions {
  /** Language IDs to serve, including modes provided by other extensions. */
  languages: string[];
  /**
   * File or directory names that identify the project root, in priority order.
   * Group names in an array to give them equal priority. The nearest ancestor
   * matching the first applicable group wins. Without a match, Textend uses
   * single-file mode.
   */
  rootMarkers?: (string | string[])[];
}

/** Controls the dynamic LSP configuration for one server registration. */
export interface LanguageServer {
  /**
   * Replaces the entire LSP settings object for existing and future connections.
   * An empty object is an explicit override. User settings and launch options
   * stay unchanged.
   */
  readonly setConfig: (config: Record<string, unknown>) => void;
  /** Removes the override and resumes following the latest user settings. */
  readonly resetConfig: () => void;
}

type DeepReadonly<T> = T extends object ? { readonly [K in keyof T]: DeepReadonly<T[K]> } : T;

/** Effective application settings, including defaults for omitted fields. */
export type AppSettings = DeepReadonly<{
  editor: {
    fontFamily: string;
    lineNumbers: 'on' | 'relative' | 'off';
    noScrollPastEnd: boolean;
  };
  files: { hotExit: 'onExit' | 'onExitAndWindowClose' | 'off' };
  tabs: { position: 'left' | 'right'; width: number };
  theme: string;
}>;

interface SettingsContext<T> {
  /** Returns the current settings snapshot. */
  readonly settings: () => T;
  /**
   * Runs after the effective settings change. Read the initial value with
   * `settings()`. Events are delivered asynchronously, even while the caller awaits
   * initialization. The subscription ends when the caller stops.
   */
  readonly onSettingsChange: (callback: (current: T, previous: T) => void) => void;
}

/** Provides access to the editor's application settings. */
export type AppContext = SettingsContext<AppSettings>;

/** Settings remain readable while the extension is disabled. Unavailable settings are `undefined`. */
export interface ExtensionContext<T = unknown> extends SettingsContext<DeepReadonly<T> | undefined> {
  /** Whether the user has enabled the extension. */
  readonly enabled: () => boolean;
  /** Whether the extension has an active background instance. */
  readonly active: () => boolean;
  /**
   * Receives `ready` for an active instance and each successful replacement.
   * Receives `unavailable` when the instance stops without a replacement.
   * Events are delivered asynchronously, even while the caller awaits
   * initialization. The subscription ends when the caller stops.
   */
  readonly onChange: (callback: (event: 'ready' | 'unavailable') => void | Promise<void>) => void;
}

// 宿主只在 SDK 模块的 import.meta 上注入这些绑定。
interface HostBindings {
  app(): AppContext;
  extension<T>(packageName?: string): ExtensionContext<T>;
  registerLocale(id: string, src: string): void;
  registerTheme(id: string, name: string, appearance: ThemeOptions['appearance'], src: string): void;
  registerLanguage(id: string, name: string, src: string, ...files: string[]): void;
  registerLanguageServer(options: LanguageServerOptions & { rootMarkers: string[][] }): LanguageServer;
}

const host = import.meta as ImportMeta & HostBindings;

/** Returns the application context. */
export function useApp(): AppContext {
  return host.app();
}

/**
 * Returns the current extension's context or that of another extension by
 * its full npm package name. Pass its settings type as `T`.
 */
export function useExtension<T = unknown>(packageName?: string): ExtensionContext<T> {
  return host.extension<T>(packageName);
}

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

/**
 * Registers the extension's language server. Call once per activation with all
 * supported language IDs. Textend reads server options from the top level of
 * the extension's settings.
 */
export function defineLanguageServer({ languages, rootMarkers = [] }: LanguageServerOptions): LanguageServer {
  if (!Array.isArray(languages) || !Array.isArray(rootMarkers)) {
    throw new TypeError('defineLanguageServer requires languages and rootMarkers to be arrays');
  }
  return host.registerLanguageServer({
    languages,
    rootMarkers: rootMarkers.map(marker => typeof marker === 'string' ? [marker] : marker),
  });
}
