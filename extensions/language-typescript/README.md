# TypeScript Language Mode

Adds syntax highlighting, bracket matching, automatic indentation and folding to [Textend](https://github.com/textend-dev/editor). These features work offline without Node.js, TypeScript or a language server.

| Language mode | File extensions |
| --- | --- |
| JavaScript | `.js`, `.mjs`, `.cjs` |
| JSX | `.jsx` |
| TypeScript | `.ts`, `.mts`, `.cts` |
| TSX | `.tsx` |

Textend selects the mode from the filename. To change it for the current tab, click the language name in the status bar or run `language` in the command palette.

JSX and TSX use the JavaScript and TypeScript rules respectively. Keywords in JSX text may be highlighted as code.
