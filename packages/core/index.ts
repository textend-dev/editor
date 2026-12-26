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

// 宿主只在 SDK 模块的 import.meta 上注入这些绑定。
interface HostBindings {
  registerLocale(id: string, src: string): void;
}

const host = import.meta as ImportMeta & HostBindings;

/** Adds a display language to the editor during extension activation. */
export function defineLocale({ id, src }: LocaleOptions): void {
  host.registerLocale(id, src);
}
