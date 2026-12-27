import { $, Glob, file, hash, write } from 'bun';

interface Build {
  platform: string;
  output: string;
  work: string;
  goVersion: string;
  env: {
    GOOS: string;
    GOARCH: string;
    GOROOT: string;
    GOFLAGS: string;
  };
}

const scannerVersion = 'v2.0.1';

// Go 模块扫描不涵盖标准库和字符数据的全部署名。
export async function collectLicenses(build: Build) {
  const directory = await scanDependencies(build);
  const root = build.env.GOROOT;

  // Homebrew 将 Go 的 LICENSE 放在 GOROOT 上一级。
  const license = file(`${root}/LICENSE`);
  const standard = (await license.exists()) ? license : file(`${root}/../LICENSE`);

  await write(`${directory}/go/LICENSE`, standard);
  await write(`${directory}/go/NOTICE`, await sourceNotices(root, build.platform));

  const purego = `${directory}/github.com/ebitengine/purego`;

  if (await file(`${purego}/LICENSE`).exists()) {
    await write(`${purego}/NOTICE`, await puregoCredits());
  }
  await collectCharacterData(directory, build);
  return directory;
}

// 扫描器在宿主机运行，依赖列表取决于目标平台和 MyGo 的构建标签。
async function scanDependencies({ platform, env, work, output, goVersion }: Build) {
  const host = `${env.GOOS}-${env.GOARCH}-${goVersion}`;
  const tools = `${output}/tools/${host}/${scannerVersion}`;
  const scanner = `${tools}/go-licenses${env.GOOS === 'windows' ? '.exe' : ''}`;

  if (!(await file(scanner).exists())) {
    await $`GOBIN=${tools} go install github.com/google/go-licenses/v2@${scannerVersion}`;
  }
  const directory = `${work}/licenses`;
  const [GOOS, GOARCH] = platform.split('/');
  const GOFLAGS = `${env.GOFLAGS},mygo_nodownload,mygo_noinspector`;
  const app = (await $`go list`.text()).trim();

  await $`${scanner} save . --ignore ${app} --save_path ${directory}`.env({
    ...env,
    GOOS,
    GOARCH,
    GOFLAGS,
  });
  return directory;
}

async function moduleInfo(name: string): Promise<{ Dir: string; Version: string }> {
  return $`go list -m -json ${name}`.json();
}

// purego 的根许可没有列出每份源码的版权行。
async function puregoCredits() {
  const { Dir } = await moduleInfo('github.com/ebitengine/purego');
  const sources = new Glob('**/*.{go,s,h}').scanSync({ cwd: Dir, absolute: true });
  const authors = new Set<string>();
  const copyright = /^\/\/ (?:SPDX-FileCopyrightText:|Copyright) (.+)$/gm;

  for (const source of sources) {
    if (source.endsWith('_test.go')) {
      continue;
    }
    const contents = await file(source).text();

    for (const match of contents.matchAll(copyright)) {
      authors.add(`Copyright ${match[1]}`);
    }
  }
  return Array.from(authors).sort().join('\n') + '\n';
}

// 部分标准库文件单独保留了原作者的版权声明。
async function sourceNotices(root: string, platform: string) {
  async function readNotice(source: string, pattern: RegExp) {
    const text = await file(`${root}/src/${source}`).text();
    return extract(text, pattern).replace(/^\/\/ ?/gm, '');
  }

  const sections: string[] = [];

  if (platform.endsWith('/amd64')) {
    const inferno = /(^\/\/ Derived from Inferno.*?)^\/\/go:build/ms;
    sections.push(await readNotice('runtime/memmove_amd64.s', inferno));
  }
  const sun = /(^\/\/ Copyright [^\n]*Sun Microsystems.*?)^\/\/ =+/ms;

  for (const source of ['math/log.go', 'math/cbrt.go', 'math/exp.go']) {
    sections.push(await readNotice(source, sun));
  }
  return sections.join('\n\n') + '\n';
}

function extract(text: string, pattern: RegExp) {
  const part = pattern.exec(text)?.[1];

  if (!part) {
    throw new Error(`Missing notice: ${pattern}`);
  }
  return part.trim();
}

// 字符数据有独立的许可，版本取自依赖中生成的 Unicode 表。
async function collectCharacterData(directory: string, { output, work }: Build) {
  const typesetting = await moduleInfo('github.com/go-text/typesetting');
  const text = await moduleInfo('golang.org/x/text');
  const tables = await file(`${typesetting.Dir}/internal/unicodedata/word_break.go`).text();
  const version = extract(tables, /^\/\/ Unicode version: ([\d.]+)$/m);

  const sources = {
    'unicode/ReadMe.txt': `https://www.unicode.org/Public/${version}/ucd/ReadMe.txt`,
    'unicode/LICENSE': 'https://www.unicode.org/license.txt',
    'icu-data/LICENSE':
      'https://raw.githubusercontent.com/unicode-org/icu-data/6eac2f4d349d9f4a0825103bb41845d8e5ab7add/LICENSE',
    'whatwg-encoding/LICENSE':
      'https://raw.githubusercontent.com/whatwg/encoding/45c90d7e46727d282aaf7794fbae60973831749b/LICENSE',
  };

  // 各目标平台共用同一份字符数据。
  const cache = `${output}/character-data-${typesetting.Version}-${text.Version}`;
  await $`mkdir -p ${cache}`;

  for (const [name, url] of Object.entries(sources)) {
    const path = `${cache}/${hash(url).toString(16)}`;

    if (!file(path).size) {
      await downloadLicense(url, `${work}/download`, path);
    }
    await write(`${directory}/${name}`, file(path));
  }
}

async function downloadLicense(url: string, pending: string, path: string) {
  const response = await fetch(url, { signal: AbortSignal.timeout(30000) });
  const contents = await response.bytes();

  if (!response.ok || !contents.length) {
    throw new Error(`Invalid license from ${url} (HTTP ${response.status}, ${contents.length} bytes)`);
  }
  await write(pending, contents);
  await $`mv ${pending} ${path}`;
}
