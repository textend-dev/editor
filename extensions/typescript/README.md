# TypeScript

Connect [Textend](https://github.com/textend-dev/editor) to a language server for JavaScript, JSX, TypeScript and TSX. The default command uses the native language server in TypeScript 7.

## Setup

1. Open **Related…** on the TypeScript extension and enable **TypeScript Language Mode** to recognize all four file types.
2. Install TypeScript 7. If `tsc` is unavailable to Textend or points to an older version, set **Command** to the full path of the TypeScript 7 executable.
3. In **Settings → Extensions → TypeScript**, turn on **Enable Language Server**. The server starts when you open a matching file.

To use a different server, set **Command** and **Arguments** to its stdio launch command. Enter each argument separately. Turning off the server keeps these settings and leaves syntax highlighting available.

TypeScript uses your project's compiler settings. To check types in JavaScript and JSX, enable `checkJs` in the project or add `// @ts-check` to an individual file.
