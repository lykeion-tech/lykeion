// @vitest-environment node
import { afterEach, describe, expect, it } from 'vitest';
import { mkdtemp, rm } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { DaemonManager, desktopDaemonOptions } from '../apps/desktop/src/daemon-manager.js';
import { wslHost } from '../apps/desktop/src/daemon-host.js';
import type { WslState } from '../apps/desktop/src/wsl.js';

const roots: string[] = [];
afterEach(async () => {
  await Promise.all(roots.splice(0).map((p) => rm(p, { recursive: true, force: true })));
});
const origin = 'http://127.0.0.1:8080';
const session = { apiOrigin: origin, userID: 'alice', sessionToken: 'jwt-alice' };
const sha = 'a'.repeat(64);
const cli = `/home/lykeion/.lyk/desktop-runtime/${sha}/lyk`;

// fakeDistro keeps the distro's files in memory and answers lyk like a daemon.
function fakeDistro(prerequisites = '{"sandbox":true,"claude":true,"codex":false}') {
  const files = new Map<string, string>();
  const runs: string[][] = [];
  const writes: { file: string; data: string }[] = [];
  const holds: { lyk: string; env: Record<string, string> }[] = [];
  const order: string[] = [];
  let running = false;
  const distro = {
    async run(args: string[]) {
      runs.push(args);
      if (args[0] === 'find') return '';
      if (args[0] === 'rm') {
        files.delete(args.at(-1)!);
        return '';
      }
      if (args[0] !== 'env') throw new Error(`unexpected ${args.join(' ')}`);
      const at = args.indexOf(cli);
      if (args[1] !== '-i') throw new Error('env without -i');
      const env = Object.fromEntries(args.slice(2, at).map((p) => p.split(/=(.*)/s, 2)));
      const action = args[at + 2];
      order.push(action);
      if (action === 'prerequisites') return prerequisites;
      if (action === 'start') {
        running = true;
        files.set(
          path.posix.join(path.posix.dirname(env.LYK_CONFIG), 'daemon/daemon.json'),
          JSON.stringify({ daemon_id: 'daemon-alice', server: origin }),
        );
        return '';
      }
      if (action === 'stop') {
        running = false;
        return '';
      }
      return JSON.stringify(
        running
          ? {
              status: 'running',
              pid: 7,
              daemon_id: 'daemon-alice',
              profile: env.LYK_DAEMON_PROFILE,
              server_url: origin,
            }
          : { status: 'stopped', profile: env.LYK_DAEMON_PROFILE },
      );
    },
    async readPrivate(file: string) {
      return files.get(file) ?? null;
    },
    async writePrivate(file: string, data: string) {
      writes.push({ file, data });
      files.set(file, data);
    },
    async privateDir() {},
    async state(): Promise<WslState> {
      return 'ready';
    },
    async exists(file: string) {
      return files.has(file);
    },
    spawnHold(lyk: string, env: Record<string, string>) {
      order.push('hold');
      holds.push({ lyk, env });
    },
  };
  return { distro, files, runs, writes, holds, order };
}

async function fixture(prerequisites?: string) {
  const root = await mkdtemp(path.join(os.tmpdir(), 'desktop-daemon-wsl-'));
  roots.push(root);
  const f = fakeDistro(prerequisites);
  const manager = new DaemonManager({
    configRoot: root,
    apiOrigin: origin,
    cliPath: cli,
    supported: true,
    packaged: true,
    host: wslHost(f.distro, 1000),
    cliAvailable: async () => true,
    authorizeBrowser: () => async () => () => true,
    request: async (_url, options) =>
      options.method === 'POST' ? { token: 'lyk_alice' } : { id: 'alice' },
  });
  return { ...f, root, manager };
}

