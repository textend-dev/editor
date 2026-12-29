import { $, Glob } from 'bun';

const root = `${import.meta.dir}/..`;
const tag = import.meta.env.GITHUB_REF_NAME;

if (!tag) {
  throw new Error('Missing GITHUB_REF_NAME');
}
$.cwd(root);
await publish(tag);

// 只有草稿允许重传附件，已发布的版本保持不变。
async function publish(tag: string) {
  const release = await findRelease(tag);

  if (release && !release.isDraft) {
    return;
  }
  const files = Array.from(new Glob('release/*').scanSync({ cwd: root })).sort();

  if (!files.length) {
    throw new Error('Missing release assets');
  }

  if (release === null) {
    await $`gh release create ${tag} ${files} --verify-tag --notes-file "$RUNNER_TEMP/notes.md"`;
    return;
  }
  await $`gh release upload ${tag} ${files} --clobber`;
  await $`gh release edit ${tag} --draft=false`;
}

async function findRelease(tag: string): Promise<{ isDraft: boolean } | null> {
  const fields = [
    '-Fquery=@scripts/release.graphql',
    '-Fowner={owner}',
    '-Frepo={repo}',
    `-ftag=${tag}`,
  ];
  const result = await $`gh api graphql ${fields}`.json();

  return result.data.repository.release;
}
