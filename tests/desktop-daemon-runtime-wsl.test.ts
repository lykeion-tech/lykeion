// @vitest-environment node
import { afterEach, describe, expect, it } from 'vitest';
import { createHash } from 'node:crypto';
import { mkdir, mkdtemp, realpath, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { WslDaemonRuntime } from '../apps/desktop/src/daemon-runtime-wsl.js';
import { packagedDaemonVerifier } from '../apps/desktop/src/packaged-daemon.js';
import { execWsl } from '../apps/desktop/src/wsl.js';

const roots: string[] = [];
afterEach(async () => {
  await Promise.all(roots.splice(0).map((p) => rm(p, { recursive: true, force: true })));
});
const sha = (data: Buffer | string) => createHash('sha256').update(data).digest('hex');
const root = '/home/lykeion/.lyk/desktop-runtime';

async function temp() {
  const dir = await realpath(await mkdtemp(path.join(os.tmpdir(), 'desktop-runtime-wsl-')));
  roots.push(dir);
  return dir;
}
async function bundle(content: string) {
  const dir = await temp();
  const file = path.join(dir, 'lyk');
  await writeFile(file, content);
  return { file, sha256: sha(content) };
}

// fakeDistro keeps the distro's files in memory and answers the commands
// WslDaemonRuntime runs.
function fakeDistro() {
  const files = new Map<string, Buffer | string>();
  const calls: { args: string[]; input?: Buffer | string }[] = [];
  const failed = () => new Error('Lykeion Linux command failed');
  const distro = {
    async run(args: string[], opts?: { input?: Buffer | string; timeout?: number }) {
      calls.push({ args, input: opts?.input });
      if (args[0] === 'find' && args[2] === '-maxdepth') {
        const content = files.get(args[1]);
        if (content === undefined) throw failed();
        return `${sha(content)}  ${args[1]}\n`;
      }
      if (args[0] === 'find') {
        const names = new Set<string>();
        for (const key of files.keys())
          if (key.startsWith(`${args[1]}/`)) names.add(key.slice(args[1].length + 1).split('/')[0]);
        return [...names].map((name) => `${name}/`).join('');
      }
      if (args[0] === 'rm') {
        for (const target of args.slice(3))
          for (const key of [...files.keys()])
            if (key === target || key.startsWith(`${target}/`)) files.delete(key);
        return '';
      }
      if (args[0] === 'env') {
        const [dir, hash] = args.slice(-2);
        if (!opts?.input || sha(opts.input) !== hash) throw failed();
        files.set(`${dir}/${hash}/lyk`, opts.input);
        return '';
      }
      throw new Error(`unexpected call ${args.join(' ')}`);
    },
    async readPrivate(file: string) {
      const content = files.get(file);
      return content === undefined ? null : content.toString();
    },
    async writePrivate(file: string, data: string) {
      files.set(file, data);
    },
    async privateDir() {},
    async exists(file: string) {
      return file === '/home/lykeion' || files.has(file);
    },
  };
  return { distro, files, calls };
}

describe('packaged daemon on Windows', () => {
  it('win32 verifier accepts a matching hash and rejects a mismatch', async () => {
    const resources = await temp();
    await mkdir(path.join(resources, 'bin'));
    // No executable bit: Windows has none to check.
    await writeFile(path.join(resources, 'bin', 'lyk'), 'linux lyk', { mode: 0o644 });
    const manifest = (platform: string, daemonSHA256: string) => ({
      version: '1.2.3',
      platform,
      arch: process.arch,
      daemonSHA256,
    });
    const verify = (m: unknown) => packagedDaemonVerifier(resources, m, '1.2.3', 'win32')();
    expect(await verify(manifest('win32', sha('linux lyk')))).toBe(true);
    expect(await verify(manifest('win32', sha('other lyk')))).toBe(false);
    expect(await verify(manifest('linux', sha('linux lyk')))).toBe(false);
  });

  it('execWsl streams a large input and survives a command that stops reading it', async () => {
    const input = Buffer.alloc(64 * 1024 * 1024, 1);
    const read = await execWsl('/bin/sh', ['-c', 'wc -c'], { input, timeout: 30_000 });
    expect(read.stdout.toString().trim()).toBe(String(input.length));
    const early = await execWsl('/bin/sh', ['-c', 'exit 0'], { input, timeout: 30_000 });
    expect(early.code).toBe(0);
    // Give a late EPIPE time to surface as an uncaught error.
    await new Promise((resolve) => setTimeout(resolve, 200));
  });
});

describe('WslDaemonRuntime', () => {
  it('WslDaemonRuntime installs and verifies inside the distro', async () => {
    const b = await bundle('linux lyk');
    const { distro, files, calls } = fakeDistro();
    const runtime = new WslDaemonRuntime(distro, b.file, b.sha256);
    const copy = `${root}/${b.sha256}/lyk`;
    expect(await runtime.install()).toBe(copy);
    const installs = calls.filter((c) => c.args[0] === 'env');
    expect(installs).toHaveLength(1);
    const [install] = installs;
    expect(install.args.slice(0, 4)).toEqual([
      'env',
      '-i',
      'PATH=/usr/local/bin:/usr/bin:/bin',
      'sh',
    ]);
    expect(install.args.slice(-2)).toEqual([root, b.sha256]);
    expect(install.args.join(' ')).not.toContain(b.file);
    expect(install.args[5]).toContain('sha256sum');
    expect(Buffer.isBuffer(install.input) && install.input.toString()).toBe('linux lyk');
    // An intact copy is not streamed again; a tampered one is replaced.
    expect(await runtime.install()).toBe(copy);
    expect(calls.filter((c) => c.args[0] === 'env')).toHaveLength(1);
    files.set(copy, 'planted');
    expect(await runtime.install()).toBe(copy);
    expect(files.get(copy)?.toString()).toBe('linux lyk');
  });

  it('a hash mismatch inside the distro throws "The bundled Lykeion runtime is missing or invalid. Reinstall the app."', async () => {
    const b = await bundle('linux lyk');
    await writeFile(b.file, 'swapped bundle');
    const { distro, files } = fakeDistro();
    await expect(new WslDaemonRuntime(distro, b.file, b.sha256).install()).rejects.toThrow(
      'The bundled Lykeion runtime is missing or invalid. Reinstall the app.',
    );
    expect(files.size).toBe(0);
  });

  it('ready installs a missing copy once, so status works before the first start', async () => {
    const b = await bundle('linux lyk');
    const { distro, files, calls } = fakeDistro();
    const runtime = new WslDaemonRuntime(distro, b.file, b.sha256);
    expect(await runtime.ready()).toBe(true);
    expect(files.get(`${root}/${b.sha256}/lyk`)?.toString()).toBe('linux lyk');
    expect(await runtime.ready()).toBe(true);
    expect(calls.filter((c) => c.args[0] === 'env')).toHaveLength(1);
  });

  it('ready is false without a distro, and installs nothing', async () => {
    const b = await bundle('linux lyk');
    const { distro, calls } = fakeDistro();
    distro.exists = async () => false;
    expect(await new WslDaemonRuntime(distro, b.file, b.sha256).ready()).toBe(false);
    expect(calls).toEqual([]);
  });

  it('lastGood and started keep only the previous and current copies', async () => {
    const { distro, files } = fakeDistro();
    const runtimes = await Promise.all(
      ['first', 'second', 'third'].map(async (content) => {
        const b = await bundle(content);
        return new WslDaemonRuntime(distro, b.file, b.sha256);
      }),
    );
    const [first, second, third] = runtimes;
    expect(await first.lastGood()).toBeNull();
    await first.install();
    await first.started(first.sha256);
    expect(await second.lastGood()).toEqual({
      sha256: first.sha256,
      path: `${root}/${first.sha256}/lyk`,
    });
    await second.install();
    await second.started(second.sha256);
    await third.install();
    await third.started(third.sha256);
    const kept = [...files.keys()].filter((key) => key.endsWith('/lyk')).sort();
    expect(kept).toEqual([`${root}/${second.sha256}/lyk`, `${root}/${third.sha256}/lyk`].sort());
    expect((await first.lastGood())?.sha256).toBe(third.sha256);
    files.set(`${root}/${third.sha256}/lyk`, 'tampered');
    expect(await first.lastGood()).toBeNull();
  });
});