describe('desktop daemon manager on Windows', () => {
  it('desktopDaemonOptions supports win32', () => {
    expect(desktopDaemonOptions('win32', true, true, 'C:\\out', 'C:\\res', undefined, sha)).toEqual(
      { supported: true, cliPath: cli },
    );
    expect(
      desktopDaemonOptions('win32', true, true, 'C:\\out', 'C:\\res', 'http://evil', sha).supported,
    ).toBe(false);
    expect(
      desktopDaemonOptions('win32', true, false, 'C:\\out', 'C:\\res', 'http://127.0.0.1:1430', sha)
        .supported,
    ).toBe(false);
    expect(
      desktopDaemonOptions('win32', false, true, 'C:\\out', 'C:\\res', undefined, sha).supported,
    ).toBe(false);
  });

  it('start runs lyk inside the distro and then spawns hold', async () => {
    const f = await fixture();
    const snapshot = await f.manager.configureSession(session);
    expect(snapshot.status).toBe('running');
    expect(f.order.slice(f.order.indexOf('start'))).toEqual(['start', 'hold', 'status']);
    const start = f.runs.find((args) => args.includes('start'))!;
    expect(start.slice(0, 2)).toEqual(['env', '-i']);
    expect(start.slice(-3)).toEqual([cli, 'daemon', 'start']);
    const env = Object.fromEntries(
      start.slice(2, start.indexOf(cli)).map((p) => p.split(/=(.*)/s, 2)),
    );
    // Only what the manager sets; nothing from the Windows environment.
    expect(Object.keys(env).sort()).toEqual(
      [
        'HOME',
        'LOGNAME',
        'LYK_CONFIG',
        'LYK_DAEMON_HOME',
        'LYK_DAEMON_PROFILE',
        'LYK_DESKTOP_SAFE_STOP',
        'LYK_ENV_DIR',
        'PATH',
        'TMPDIR',
        'USER',
      ].sort(),
    );
    expect(env.HOME).toBe('/home/lykeion');
    expect(env.LYK_CONFIG).toBe(
      `/home/lykeion/.config/lyk/profiles/${snapshot.profile}/config.json`,
    );
    expect(env.LYK_DAEMON_HOME).toMatch(/^\/tmp\/lykeion-1000-desktop-packaged-.+-workspaces$/);
    expect(env.LYK_ENV_DIR).toMatch(/^\/home\/lykeion\/\.lyk\/envs-desktop-packaged-/);
    expect(env.USER).toBe('lykeion');
    expect(env.LOGNAME).toBe('lykeion');
    expect(env.PATH.split(':')).toContain('/usr/bin');
    expect(env.PATH).not.toMatch(/;|C:|\\/i);
    expect(f.holds).toEqual([{ lyk: cli, env }]);
  });

  it('the desktop token is written with writePrivate, never in argv or env', async () => {
    const f = await fixture();
    const snapshot = await f.manager.configureSession(session);
    const config = `/home/lykeion/.config/lyk/profiles/${snapshot.profile}/config.json`;
    expect(f.writes.map((w) => w.file)).toContain(config);
    expect(JSON.parse(f.files.get(config)!).token).toBe('lyk_alice');
    expect(JSON.stringify(f.runs)).not.toContain('lyk_alice');
    expect(JSON.stringify(f.holds)).not.toContain('lyk_alice');
    // Logout removes the token inside the distro.
    await f.manager.clearSession();
    expect(f.files.has(config)).toBe(false);
  });

  it('prerequisites accept wsl_interop and wsl_automount', async () => {
    for (const issue of ['wsl_interop', 'wsl_automount'] as const) {
      const f = await fixture(
        JSON.stringify({ sandbox: false, claude: true, codex: false, sandbox_issue: issue }),
      );
      await expect(f.manager.refreshPrerequisites()).resolves.toEqual({
        cliAvailable: true,
        sandbox: false,
        claude: true,
        codex: false,
        sandboxIssue: issue,
      });
      const run = f.runs.find((args) => args.includes('prerequisites'))!;
      expect(run.slice(0, 2)).toEqual(['env', '-i']);
      expect(
        run
          .slice(2, run.indexOf(cli))
          .map((p) => p.split('=')[0])
          .sort(),
      ).toEqual(['HOME', 'LOGNAME', 'PATH', 'TMPDIR', 'USER']);
    }
    const unknown = await fixture(
      JSON.stringify({ sandbox: false, claude: true, codex: false, sandbox_issue: 'wsl_other' }),
    );
    await expect(unknown.manager.refreshPrerequisites()).rejects.toThrow(
      'Invalid prerequisite response',
    );
  });

  it('prerequisites accept the real daemon output with providers', async () => {
    const real = await fixture(
      '{"sandbox":true,"claude":true,"codex":false,"providers":["claude"]}',
    );
    await expect(real.manager.refreshPrerequisites()).resolves.toEqual({
      cliAvailable: true,
      sandbox: true,
      claude: true,
      codex: false,
    });
    const interop = await fixture(
      '{"sandbox":false,"claude":true,"codex":false,"providers":["claude"],"sandbox_issue":"wsl_interop"}',
    );
    await expect(interop.manager.refreshPrerequisites()).resolves.toMatchObject({
      sandbox: false,
      sandboxIssue: 'wsl_interop',
    });
    for (const providers of ['"claude"', '[1]', '{}', 'null']) {
      const bad = await fixture(
        `{"sandbox":true,"claude":true,"codex":false,"providers":${providers}}`,
      );
      await expect(bad.manager.refreshPrerequisites()).rejects.toThrow(
        'Invalid prerequisite response',
      );
    }
  });

  it('storageRoots and reveal use UNC paths on Windows', async () => {
    const f = await fixture();
    const snapshot = await f.manager.configureSession(session);
    const start = f.runs.find((args) => args.includes('start'))!;
    const home = start.find((p) => p.startsWith('LYK_DAEMON_HOME='))!.split('=')[1];
    const roots = f.manager.storageRoots();
    expect(roots[0]).toBe('\\\\wsl.localhost\\Lykeion' + home.replaceAll('/', '\\'));
    expect(roots[2]).toBe(
      `\\\\wsl.localhost\\Lykeion\\home\\lykeion\\.config\\lyk\\profiles\\${snapshot.profile}\\daemon`,
    );
    for (const root of roots) expect(root.startsWith('\\\\wsl.localhost\\Lykeion\\')).toBe(true);
  });

  it('keeps the preferences file on the Windows side', async () => {
    const f = await fixture();
    await f.manager.configureSession(session);
    await f.manager.setPreferences({ autoStart: false, autoStop: true });
    expect(f.writes.some((w) => w.file.includes('preferences'))).toBe(false);
    const fresh = new DaemonManager({
      configRoot: f.root,
      apiOrigin: origin,
      cliPath: cli,
      supported: true,
      packaged: true,
      host: wslHost(fakeDistro().distro, 1000),
    });
    await expect(fresh.getPreferences()).resolves.toEqual({ autoStart: false, autoStop: true });
  });

  it('logs out when the distro is not there, but not when it only fails to answer', async () => {
    // Only a distro that is gone has no token left in it; with WSL or
    // virtualization off the distro, and the token, may still be on disk.
    for (const [state, outcome] of [
      ['no-distro', 'resolves'],
      ['ready', 'rejects'],
      ['no-virtualization', 'rejects'],
      ['no-wsl', 'rejects'],
      ['wsl1-only', 'rejects'],
    ] as const) {
      const f = await fixture();
      Object.assign(f.distro, {
        state: async () => state,
        readPrivate: () => Promise.reject(new Error('Invalid private desktop file')),
        privateDir: () => Promise.reject(new Error('Lykeion Linux command failed')),
      });
      if (outcome === 'resolves')
        await expect(f.manager.clearSession()).resolves.toMatchObject({
          authenticatedUserID: null,
        });
      else await expect(f.manager.clearSession()).rejects.toThrow();
    }
  });

  it('quit reports a failed stop while virtualization is off', async () => {
    const f = await fixture();
    await f.manager.configureSession(session);
    await f.manager.setPreferences({ autoStart: true, autoStop: true });
    Object.assign(f.distro, {
      state: async () => 'no-virtualization',
      readPrivate: () => Promise.reject(new Error('Invalid private desktop file')),
      privateDir: () => Promise.reject(new Error('Lykeion Linux command failed')),
    });
    await expect(f.manager.beforeQuit()).rejects.toThrow();
  });

  it('quits with auto-stop on when the distro is not there', async () => {
    const f = await fixture();
    await f.manager.configureSession(session);
    await f.manager.setPreferences({ autoStart: true, autoStop: true });
    Object.assign(f.distro, {
      state: async () => 'no-distro',
      readPrivate: () => Promise.reject(new Error('Invalid private desktop file')),
      privateDir: () => Promise.reject(new Error('Lykeion Linux command failed')),
    });
    await expect(f.manager.beforeQuit()).resolves.toBeUndefined();
  });

  it('refuses to reveal what is not a path inside the distro', async () => {
    const f = await fixture();
    for (const candidate of ['', 'C:\\Windows', '/tmp/../etc', '/etc'])
      expect(f.manager.revealTarget(candidate)).toBeNull();
  });
});
