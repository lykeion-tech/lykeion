import { createHash } from 'node:crypto';
import { createWriteStream } from 'node:fs';
import { mkdir, rm } from 'node:fs/promises';
import path from 'node:path';
import { Readable } from 'node:stream';
import { pipeline } from 'node:stream/promises';
import type { ReadableStream } from 'node:stream/web';
import { ROOTFS } from './wsl-rootfs.js';
import {
  DISTRO,
  decodeWslOutput,
  virtualizationOff,
  wslExe,
  type Exec,
  type WslDistro,
  type WslState,
} from './wsl.js';

export type SetupStep =
  'download' | 'verify' | 'import' | 'packages' | 'harden' | 'restart' | 'done';

// WslSetupError carries the WSL state the failure revealed, so the UI can show
// that state instead of a generic error.
export class WslSetupError extends Error {
  constructor(
    message: string,
    readonly state?: WslState,
  ) {
    super(message);
  }
}

const VIRTUALIZATION_OFF = 'Virtualization is off on this PC.';
const NOT_VERIFIED =
  'Lykeion could not verify the Linux download. Check your connection and try again.';
const NOT_INSTALLED = 'Lykeion could not install Linux on this PC.';
const NOT_DOWNLOADED = 'Lykeion could not download Linux. Check your connection and try again.';
const NO_TOOLS = 'Lykeion could not install its tools. Check your connection and try again.';

// download streams the rootfs to `file` while hashing it, so the ~390 MB image
// is never held in memory. It resolves to the digest and size it saw. A
// connection that sends nothing for stallMs is aborted.
async function download(fetcher: typeof fetch, file: string, stallMs: number) {
  const abort = new AbortController();
  let timer: NodeJS.Timeout | undefined;
  const watch = () => {
    clearTimeout(timer);
    timer = setTimeout(() => abort.abort(), stallMs);
  };
  try {
    watch();
    let res = await fetcher(ROOTFS.url, { signal: abort.signal }).catch(() => null);
    if (res?.status === 404) {
      watch();
      res = await fetcher(ROOTFS.fallbackUrl, { signal: abort.signal }).catch(() => null);
    }
    if (!res?.ok || !res.body) throw new Error(NOT_DOWNLOADED);
    const hash = createHash('sha256');
    let bytes = 0;
    await pipeline(
      Readable.fromWeb(res.body as ReadableStream<Uint8Array>),
      async function* (source: AsyncIterable<Buffer>) {
        for await (const chunk of source) {
          watch();
          hash.update(chunk);
          bytes += chunk.length;
          yield chunk;
        }
      },
      createWriteStream(file),
      { signal: abort.signal },
    ).catch(() => {
      throw new Error(NOT_DOWNLOADED);
    });
    return { sha256: hash.digest('hex'), bytes };
  } finally {
    clearTimeout(timer);
  }
}

// importFailure names wsl.exe's untranslated error code, if it gave one.
function importFailure(text: string): string {
  const code = /Wsl\/[\w/]+|WSL_E_\w+|HCS_E_\w+|0x8[0-9a-f]{7}/i.exec(text)?.[0];
  return code ? `${NOT_INSTALLED} (${code})` : NOT_INSTALLED;
}

type SetupOptions = {
  distro: WslDistro;
  exec: Exec;
  fetch: typeof fetch;
  dataDir: string;
  setupScript: string;
  onStep: (s: SetupStep) => void;
  rootfs?: { sha256: string; bytes: number };
  stallMs?: number;
};

let running = false;

// setupDistro imports the Lykeion distro if it is missing, then runs the
// setup script as root and restarts it so /etc/wsl.conf takes effect. A stale
// distro (an unfinished or older setup) only reruns the script. Only one setup
// runs at a time. `rootfs` overrides the expected digest and size, and
// `stallMs` the download's stall timeout, for tests.
export async function setupDistro(opts: SetupOptions): Promise<void> {
  if (running) throw new WslSetupError('Setup is already running.');
  running = true;
  try {
    await setup(opts);
  } finally {
    running = false;
  }
}

async function setup(opts: SetupOptions): Promise<void> {
  const { distro, onStep } = opts;
  const expected = opts.rootfs ?? ROOTFS;
  const wsl = (args: string[], timeout: number) =>
    opts.exec(wslExe(), args, { timeout, env: { ...process.env, WSL_UTF8: '1' } });
  // registered is null when wsl.exe gave no answer. --quiet prints bare
  // names; with no distros it exits nonzero with prose that never equals one.
  const registered = async () => {
    const list = await wsl(['--list', '--quiet'], 30_000).catch(() => null);
    if (!list) return null;
    return decodeWslOutput(list.stdout)
      .split(/\r?\n/)
      .some((line) => line.trim() === DISTRO);
  };

  const state = await distro.state();
  if (state === 'no-virtualization') throw new WslSetupError(VIRTUALIZATION_OFF, state);
  if (state === 'no-wsl' || state === 'wsl1-only')
    throw new WslSetupError('WSL 2 is not available on this PC.', state);

  if (state === 'no-distro') {
    await mkdir(opts.dataDir, { recursive: true });
    const tar = path.join(opts.dataDir, 'rootfs.download');
    try {
      onStep('download');
      const got = await download(opts.fetch, tar, opts.stallMs ?? 60_000);
      onStep('verify');
      if (got.sha256 !== expected.sha256 || got.bytes !== expected.bytes)
        throw new Error(NOT_VERIFIED);
      // state() can miss a distro (a failed list, a racing setup): one that
      // is registered now is only set up again, never imported over.
      const before = await registered();
      if (before !== true) {
        onStep('import');
        const result = await wsl(
          ['--import', DISTRO, opts.dataDir, tar, '--version', '2'],
          10 * 60_000,
        ).catch((error: unknown) => error as Error);
        if (result instanceof Error || result.code !== 0) {
          const text =
            result instanceof Error
              ? ''
              : `${decodeWslOutput(result.stdout)}\n${result.stderr ? decodeWslOutput(result.stderr) : ''}`;
          // Remove only a distro this import itself left behind.
          if (
            before === false &&
            !/ERROR_ALREADY_EXISTS|WSL_E_DISTRO_ALREADY_EXISTS/i.test(text) &&
            (await registered()) === true
          )
            await wsl(['--unregister', DISTRO], 60_000).catch(() => {});
          if (virtualizationOff(text))
            throw new WslSetupError(VIRTUALIZATION_OFF, 'no-virtualization');
          throw new Error(importFailure(text), {
            cause: result instanceof Error ? result : new Error(text.trim()),
          });
        }
      }
    } finally {
      await rm(tar, { force: true });
    }
  }

  // setup.sh installs the packages, then hardens /etc/wsl.conf; it reports
  // both only when it exits.
  onStep('packages');
  // Its usual failure is apt or NodeSource being out of reach.
  await distro
    .run(['sh', '-s'], { user: 'root', input: opts.setupScript, timeout: 20 * 60_000 })
    .catch((cause: unknown) => {
      if ((cause as Error)?.message === 'WSL did not respond') throw cause;
      throw new Error(NO_TOOLS, { cause });
    });
  onStep('harden');
  onStep('restart');
  const stopped = await wsl(['--terminate', DISTRO], 60_000);
  if (stopped.code !== 0) throw new Error('Lykeion could not restart Linux.');
  // Booting again proves the hardened distro starts and carries the marker.
  if ((await distro.state()) !== 'ready')
    throw new Error('Lykeion could not finish setting up Linux.');
  onStep('done');
}
