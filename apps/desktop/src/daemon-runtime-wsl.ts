import { readFile } from 'node:fs/promises';
import type { DaemonRuntimeLike } from './daemon-runtime.js';
import { USER, type WslDistro } from './wsl.js';

const sha = /^[a-f0-9]{64}$/;
const ROOT = `/home/${USER}/.lyk/desktop-runtime`;

// INSTALL is a constant: the runtime folder ($1) and digest ($2) arrive as
// arguments and the binary on stdin. It writes a temporary copy in a 700
// folder, checks its digest inside the distro and only then moves it into place.
const INSTALL = `umask 077
d=$1/$2
mkdir -p -- "$d" && chmod 700 -- "$1" "$d" || exit 1
t=$(mktemp -- "$d/.lyk-XXXXXXXX") || exit 1
if cat >"$t" && [ "$(sha256sum <"$t")" = "$2  -" ] && chmod 755 -- "$t" && mv -f -T -- "$t" "$d/lyk"; then exit 0; fi
rm -f -- "$t"
exit 1`;

// WslDaemonRuntime keeps the daemon's copies of the bundled linux lyk inside
// the Lykeion distro, with the same rules as DaemonRuntime.
export class WslDaemonRuntime implements DaemonRuntimeLike {
  constructor(
    private readonly distro: Pick<
      WslDistro,
      'run' | 'readPrivate' | 'writePrivate' | 'privateDir' | 'exists'
    >,
    private readonly bundled: string,
    readonly sha256: string,
  ) {
    if (!sha.test(sha256)) throw new Error('Invalid bundled daemon digest');
  }
  private binary(hash: string) {
    return `${ROOT}/${hash}/lyk`;
  }
  // verified returns the copy for hash when it is a plain file of the distro
  // user that only its owner can write and that has that digest.
  async verified(hash: string): Promise<string | null> {
    if (!sha.test(hash)) return null;
    const file = this.binary(hash);
    try {
      const out = await this.distro.run([
        'find',
        file,
        '-maxdepth',
        '0',
        '-type',
        'f',
        '-user',
        USER,
        '!',
        '-perm',
        '/022',
        '-exec',
        'sha256sum',
        '--',
        '{}',
        '+',
      ]);
      return out.split(' ')[0] === hash ? file : null;
    } catch {
      return null;
    }
  }
  // ready makes sure a copy is there for the commands that run before the
  // first start, such as status. start still verifies it through install.
  async ready(): Promise<boolean> {
    try {
      if (await this.distro.exists(this.binary(this.sha256))) return true;
      // Without the distro or its user, stop before reading the whole binary.
      if (!(await this.distro.exists(`/home/${USER}`))) return false;
      await this.install();
      return true;
    } catch {
      return false;
    }
  }
  async install(): Promise<string> {
    const existing = await this.verified(this.sha256);
    if (existing) return existing;
    // ponytail: the whole binary (~40-80 MB) is held in memory for one stdin write.
    const input = await readFile(this.bundled).catch(() => null);
    try {
      if (!input) throw new Error('missing');
      await this.distro.run(
        [
          'env',
          '-i',
          'PATH=/usr/local/bin:/usr/bin:/bin',
          'sh',
          '-c',
          INSTALL,
          'sh',
          ROOT,
          this.sha256,
        ],
        { input, timeout: 300_000 },
      );
    } catch {
      throw new Error('The bundled Lykeion runtime is missing or invalid. Reinstall the app.');
    }
    const installed = await this.verified(this.sha256);
    if (!installed) throw new Error('The Lykeion runtime could not be installed');
    return installed;
  }
  async lastGood(): Promise<{ sha256: string; path: string } | null> {
    try {
      const state = JSON.parse((await this.distro.readPrivate(`${ROOT}/started.json`)) ?? 'null');
      const file = await this.verified(state?.sha256);
      return file ? { sha256: state.sha256, path: file } : null;
    } catch {
      return null;
    }
  }
  async started(hash: string): Promise<void> {
    const previous = (await this.lastGood())?.sha256;
    await this.distro.privateDir(ROOT);
    await this.distro.writePrivate(`${ROOT}/started.json`, JSON.stringify({ sha256: hash }));
    // '/' never appears in a file name, so it separates them safely.
    const names = (
      await this.distro.run(['find', ROOT, '-mindepth', '1', '-maxdepth', '1', '-printf', '%f/'])
    ).split('/');
    const old = names.filter((name) => sha.test(name) && name !== hash && name !== previous);
    if (old.length)
      await this.distro.run(['rm', '-rf', '--', ...old.map((name) => `${ROOT}/${name}`)]);
  }
}
