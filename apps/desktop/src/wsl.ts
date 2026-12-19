import { execFile, spawn as spawnProcess } from 'node:child_process';
import path from 'node:path';

export type WslState =
  'no-wsl' | 'wsl1-only' | 'no-virtualization' | 'no-distro' | 'stale-distro' | 'ready';
export type Exec = (
  file: string,
  args: string[],
  opts: { input?: Buffer | string; timeout: number; env?: NodeJS.ProcessEnv },
) => Promise<{ code: number; stdout: Buffer; stderr?: Buffer }>;
type Spawn = (
  file: string,
  args: string[],
  opts: { detached: true; windowsHide: boolean; stdio: 'ignore'; env: NodeJS.ProcessEnv },
) => {
  unref(): void;
  on(event: 'error', listener: (error: Error) => void): unknown;
};

export const DISTRO = 'Lykeion',
  USER = 'lykeion',
  SETUP_VERSION = 1;
const MAX_PRIVATE = 64 * 1024;
const MISSING = 3;

function powershellExe(): string {
  return path.win32.join(
    process.env.SystemRoot || 'C:\\Windows',
    'System32',
    'WindowsPowerShell',
    'v1.0',
    'powershell.exe',
  );
}

// output joins both streams: wsl.exe may print its error codes on either.
function output(result: { stdout: Buffer; stderr?: Buffer }): string {
  return `${decodeWslOutput(result.stdout)}\n${result.stderr ? decodeWslOutput(result.stderr) : ''}`;
}

// virtualizationOff spots wsl.exe's untranslated codes for a machine whose
// virtualization is off; Task 5 uses it on --import failures too.
export function virtualizationOff(text: string): boolean {
  return /HCS_E_HYPERV_NOT_INSTALLED|HCS_E_SERVICE_NOT_AVAILABLE|0x80370102|HCS_E_VIRTUALIZATION|VIRTUAL_MACHINE_PLATFORM/i.test(
    text,
  );
}

const timedOut = (error: unknown) => (error as { code?: unknown })?.code === 'ETIMEDOUT';

// wslEnv is the environment for wsl.exe: WSLENV is dropped, because WSL
// forwards every Windows variable it names into the distro.
function wslEnv(): NodeJS.ProcessEnv {
  const { WSLENV: _forwarded, ...env } = process.env;
  return { ...env, WSL_UTF8: '1' };
}

export function wslExe(): string {
  return path.win32.join(process.env.SystemRoot || 'C:\\Windows', 'System32', 'wsl.exe');
}

// wsl.exe writes its own messages in UTF-16LE (UTF-8 under WSL_UTF8=1 on
// recent builds), while Linux programs write UTF-8; accept both.
export function decodeWslOutput(raw: Buffer): string {
  if (raw[0] === 0xff && raw[1] === 0xfe) return raw.subarray(2).toString('utf16le');
  if (raw.length >= 2 && raw[0] !== 0 && raw[1] === 0) return raw.toString('utf16le');
  return raw.toString('utf8').replace(/^\uFEFF/, '');
}

function linuxPath(linux: string): string {
  if (!linux.startsWith('/') || linux.includes('\0') || linux.split('/').includes('..'))
    throw new Error('Invalid Linux path');
  return linux;
}

export function linuxToUnc(linux: string): string {
  return `\\\\wsl.localhost\\${DISTRO}${linuxPath(linux).replaceAll('/', '\\')}`;
}

export function uncToLinux(unc: string): string | null {
  const match = /^\\\\(?:wsl\.localhost|wsl\$)\\([^\\]+)(\\.*)?$/i.exec(unc);
  if (!match || match[1].toLowerCase() !== DISTRO.toLowerCase()) return null;
  const linux = (match[2] ?? '\\').replaceAll('\\', '/');
  return linux.split('/').includes('..') ? null : linux;
}

export function execWsl(file: string, args: string[], opts: Parameters<Exec>[2]): ReturnType<Exec> {
  return new Promise((resolve, reject) => {
    const child = execFile(
      file,
      args,
      {
        ...opts,
        encoding: 'buffer',
        maxBuffer: 1024 * 1024,
        killSignal: 'SIGKILL',
        windowsHide: true,
      },
      (error, stdout, stderr) => {
        // A numeric code is the program's exit status; anything else (ENOENT,
        // timeout, overflow) means there is no trustworthy output. A timeout
        // rejects with code ETIMEDOUT so callers can offer to try again.
        if (error?.killed && error.code == null)
          reject(Object.assign(new Error('WSL did not respond'), { code: 'ETIMEDOUT' }));
        else if (error && typeof error.code !== 'number') reject(error);
        else resolve({ code: error ? (error.code as number) : 0, stdout, stderr });
      },
    );
    // A command that exits before reading all of a large input closes the
    // pipe; the exit status reports the failure, so EPIPE must not throw.
    child.stdin?.on('error', () => undefined);
    child.stdin?.end(opts.input);
  });
}

