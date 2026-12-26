// 包名导入指向生成的 index.d.ts。
import { defineLocale, defineTheme, defineLanguage, defineLanguageServer } from '@textend/core';

defineLocale({ id: 'zh', src: import.meta.resolve('./locales/zh.json') });
defineTheme({
  id: 'dusk',
  name: 'Dusk',
  appearance: 'dark',
  src: import.meta.resolve('./themes/dusk.json'),
});
defineLanguage({
  id: 'typescript',
  name: 'TypeScript',
  src: import.meta.resolve('./languages/typescript.json'),
  files: ['*.ts'],
});
defineLanguageServer({
  languages: ['typescript'],
  section: 'languageServer',
  rootMarkers: [['tsconfig.json', 'jsconfig.json'], 'package.json'],
  excludeFeatures: ['formatting'],
});

// @ts-expect-error 宿主的私有绑定不能出现在扩展的 ImportMeta 上。
import.meta.registerLocale('zh', './zh.json');
// @ts-expect-error 只允许宿主支持的语言服务能力。
defineLanguageServer({ languages: ['typescript'], section: 'server', excludeFeatures: ['unknown'] });
