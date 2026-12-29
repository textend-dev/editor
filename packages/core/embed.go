// Package core 提供由扩展宿主加载的 TypeScript 模块。
package core

import _ "embed"

// Name 是扩展导入 SDK 时使用的模块名。
const Name = "@textend/core"

// Source 与生成 npm 类型声明的入口共用同一份源码。
//
//go:embed src/index.ts
var Source string