// The scripts are constants and take their path as $1, so no value is ever
// parsed by a shell. readPrivate opens the file once, checks the opened file
// is the one at the path (not a symlink target), then prints the caller's uid,
// the file's owner:mode:links:size:type and at most 64 KiB + 1 of content.
const READ_PRIVATE = `f=$1
[ -e "$f" ] || [ -L "$f" ] || exit ${MISSING}
[ -f "$f" ] && [ ! -L "$f" ] || exit 4
exec 3<"$f" || exit 4
[ "$(stat -L -c %d:%i /dev/fd/3)" = "$(stat -c %d:%i -- "$f")" ] || exit 4
id -u
stat -L -c %u:%a:%h:%s:%F /dev/fd/3
head -c ${MAX_PRIVATE + 1} <&3`;
const WRITE_PRIVATE = `umask 077
t=$(mktemp -- "$1.XXXXXX") || exit 1
cat >"$t" && mv -f -T -- "$t" "$1" || { rm -f -- "$t"; exit 1; }`;

export class WslDistro {
  constructor(
    private readonly exec: Exec = execWsl,
    private readonly spawn: Spawn = spawnProcess,
  ) {}

  private wsl(args: string[], input?: Buffer | string, timeout = 30_000) {
    return this.exec(wslExe(), args, { input, timeout, env: wslEnv() });
  }
  private inDistro(
    args: string[],
    opts: { user?: 'root' | 'lykeion'; input?: Buffer | string; timeout?: number } = {},
  ) {
    return this.wsl(
      ['-d', DISTRO, '-u', opts.user ?? USER, '--exec', ...args],
      opts.input,
      opts.timeout,
    );
  }

  // wsl.exe messages are localized, so states come only from exit codes, the
  // untranslated error codes (Wsl/.../WSL_E_*, HCS_E_*, 0x8037...), structured
  // output and the Windows hypervisor flag, never from message text. A
  // timeout throws so a slow cold boot never looks like a stale distro.
  async state(): Promise<WslState> {
    const call = (args: string[]) =>
      this.wsl(args).catch((error: unknown) => {
        if (timedOut(error)) throw new Error('WSL did not respond');
        return null;
      });
    const status = await call(['--status']);
    if (!status) return 'no-wsl';
    const text = output(status);
    if (virtualizationOff(text)) return 'no-virtualization';
    // With virtualization off wsl.exe reports no code at all, only prose.
    if (status.code !== 0) return (await this.hypervisorAbsent()) ? 'no-virtualization' : 'no-wsl';
    // ponytail: the default version is the only "<label>: 1" line of --status
    // in any locale. Any failure to switch to 2 without a virtualization code
    // (WSL_E_WSL2_NEEDS_KERNEL_UPDATE or otherwise) leaves WSL 2 unusable.
    if (/^[^:\r\n]*:\s*1\s*$/m.test(text)) {
      // Side effect: this changes the user's default WSL version for new distros.
      const set = await call(['--set-default-version', '2']);
      if (!set || set.code !== 0)
        return set && virtualizationOff(output(set)) ? 'no-virtualization' : 'wsl1-only';
    }
    // --quiet prints bare names, one per line; with no distros it exits
    // nonzero with a localized message, which never equals the name.
    const list = await call(['--list', '--quiet']);
    const names = list
      ? decodeWslOutput(list.stdout)
          .split(/\r?\n/)
          .map((line) => line.trim())
      : [];
    if (!names.includes(DISTRO))
      return (await this.hypervisorAbsent()) ? 'no-virtualization' : 'no-distro';
    const marker = await this.inDistro(['cat', '/etc/lykeion-setup']).catch((error: unknown) => {
      if (timedOut(error)) throw new Error('WSL did not respond');
      return null;
    });
    if (!marker) return 'stale-distro';
    if (marker.code !== 0)
      return /WSL_E_DISTRO_NOT_FOUND/.test(output(marker)) ? 'no-distro' : 'stale-distro';
    return Number.parseInt(decodeWslOutput(marker.stdout).trim(), 10) >= SETUP_VERSION
      ? 'ready'
      : 'stale-distro';
  }

