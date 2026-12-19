// @vitest-environment node
import { createHash } from 'node:crypto';
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { SETUP_VERSION, WslDistro, type Exec } from '../apps/desktop/src/wsl.js';
import { ROOTFS } from '../apps/desktop/src/wsl-rootfs.js';
import { WslSetupError, setupDistro, type SetupStep } from '../apps/desktop/src/wsl-setup.js';

type Reply = { code: number; stdout?: string; stderr?: string };

// fake answers wsl.exe and PowerShell calls; `marker` is what
// `cat /etc/lykeion-setup` prints, `listed` whether the distro is registered.
// `listedFrom` registers the distro from the nth `--list` on (a distro that
// appears after state() looked); `importRegisters` registers it even when the
// import fails.
function fake(opts: {
  listed: boolean;
  marker?: string;
  importReply?: Reply | Error;
  listedFrom?: number;
  importRegisters?: boolean;
}) {
  const calls: { args: string[]; input?: Buffer | string }[] = [];
  let listed = opts.listed;
  let marker = opts.marker;
  let lists = 0;
  const exec: Exec = async (_file, args, o) => {
    calls.push({ args, input: o.input });
    let reply: Reply = { code: 0 };
    if (args[0] === '--status') reply = { code: 0, stdout: 'Default Version: 2\n' };
    else if (args[0] === '--list') {
      lists++;
      if (opts.listedFrom !== undefined && lists >= opts.listedFrom) listed = true;
      reply = { code: 0, stdout: listed ? 'Ubuntu\nLykeion\n' : 'Ubuntu\n' };
    } else if (args.some((a) => a.includes('HypervisorPresent')))
      reply = { code: 0, stdout: 'True\n' };
    else if (args[0] === '--import') {
      if (opts.importReply instanceof Error) throw opts.importReply;
      reply = opts.importReply ?? { code: 0 };
      if (reply.code === 0 || opts.importRegisters) listed = true;
    } else if (args.includes('cat') && args.includes('/etc/lykeion-setup'))
      reply = marker === undefined ? { code: 1 } : { code: 0, stdout: marker };
    else if (args.includes('sh') && args.includes('-s')) marker = `${SETUP_VERSION}\n`;
    return {
      code: reply.code,
      stdout: Buffer.from(reply.stdout ?? ''),
      stderr: Buffer.from(reply.stderr ?? ''),
    };
  };
  return { exec, calls };
}

const body = Buffer.from('not really a root filesystem');
const fetchOf = (bytes: Buffer, seen: string[] = []) =>
  (async (url: string) => {
    seen.push(String(url));
    return new Response(new Uint8Array(bytes), { status: 200 });
  }) as unknown as typeof fetch;

const dirs: string[] = [];
function dataDir() {
  const dir = mkdtempSync(path.join(tmpdir(), 'lyk-wsl-setup-'));
  dirs.push(dir);
  return dir;
}
afterEach(() => {
  for (const dir of dirs.splice(0)) rmSync(dir, { recursive: true, force: true });
});

// The fixture rootfs stands in for the real one by digest and size.
const rootfs = { sha256: createHash('sha256').update(body).digest('hex'), bytes: body.length };

