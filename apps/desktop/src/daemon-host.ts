import { execFile } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { chmod, lstat, mkdir, readFile, readdir, rename, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import os from 'node:os';
import { USER, linuxToUnc, type WslDistro } from './wsl.js';

export type CommandOptions = { env: NodeJS.ProcessEnv; timeout: number };

// DaemonHost is where the daemon and its private files live: this computer
// (POSIX) or the Lykeion WSL distro on Windows. Paths are the daemon's own.
export interface DaemonHost {
  configRoot: string;
  daemonHome(runtime?: string): string;
  envDir(runtime?: string): string;
  // PATH, HOME and TMPDIR for daemon commands. inheritEnv says whether
  // commands also get the app's own environment; WSL never forwards it.
  system(): { PATH: string; HOME: string; TMPDIR: string };
  inheritEnv: boolean;
  readPrivateJSON(file: string): Promise<Record<string, unknown> | null>;
  writePrivateJSON(file: string, value: unknown, allowed?: () => boolean): Promise<boolean>;
  privateDirectory(dir: string): Promise<void>;
  exists(file: string): Promise<boolean>;
  list(dir: string): Promise<string[]>;
  // remove deletes a file or folder; a missing one is not an error.
  remove(file: string): Promise<void>;
  execute(file: string, args: string[], options: CommandOptions): Promise<string>;
  afterStart?(cli: string, env: Record<string, string>): void;
  revealPath(linux: string): string;
  // absent is true only when the place the daemon lives in, and the token
  // kept there, no longer exists, so no daemon can be running there.
  // run, so no daemon is running there.
  absent?(): Promise<boolean>;
}

export function object(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value))
    throw new Error('Invalid daemon response');
  return value as Record<string, unknown>;
}

export function executeDaemon(
  file: string,
  args: string[],
  options: CommandOptions,
): Promise<string> {
  return new Promise((resolve, reject) =>
    execFile(
      file,
      args,
      { ...options, maxBuffer: 64 * 1024, killSignal: 'SIGKILL', windowsHide: true },
      (error, stdout) =>
        error ? reject(new Error('Daemon command failed or timed out')) : resolve(stdout),
    ),
  );
}

async function readJSON(file: string): Promise<Record<string, unknown> | null> {
  try {
    const info = await lstat(file);
    if (
      !info.isFile() ||
      (process.geteuid && info.uid !== process.geteuid()) ||
      info.nlink !== 1 ||
      info.isSymbolicLink() ||
      info.size > 64 * 1024 ||
      // Windows reports no POSIX mode; only the preferences file is read there.
      (process.platform !== 'win32' && (info.mode & 0o077) !== 0)
    )
      throw new Error('Invalid private desktop file');
    return object(JSON.parse(await readFile(file, 'utf8')));
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === 'ENOENT') return null;
    // Parser errors can include token-bearing JSON.
    // eslint-disable-next-line preserve-caught-error
    throw new Error('Cannot read desktop daemon configuration');
  }
}

async function privateDirectory(directory: string): Promise<void> {
  await mkdir(directory, { recursive: true, mode: 0o700 });
  const info = await lstat(directory);
  if (
    !info.isDirectory() ||
    info.isSymbolicLink() ||
    (process.geteuid && info.uid !== process.geteuid())
  )
    throw new Error('Invalid desktop profile directory');
  await chmod(directory, 0o700);
}