  // missing is true only on wsl.exe's untranslated proof that the distro is
  // gone; a timeout, a missing wsl.exe or any other failure is not proof.
  async missing(): Promise<boolean> {
    const result = await this.wsl(['-d', DISTRO, '--exec', 'true']).catch(() => null);
    return !!result && result.code !== 0 && /WSL_E_DISTRO_NOT_FOUND/.test(output(result));
  }

  // hypervisorAbsent is true only when Windows answers False; a failed probe
  // keeps the caller's answer.
  private async hypervisorAbsent(): Promise<boolean> {
    const result = await this.exec(
      powershellExe(),
      [
        '-NoProfile',
        '-NonInteractive',
        '-Command',
        '(Get-CimInstance Win32_ComputerSystem).HypervisorPresent',
      ],
      { timeout: 15_000 },
    ).catch(() => null);
    return result?.code === 0 && decodeWslOutput(result.stdout).trim() === 'False';
  }

  async run(
    args: string[],
    opts?: { user?: 'root' | 'lykeion'; input?: Buffer | string; timeout?: number },
  ): Promise<string> {
    const result = await this.inDistro(args, opts);
    if (result.code !== 0) throw new Error('Lykeion Linux command failed');
    return decodeWslOutput(result.stdout);
  }

  async readPrivate(linux: string): Promise<string | null> {
    const result = await this.inDistro(['sh', '-c', READ_PRIVATE, 'sh', linuxPath(linux)]);
    if (result.code === MISSING) return null;
    const invalid = new Error('Invalid private desktop file');
    if (result.code !== 0) throw invalid;
    const out = result.stdout;
    const first = out.indexOf(0x0a);
    const second = out.indexOf(0x0a, first + 1);
    if (first < 0 || second < 0) throw invalid;
    const self = out.subarray(0, first).toString('utf8');
    const [owner, mode, links, size, ...type] = out
      .subarray(first + 1, second)
      .toString('utf8')
      .split(':');
    const content = out.subarray(second + 1);
    if (
      !/^\d+$/.test(self) ||
      owner !== self ||
      mode !== '600' ||
      links !== '1' ||
      !['regular file', 'regular empty file'].includes(type.join(':')) ||
      Number(size) > MAX_PRIVATE ||
      Number(size) !== content.length
    )
      throw invalid;
    return content.toString('utf8');
  }

  async writePrivate(linux: string, data: string): Promise<void> {
    const result = await this.inDistro(['sh', '-c', WRITE_PRIVATE, 'sh', linuxPath(linux)], {
      input: data,
    });
    if (result.code !== 0) throw new Error('Lykeion could not save a private desktop file');
  }

  async privateDir(linux: string): Promise<void> {
    await this.run(['install', '-d', '-m', '700', '--', linuxPath(linux)]);
  }

  async exists(linux: string): Promise<boolean> {
    return (await this.inDistro(['test', '-e', linuxPath(linux)])).code === 0;
  }

  // Environment values travel in argv; never pass secrets here. env -i keeps
  // whatever wsl.exe hands the distro out of the daemon's environment.
  spawnHold(lyk: string, env: Record<string, string>): void {
    if (linuxPath(lyk).includes('=')) throw new Error('Invalid Linux path');
    const pairs = Object.entries(env).map(([key, value]) => {
      if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key) || value.includes('\0'))
        throw new Error('Invalid daemon environment');
      return `${key}=${value}`;
    });
    const child = this.spawn(
      wslExe(),
      ['-d', DISTRO, '-u', USER, '--exec', 'env', '-i', ...pairs, lyk, 'daemon', 'hold'],
      { detached: true, windowsHide: true, stdio: 'ignore', env: wslEnv() },
    );
    // A failed spawn shows as a stopped daemon in the next status; an
    // unhandled 'error' event would take down the main process.
    child.on('error', () => undefined);
    child.unref();
  }

  // Detached on Windows gives the child its own console window.
  openTerminal(): void {
    const child = this.spawn(wslExe(), ['-d', DISTRO, '-u', USER, '--cd', '~'], {
      detached: true,
      windowsHide: false,
      stdio: 'ignore',
      env: wslEnv(),
    });
    child.on('error', () => undefined);
    child.unref();
  }
}