describe('setupDistro', () => {
  it('rejects a rootfs with the wrong digest', async () => {
    const { exec, calls } = fake({ listed: false });
    const dir = dataDir();
    await expect(
      setupDistro({
        distro: new WslDistro(exec),
        exec,
        fetch: fetchOf(Buffer.from('tampered')),
        dataDir: dir,
        setupScript: 'true',
        onStep: () => {},
        rootfs,
      }),
    ).rejects.toThrow(
      'Lykeion could not verify the Linux download. Check your connection and try again.',
    );
    expect(calls.some((c) => c.args[0] === '--import')).toBe(false);
    expect(readdirSync(dir)).toEqual([]);
  });

  it('imports, runs the setup script as root, then terminates', async () => {
    const { exec, calls } = fake({ listed: false });
    const dir = dataDir();
    const steps: SetupStep[] = [];
    const seen: string[] = [];
    await setupDistro({
      distro: new WslDistro(exec),
      exec,
      fetch: fetchOf(body, seen),
      dataDir: dir,
      setupScript: 'echo setup',
      onStep: (s) => steps.push(s),
      rootfs,
    });
    expect(seen).toEqual([ROOTFS.url]);
    const key = (args: string[]) =>
      args[0] === '--import'
        ? 'import'
        : args.includes('-s')
          ? 'script'
          : args[0] === '--terminate'
            ? 'terminate'
            : null;
    expect(calls.map((c) => key(c.args)).filter(Boolean)).toEqual([
      'import',
      'script',
      'terminate',
    ]);
    const imp = calls.find((c) => c.args[0] === '--import')!.args;
    expect(imp.slice(0, 3)).toEqual(['--import', 'Lykeion', dir]);
    expect(imp.slice(4)).toEqual(['--version', '2']);
    expect(path.dirname(imp[3])).toBe(dir);
    const script = calls.find((c) => key(c.args) === 'script')!;
    expect(script.args).toEqual(['-d', 'Lykeion', '-u', 'root', '--exec', 'sh', '-s']);
    expect(script.input).toBe('echo setup');
    expect(calls.find((c) => c.args[0] === '--terminate')!.args).toEqual([
      '--terminate',
      'Lykeion',
    ]);
    expect(steps).toEqual([
      'download',
      'verify',
      'import',
      'packages',
      'harden',
      'restart',
      'done',
    ]);
    expect(existsSync(imp[3])).toBe(false);
  });

  it('tries the fallback URL when the release is gone', async () => {
    const { exec } = fake({ listed: false });
    const seen: string[] = [];
    const fetcher = (async (url: string) => {
      seen.push(String(url));
      return url === ROOTFS.url
        ? new Response('gone', { status: 404 })
        : new Response(new Uint8Array(body));
    }) as unknown as typeof fetch;
    await setupDistro({
      distro: new WslDistro(exec),
      exec,
      fetch: fetcher,
      dataDir: dataDir(),
      setupScript: 'true',
      onStep: () => {},
      rootfs,
    });
    expect(seen).toEqual([ROOTFS.url, ROOTFS.fallbackUrl]);
  });

  it('reruns setup for a stale distro', async () => {
    const { exec, calls } = fake({ listed: true, marker: '0\n' });
    const steps: SetupStep[] = [];
    const seen: string[] = [];
    await setupDistro({
      distro: new WslDistro(exec),
      exec,
      fetch: fetchOf(body, seen),
      dataDir: dataDir(),
      setupScript: 'echo again',
      onStep: (s) => steps.push(s),
      rootfs,
    });
    expect(seen).toEqual([]);
    expect(calls.some((c) => c.args[0] === '--import')).toBe(false);
    expect(calls.some((c) => c.args.includes('-s') && c.input === 'echo again')).toBe(true);
    expect(steps).toEqual(['packages', 'harden', 'restart', 'done']);
  });

  it('cleans up a failed import', async () => {
    const { exec, calls } = fake({
      listed: false,
      importReply: { code: 1, stderr: 'Wsl/E_FAIL' },
      importRegisters: true,
    });
    const dir = dataDir();
    await expect(
      setupDistro({
        distro: new WslDistro(exec),
        exec,
        fetch: fetchOf(body),
        dataDir: dir,
        setupScript: 'true',
        onStep: () => {},
        rootfs,
      }),
    ).rejects.toThrow();
    expect(calls.some((c) => c.args[0] === '--unregister' && c.args[1] === 'Lykeion')).toBe(true);
    expect(calls.some((c) => c.args.includes('-s'))).toBe(false);
    expect(readdirSync(dir)).toEqual([]);
  });

  it('keeps the WSL code as the cause of a failed import', async () => {
    const { exec } = fake({ listed: false, importReply: { code: 1, stderr: 'Wsl/E_FAIL' } });
    const error = (await setupDistro({
      distro: new WslDistro(exec),
      exec,
      fetch: fetchOf(body),
      dataDir: dataDir(),
      setupScript: 'true',
      onStep: () => {},
      rootfs,
    }).catch((e: unknown) => e)) as Error;
    expect(error.message).toBe('Lykeion could not install Linux on this PC. (Wsl/E_FAIL)');
    expect(String(error.cause)).toContain('Wsl/E_FAIL');
  });

  it('names the WSL code of a failed import in its message', async () => {
    for (const [stdout, code] of [
      ['Errore.\r\nCodice errore: Wsl/Service/RegisterDistro/HCS_E_INVALID_STATE\r\n', 'Wsl/Service/RegisterDistro/HCS_E_INVALID_STATE'],
      ['Failed: WSL_E_IMPORT_FAILED\n', 'WSL_E_IMPORT_FAILED'],
      ['Error 0x80070070\n', '0x80070070'],
      ['nessun codice\n', ''],
    ]) {
      const { exec } = fake({ listed: false, importReply: { code: 1, stdout } });
      const error = (await setupDistro({
        distro: new WslDistro(exec),
        exec,
        fetch: fetchOf(body),
        dataDir: dataDir(),
        setupScript: 'true',
        onStep: () => {},
        rootfs,
      }).catch((e: unknown) => e)) as Error;
      expect(error.message).toBe(
        `Lykeion could not install Linux on this PC.${code ? ` (${code})` : ''}`,
      );
    }
  });

  it('fails a download that stalls, and removes the partial file', async () => {
    const { exec, calls } = fake({ listed: false });
    const dir = dataDir();
    const stalled = (async () =>
      new Response(
        new ReadableStream({
          start(controller) {
            controller.enqueue(new Uint8Array(body.subarray(0, 4)));
          },
        }),
        { status: 200 },
      )) as unknown as typeof fetch;
    await expect(
      setupDistro({
        distro: new WslDistro(exec),
        exec,
        fetch: stalled,
        dataDir: dir,
        setupScript: 'true',
        onStep: () => {},
        rootfs,
        stallMs: 50,
      }),
    ).rejects.toThrow('Lykeion could not download Linux. Check your connection and try again.');
    expect(calls.some((c) => c.args[0] === '--import')).toBe(false);
    expect(readdirSync(dir)).toEqual([]);
  });

  it('fails a download whose server never answers', async () => {
    const { exec } = fake({ listed: false });
    const silent = ((_url: string, init?: RequestInit) =>
      new Promise((_resolve, reject) =>
        init?.signal?.addEventListener('abort', () => reject(new Error('aborted'))),
      )) as unknown as typeof fetch;
    await expect(
      setupDistro({
        distro: new WslDistro(exec),
        exec,
        fetch: silent,
        dataDir: dataDir(),
        setupScript: 'true',
        onStep: () => {},
        rootfs,
        stallMs: 50,
      }),
    ).rejects.toThrow('Lykeion could not download Linux. Check your connection and try again.');
  });

  it('never unregisters a distro that already exists', async () => {
    const { exec, calls } = fake({
      listed: false,
      importReply: { code: 1, stderr: 'Wsl/Service/RegisterDistro/ERROR_ALREADY_EXISTS' },
      importRegisters: true,
    });
    await expect(
      setupDistro({
        distro: new WslDistro(exec),
        exec,
        fetch: fetchOf(body),
        dataDir: dataDir(),
        setupScript: 'true',
        onStep: () => {},
        rootfs,
      }),
    ).rejects.toThrow();
    expect(calls.some((c) => c.args[0] === '--unregister')).toBe(false);
  });

  it('does not unregister when the import did not register the distro', async () => {
    const { exec, calls } = fake({ listed: false, importReply: { code: 1, stderr: 'Wsl/E_FAIL' } });
    await expect(
      setupDistro({
        distro: new WslDistro(exec),
        exec,
        fetch: fetchOf(body),
        dataDir: dataDir(),
        setupScript: 'true',
        onStep: () => {},
        rootfs,
      }),
    ).rejects.toThrow();
    expect(calls.some((c) => c.args[0] === '--unregister')).toBe(false);
  });

  it('reruns the script instead of importing over a distro that appeared', async () => {
    const { exec, calls } = fake({ listed: false, listedFrom: 2 });
    await setupDistro({
      distro: new WslDistro(exec),
      exec,
      fetch: fetchOf(body),
      dataDir: dataDir(),
      setupScript: 'echo again',
      onStep: () => {},
      rootfs,
    });
    expect(calls.some((c) => c.args[0] === '--import')).toBe(false);
    expect(calls.some((c) => c.args[0] === '--unregister')).toBe(false);
    expect(calls.some((c) => c.args.includes('-s') && c.input === 'echo again')).toBe(true);
  });

  it('turns an import that never answers into the install error', async () => {
    const timeout = Object.assign(new Error('WSL did not respond'), { code: 'ETIMEDOUT' });
    const { exec, calls } = fake({ listed: false, importReply: timeout });
    const error = (await setupDistro({
      distro: new WslDistro(exec),
      exec,
      fetch: fetchOf(body),
      dataDir: dataDir(),
      setupScript: 'true',
      onStep: () => {},
      rootfs,
    }).catch((e: unknown) => e)) as Error;
    expect(error.message).toBe('Lykeion could not install Linux on this PC.');
    expect(error.cause).toBe(timeout);
    expect(calls.some((c) => c.args[0] === '--unregister')).toBe(false);
  });

  it('refuses a second setup while one is running', async () => {
    const { exec } = fake({ listed: true, marker: '0\n' });
    const run = () =>
      setupDistro({
        distro: new WslDistro(exec),
        exec,
        fetch: fetchOf(body),
        dataDir: dataDir(),
        setupScript: 'true',
        onStep: () => {},
        rootfs,
      });
    const first = run();
    const second = run();
    await expect(second).rejects.toThrow('Setup is already running.');
    await expect(second).rejects.toBeInstanceOf(WslSetupError);
    await first;
    await run();
  });

  it('reports virtualization off when the import cannot start a VM', async () => {
    const { exec } = fake({
      listed: false,
      importReply: {
        code: 1,
        stdout:
          'Codice errore: Wsl/Service/RegisterDistro/CreateVm/HCS/HCS_E_SERVICE_NOT_AVAILABLE',
      },
    });
    const error = await setupDistro({
      distro: new WslDistro(exec),
      exec,
      fetch: fetchOf(body),
      dataDir: dataDir(),
      setupScript: 'true',
      onStep: () => {},
      rootfs,
    }).catch((e: unknown) => e);
    expect(error).toBeInstanceOf(Error);
    expect((error as Error).message).toBe('Virtualization is off on this PC.');
    expect((error as { state?: string }).state).toBe('no-virtualization');
  });

  it('fails when the setup script fails, before restarting', async () => {
    const { exec: base, calls } = fake({ listed: true, marker: '0\n' });
    const exec: Exec = async (file, args, o) =>
      args.includes('-s')
        ? (calls.push({ args }), { code: 1, stdout: Buffer.alloc(0) })
        : base(file, args, o);
    await expect(
      setupDistro({
        distro: new WslDistro(exec),
        exec,
        fetch: fetchOf(body),
        dataDir: dataDir(),
        setupScript: 'false',
        onStep: () => {},
        rootfs,
      }),
    ).rejects.toThrow('Lykeion could not install its tools. Check your connection and try again.');
    expect(calls.some((c) => c.args[0] === '--terminate')).toBe(false);
  });
});

describe('setup.sh', () => {
  const script = readFileSync('apps/desktop/resources/wsl/setup.sh', 'utf8');
  it('writes the setup version the desktop checks for', () => {
    expect(script).toContain(`echo ${SETUP_VERSION} > /etc/lykeion-setup`);
  });
  it('has Unix line endings', () => {
    expect(script).not.toContain('\r');
  });
  it('ships with the app', () => {
    const pkg = JSON.parse(readFileSync('package.json', 'utf8'));
    expect(pkg.build.extraResources).toContainEqual({
      from: 'apps/desktop/resources/wsl/setup.sh',
      to: 'wsl/setup.sh',
    });
  });
});

describe('ROOTFS', () => {
  it('pins the Ubuntu 24.04.5 WSL image', () => {
    expect(ROOTFS).toEqual({
      url: 'https://releases.ubuntu.com/noble/ubuntu-24.04.5-wsl-amd64.wsl',
      fallbackUrl: 'https://old-releases.ubuntu.com/releases/noble/ubuntu-24.04.5-wsl-amd64.wsl',
      sha256: 'bb415d824822c4b878125729af451a5d18fb13d1cf5cbed9a7393ad64ac6039e',
      bytes: 388975696,
    });
  });
});