export function posixHost(configRoot: string): DaemonHost {
  return {
    configRoot,
    // Without a runtime these match the daemon's own defaults in server/internal/cli/daemon.go.
    daemonHome: (runtime) =>
      path.join(
        os.tmpdir(),
        'lykeion-' + (process.getuid?.() ?? -1) + (runtime ? '-' + runtime : '') + '-workspaces',
      ),
    envDir: (runtime) => path.join(os.homedir(), '.lyk', runtime ? 'envs-' + runtime : 'envs'),
    system: () => ({
      PATH: [
        ...(process.env.PATH?.split(path.delimiter).filter(Boolean) ?? []),
        path.join(os.homedir(), '.local', 'bin'),
        '/usr/local/bin',
        ...(process.platform === 'darwin' ? ['/opt/homebrew/bin'] : []),
      ].join(path.delimiter),
      HOME: os.homedir(),
      TMPDIR: os.tmpdir(),
    }),
    inheritEnv: true,
    readPrivateJSON: readJSON,
    async writePrivateJSON(file, value, allowed) {
      await privateDirectory(path.dirname(file));
      const temporary = `${file}.${randomUUID()}.tmp`;
      try {
        await writeFile(temporary, JSON.stringify(value), { mode: 0o600, flag: 'wx' });
        if (allowed && !allowed()) return false;
        await rename(temporary, file);
        return true;
      } finally {
        await rm(temporary, { force: true });
      }
    },
    privateDirectory,
    async exists(file) {
      try {
        await lstat(file);
        return true;
      } catch (error) {
        if ((error as NodeJS.ErrnoException).code === 'ENOENT') return false;
        throw error;
      }
    },
    list: (dir) => readdir(dir),
    remove: (file) => rm(file, { recursive: true, force: true }),
    execute: executeDaemon,
    revealPath: (file) => file,
  };
}

const environmentKey = /^[A-Za-z_][A-Za-z0-9_]*$/;

// wslHost runs the daemon as the distro's user. Commands get only the
// environment the manager sets plus USER and LOGNAME, passed through env -i
// in argv, so nothing from Windows reaches the daemon and secrets go only
// through writePrivateJSON's stdin. uid is the distro user's.
export function wslHost(
  distro: Pick<
    WslDistro,
    'run' | 'readPrivate' | 'writePrivate' | 'privateDir' | 'exists' | 'spawnHold' | 'state'
  >,
  uid: number,
): DaemonHost {
  const home = `/home/${USER}`;
  const identity = { USER, LOGNAME: USER };
  const unreadable = () => new Error('Cannot read desktop daemon configuration');
  return {
    configRoot: `${home}/.config/lyk`,
    // The daemon's own defaults (server/internal/cli/daemon.go) for the distro user.
    daemonHome: (runtime) => `/tmp/lykeion-${uid}${runtime ? '-' + runtime : ''}-workspaces`,
    envDir: (runtime) => `${home}/.lyk/${runtime ? 'envs-' + runtime : 'envs'}`,
    system: () => ({
      PATH: `${home}/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin`,
      HOME: home,
      TMPDIR: '/tmp',
    }),
    inheritEnv: false,
    async readPrivateJSON(file) {
      let text: string | null;
      try {
        text = await distro.readPrivate(file);
        if (text === null) return null;
        return object(JSON.parse(text));
      } catch {
        // Parser errors can include token-bearing JSON.
        throw unreadable();
      }
    },
    async writePrivateJSON(file, value, allowed) {
      await distro.privateDir(path.posix.dirname(file));
      if (allowed && !allowed()) return false;
      await distro.writePrivate(file, JSON.stringify(value));
      return true;
    },
    privateDirectory: (dir) => distro.privateDir(dir),
    exists: (file) => distro.exists(file),
    // '/' never appears in a file name, so it separates them safely.
    async list(dir) {
      linuxToUnc(dir);
      const out = await distro.run([
        'find',
        dir,
        '-mindepth',
        '1',
        '-maxdepth',
        '1',
        '-printf',
        '%f/',
      ]);
      return out.split('/').filter(Boolean);
    },
    async remove(file) {
      linuxToUnc(file);
      await distro.run(['rm', '-rf', '--', file]);
    },
    async execute(file, args, options) {
      const pairs = Object.entries({ ...identity, ...options.env }).flatMap(([key, value]) => {
        if (value === undefined) return [];
        if (!environmentKey.test(key) || value.includes('\0'))
          throw new Error('Invalid daemon environment');
        return [`${key}=${value}`];
      });
      if (!file.startsWith('/') || file.includes('=')) throw new Error('Invalid Linux path');
      try {
        return await distro.run(['env', '-i', ...pairs, file, ...args], {
          timeout: options.timeout,
        });
      } catch {
        throw new Error('Daemon command failed or timed out');
      }
    },
    afterStart: (cli, env) => distro.spawnHold(cli, { ...identity, ...env }),
    revealPath: linuxToUnc,
    absent: async () => (await distro.state()) === 'no-distro',
  };
}
