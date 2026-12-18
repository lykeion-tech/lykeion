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
const NOT_DOWNLOADED = 'Lykeion could not download Linux. Check your connection and try again.';

// download streams the rootfs to `file` while hashing it, so the ~390 MB image
// is never held in memory. It resolves to the digest and size it saw.
async function download(fetcher: typeof fetch, file: string) {
  let res = await fetcher(ROOTFS.url).catch(() => null);
  if (res?.status === 404) res = await fetcher(ROOTFS.fallbackUrl).catch(() => null);
  if (!res?.ok || !res.body) throw new Error(NOT_DOWNLOADED);
  const hash = createHash('sha256');
  let bytes = 0;
  await pipeline(
    Readable.fromWeb(res.body as ReadableStream<Uint8Array>),
    async function* (source: AsyncIterable<Buffer>) {
      for await (const chunk of source) {
        hash.update(chunk);
        bytes += chunk.length;
        yield chunk;
      }
    },
    createWriteStream(file),
  ).catch(() => {
    throw new Error(NOT_DOWNLOADED);
  });
  return { sha256: hash.digest('hex'), bytes };
}

// setupDistro imports the Lykeion distro if it is missing, then runs the
// setup script as root and restarts it so /etc/wsl.conf takes effect. A stale
// distro (an unfinished or older setup) only reruns the script. `rootfs`
// overrides the expected digest and size for tests.
export async function setupDistro(opts: {
  distro: WslDistro;
  exec: Exec;
  fetch: typeof fetch;
  dataDir: string;
  setupScript: string;
  onStep: (s: SetupStep) => void;
  rootfs?: { sha256: string; bytes: number };
}): Promise<void> {
  const { distro, onStep } = opts;
  const expected = opts.rootfs ?? ROOTFS;
  const wsl = (args: string[], timeout: number) =>
    opts.exec(wslExe(), args, { timeout, env: { ...process.env, WSL_UTF8: '1' } });

  const state = await distro.state();
  if (state === 'no-virtualization') throw new WslSetupError(VIRTUALIZATION_OFF, state);
  if (state === 'no-wsl' || state === 'wsl1-only')
    throw new WslSetupError('WSL 2 is not available on this PC.', state);

  if (state === 'no-distro') {
    await mkdir(opts.dataDir, { recursive: true });
    const tar = path.join(opts.dataDir, 'rootfs.download');
    try {
      onStep('download');
      const got = await download(opts.fetch, tar);
      onStep('verify');
      if (got.sha256 !== expected.sha256 || got.bytes !== expected.bytes)
        throw new Error(NOT_VERIFIED);
      onStep('import');
      // The distro did not exist before, so whatever a failed import left
      // registered is ours to remove.
      const result = await wsl(
        ['--import', DISTRO, opts.dataDir, tar, '--version', '2'],
        10 * 60_000,
      ).catch(async (error: unknown) => {
        await wsl(['--unregister', DISTRO], 60_000).catch(() => {});
        throw error;
      });
      if (result.code !== 0) {
        await wsl(['--unregister', DISTRO], 60_000).catch(() => {});
        const text = `${decodeWslOutput(result.stdout)}\n${result.stderr ? decodeWslOutput(result.stderr) : ''}`;
        if (virtualizationOff(text))
          throw new WslSetupError(VIRTUALIZATION_OFF, 'no-virtualization');
        throw new Error('Lykeion could not install Linux on this PC.');
      }
    } finally {
      await rm(tar, { force: true });
    }
  }

  // setup.sh installs the packages, then hardens /etc/wsl.conf; it reports
  // both only when it exits.
  onStep('packages');
  await distro.run(['sh', '-s'], { user: 'root', input: opts.setupScript, timeout: 20 * 60_000 });
  onStep('harden');
  onStep('restart');
  const stopped = await wsl(['--terminate', DISTRO], 60_000);
  if (stopped.code !== 0) throw new Error('Lykeion could not restart Linux.');
  // Booting again proves the hardened distro starts and carries the marker.
  if ((await distro.state()) !== 'ready')
    throw new Error('Lykeion could not finish setting up Linux.');
  onStep('done');
}
