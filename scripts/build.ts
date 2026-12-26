import {
  $,
  argv,
  file,
  fileURLToPath,
  Glob,
  gunzipSync,
  gzipSync,
  pathToFileURL,
  write,
} from 'bun';

import config from '../mygo.json' with { type: 'json' };
import { collectLicenses } from './licenses.ts';

interface GoEnvironment {
  GOOS: string;
  GOARCH: string;
  GOHOSTOS: string;
  GOHOSTARCH: string;
  GOROOT: string;
  GOVERSION: string;
}

const root = fileURLToPath(new URL('..', import.meta.url));
const output = root + config.out;
const work = `${output}/.package-${crypto.randomUUID()}`;

$.cwd(root);

const goEnvironment: GoEnvironment = await $`go env -json`.json();
const [platform = `${goEnvironment.GOOS}/${goEnvironment.GOARCH}`, ...args] = argv.slice(2);
const { destination, flags } = parseOptions(args);

// 工具在宿主机运行，只有许可扫描和应用编译使用目标平台。
const env = {
  ...import.meta.env,
  GOOS: goEnvironment.GOHOSTOS,
  GOARCH: goEnvironment.GOHOSTARCH,
  GOROOT: goEnvironment.GOROOT,
  GOFLAGS: '-tags=mygo_nowebview',
  CGO_ENABLED: '0',
  MYGO_INSPECTOR: '0',
};
$.env(env);

// 许可扫描和编译都需要 MyGo 生成的翻译接口。
await $`mkdir -p ${work}/packages/core`;

try {
  await $`cp -R *.go go.mod go.sum mygo.json internal locales resources ${work}/`;
  await $`cp packages/core/*.go packages/core/index.ts ${work}/packages/core/`;
  $.cwd(work);
  await $`go tool mygo generate`;

  const licenses = await collectLicenses({ platform, output, work, env, goVersion: goEnvironment.GOVERSION });
  const project = {
    ...config,
    out: destination,
    resources: [...config.resources.map(path => root + path), licenses],
  };

  await write(`${work}/mygo.json`, JSON.stringify(project));
  await $`go tool mygo build ${flags} -platform ${platform}`;

  if (platform.startsWith('linux/')) {
    await bundleLinuxInstaller(`${destination}/${platform.replace('/', '-')}`);
  }
} finally {
  $.cwd(root);
  await $`rm -rf ${work}`;
}

// 相对输出路径以仓库根目录为准，临时项目会在构建结束后删除。
function parseOptions(args: string[]) {
  let destination = output;
  const flags: string[] = [];
  const options = args.values();

  for (const flag of options) {
    const match = flag.match(/^--?o(?:=(.*))?$/);

    if (!match) {
      flags.push(flag);
      continue;
    }
    const path = match[1] ?? options.next().value;

    if (!path) {
      throw new Error('Missing output directory for -o');
    }
    destination = fileURLToPath(pathToFileURL(path));
  }
  return { destination, flags };
}

// MyGo 生成 Linux 压缩包后才写出 install.sh。
async function bundleLinuxInstaller(directory: string) {
  const [archive] = new Glob('*.tar.gz').scanSync({ cwd: directory, absolute: true });

  if (!archive) {
    throw new Error(`Missing Linux archive in ${directory}`);
  }
  const tar = `${work}/textend.tar`;

  await write(tar, gunzipSync(await file(archive).bytes()));
  await $`tar -rf ${tar} -C ${directory} install.sh`;
  await write(archive, gzipSync(await file(tar).bytes()));
}
