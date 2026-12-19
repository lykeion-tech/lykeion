// @vitest-environment node
import { afterEach, describe, expect, it } from 'vitest';
import { createHash } from 'node:crypto';
import { execFile } from 'node:child_process';
import { mkdir, mkdtemp, readFile, realpath, rm, symlink, writeFile } from 'node:fs/promises';
import { promisify } from 'node:util';
import os from 'node:os';
import path from 'node:path';
import { CHECK, INSTALL, WslDaemonRuntime } from '../apps/desktop/src/daemon-runtime-wsl.js';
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
      // CHECK prints a stat line standing in for device, inode, size and
      // times, then the digest when asked for it.
      if (args[0] === 'sh' && args[2] === CHECK) {
        const [dir, hash, , mode] = args.slice(4);
        const content = files.get(`${dir}/${hash}/lyk`);
        if (content === undefined) throw failed();
        const stat = `stat:${sha(content)}\n`;
        return mode === 'hash' ? `${stat}${sha(content)}  -\n` : stat;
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

  // /bin/sh stands in for wsl.exe; Windows has none.
  it.skipIf(process.platform === 'win32')(
    'execWsl streams a large input and survives a command that stops reading it',
    async () => {
      const input = Buffer.alloc(64 * 1024 * 1024, 1);
      const read = await execWsl('/bin/sh', ['-c', 'wc -c'], { input, timeout: 30_000 });
      expect(read.stdout.toString().trim()).toBe(String(input.length));
      const early = await execWsl('/bin/sh', ['-c', 'exit 0'], { input, timeout: 30_000 });
      expect(early.code).toBe(0);
      // Give a late EPIPE time to surface as an uncaught error.
      await new Promise((resolve) => setTimeout(resolve, 200));
    },
  );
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

  it('a bundle that fails its digest throws "The bundled Lykeion runtime is missing or invalid. Reinstall the app."', async () => {
    const b = await bundle('linux lyk');
    await writeFile(b.file, 'swapped bundle');
    const { distro, files, calls } = fakeDistro();
    await expect(new WslDaemonRuntime(distro, b.file, b.sha256).install()).rejects.toThrow(
      'The bundled Lykeion runtime is missing or invalid. Reinstall the app.',
    );
    expect(files.size).toBe(0);
    expect(calls.filter((c) => c.args[0] === 'env')).toHaveLength(0);
  });

  it('a WSL failure while copying asks to try again, not to reinstall', async () => {
    const b = await bundle('linux lyk');
    const { distro } = fakeDistro();
    const run = distro.run;
    distro.run = async (args, opts) => {
      if (args[0] === 'env') throw new Error('WSL did not respond');
      return run(args, opts);
    };
    const error = (await new WslDaemonRuntime(distro, b.file, b.sha256)
      .install()
      .catch((e: unknown) => e)) as Error;
    expect(error.message).toBe('Lykeion could not copy its runtime into Linux. Try again.');
  });

  it('ready runs only a copy whose digest it checked, and rechecks one that changed', async () => {
    const b = await bundle('linux lyk');
    const { distro, files, calls } = fakeDistro();
    const runtime = new WslDaemonRuntime(distro, b.file, b.sha256);
    const copy = `${root}/${b.sha256}/lyk`;
    files.set(copy, 'planted');
    expect(await runtime.ready()).toBe(true);
    expect(files.get(copy)?.toString()).toBe('linux lyk');
    // An unchanged copy is not hashed again.
    const hashes = () => calls.filter((c) => c.args[2] === CHECK && c.args.at(-1) === 'hash');
    const before = hashes().length;
    expect(await runtime.ready()).toBe(true);
    expect(hashes()).toHaveLength(before);
    files.set(copy, 'planted again');
    expect(await runtime.ready()).toBe(true);
    expect(hashes().length).toBeGreaterThan(before);
    expect(files.get(copy)?.toString()).toBe('linux lyk');
  });

  it('started succeeds when removing old copies fails', async () => {
    const b = await bundle('linux lyk');
    const { distro, files } = fakeDistro();
    const runtime = new WslDaemonRuntime(distro, b.file, b.sha256);
    await runtime.install();
    files.set(`${root}/${'b'.repeat(64)}/lyk`, 'old');
    files.set(`${root}/${'c'.repeat(64)}/lyk`, 'older');
    const run = distro.run;
    distro.run = async (args, opts) => {
      if (args[0] === 'rm') throw new Error('Lykeion Linux command failed');
      return run(args, opts);
    };
    await expect(runtime.started(b.sha256)).resolves.toBeUndefined();
    expect(files.get(`${root}/started.json`)).toBe(JSON.stringify({ sha256: b.sha256 }));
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
    expect(calls.filter((c) => c.args[0] === 'env')).toEqual([]);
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

// INSTALL and CHECK are the in-distro integrity checks; they run here under a
// real /bin/sh with GNU coreutils, as in the distro.
describe.skipIf(process.platform !== 'linux')('runtime scripts under /bin/sh', () => {
  const sh = (script: string, args: string[], input?: Buffer) =>
    new Promise<{ code: number; stdout: string }>((resolve) => {
      const child = execFile('/bin/sh', ['-c', script, 'sh', ...args], (error, stdout) =>
        resolve({ code: error ? Number(error.code) : 0, stdout }),
      );
      child.stdin?.end(input);
    });
  const user = () => promisify(execFile)('id', ['-un']).then((r) => r.stdout.trim());

  it('INSTALL writes a checked copy, and CHECK reports it', async () => {
    const dir = path.join(await temp(), 'runtime');
    const data = Buffer.from('linux lyk');
    const hash = sha(data);
    expect((await sh(INSTALL, [dir, hash], data)).code).toBe(0);
    expect(await readFile(path.join(dir, hash, 'lyk'), 'utf8')).toBe('linux lyk');
    const checked = await sh(CHECK, [dir, hash, await user(), 'hash']);
    expect(checked.code).toBe(0);
    const [stat, digest] = checked.stdout.trim().split('\n');
    expect(stat).toMatch(/^\d+:\d+:9:/);
    expect(digest).toBe(`${hash}  -`);
    expect((await sh(CHECK, [dir, hash, await user()])).stdout.trim()).toBe(stat);
  });

  it('INSTALL refuses wrong bytes and leaves no copy', async () => {
    const dir = path.join(await temp(), 'runtime');
    const hash = sha('linux lyk');
    expect((await sh(INSTALL, [dir, hash], Buffer.from('tampered'))).code).not.toBe(0);
    expect((await sh(CHECK, [dir, hash, await user()])).code).not.toBe(0);
  });

  it('INSTALL and CHECK refuse symlinked runtime folders', async () => {
    const base = await temp();
    const elsewhere = path.join(base, 'elsewhere');
    await mkdir(elsewhere);
    const data = Buffer.from('linux lyk');
    const hash = sha(data);
    const linked = path.join(base, 'linked');
    await symlink(elsewhere, linked);
    expect((await sh(INSTALL, [linked, hash], data)).code).not.toBe(0);
    const dir = path.join(base, 'runtime');
    await mkdir(dir);
    await symlink(elsewhere, path.join(dir, hash));
    expect((await sh(INSTALL, [dir, hash], data)).code).not.toBe(0);
    await mkdir(path.join(elsewhere, 'real'));
    expect((await sh(INSTALL, [path.join(elsewhere, 'real'), hash], data)).code).toBe(0);
    const viaLink = path.join(base, 'via');
    await mkdir(viaLink);
    await symlink(path.join(elsewhere, 'real', hash), path.join(viaLink, hash));
    expect((await sh(CHECK, [viaLink, hash, await user(), 'hash'])).code).not.toBe(0);
  });
});
