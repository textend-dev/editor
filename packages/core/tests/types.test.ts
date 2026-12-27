import { expectTypeOf, test } from 'bun:test';

import type {
  defineLanguage,
  defineLanguageServer,
  defineLocale,
  defineTheme,
  LanguageServerOptions,
} from '@textend/core';

test('扩展可以声明界面语言、主题和文档语言', () => {
  expectTypeOf<typeof defineLocale>().toBeCallableWith({ id: 'zh', src: './locales/zh.json' });
  expectTypeOf<typeof defineTheme>().toBeCallableWith({
    id: 'dusk',
    name: 'Dusk',
    appearance: 'dark',
    src: './themes/dusk.json',
  });
  expectTypeOf<typeof defineLanguage>().toBeCallableWith({
    id: 'typescript',
    name: 'TypeScript',
    src: './languages/typescript.json',
    files: ['*.ts'],
  });
});

test('语言服务器支持分组查找项目根目录，只能排除已知能力', () => {
  expectTypeOf<typeof defineLanguageServer>().toBeCallableWith({
    languages: ['typescript'],
    section: 'languageServer',
    rootMarkers: [['tsconfig.json', 'jsconfig.json'], 'package.json'],
    excludeFeatures: ['formatting'],
  });
  expectTypeOf<['unknown']>().not.toMatchTypeOf<LanguageServerOptions['excludeFeatures']>();
});

test('扩展的 import.meta 不暴露宿主注册函数', () => {
  expectTypeOf<ImportMeta>().not.toHaveProperty('registerLocale');
  expectTypeOf<ImportMeta>().not.toHaveProperty('registerTheme');
  expectTypeOf<ImportMeta>().not.toHaveProperty('registerLanguage');
  expectTypeOf<ImportMeta>().not.toHaveProperty('registerLanguageServer');
});
