import { $, Glob, argv, file } from 'bun';
import { writeFile } from 'node:fs/promises';
import { dirname } from 'node:path';

import { workspaces } from '../package.json' with { type: 'json' };

async function findWorkspace(tag: string | undefined) {
  for (const pattern of workspaces) {
    const manifests = new Glob(`${pattern}/package.json`);

    for await (const path of manifests.scan()) {
      const { name, version, private: isPrivate } = await file(path).json();

      if (!isPrivate && tag === `${name}@${version}`) {
        return { name, directory: dirname(path) };
      }
    }
  }
  throw new Error(`No workspace matches tag "${tag}"`);
}

const { name, directory } = await findWorkspace(argv[2]);
await $`bun run typecheck 1>&2`;

let license = await file('LICENSE').text();

// 包含 MyGo 译文或语法规则的扩展保留原作者署名。
const mygoExtensions = [
  '@textend/extension-locale-zh',
  '@textend/extension-language-go',
  '@textend/extension-language-typescript',
];

if (mygoExtensions.includes(name)) {
  license = license.replace(/^Copyright .+$/m, '$&\nCopyright (c) 2026 MyGo contributors');
}

const target = `${directory}/LICENSE`;
await writeFile(target, license, { flag: 'wx' });

try {
  await $`bun pm pack --quiet --destination ${import.meta.dir}/../build`.cwd(directory);
} finally {
  await file(target).delete();
}
