import { createHash } from 'node:crypto';
import { readFile } from 'node:fs/promises';
import type { DaemonRuntimeLike } from './daemon-runtime.js';
import { USER, type WslDistro } from './wsl.js';

const sha = /^[a-f0-9]{64}$/;
const ROOT = `/home/${USER}/.lyk/desktop-runtime`;
const REINSTALL = 'The bundled Lykeion runtime is missing or invalid. Reinstall the app.';

// INSTALL is a constant: the runtime folder ($1) and digest ($2) arrive as
// arguments and the binary on stdin. It refuses symlinked folders, writes a
// temporary copy in a 700 folder, checks its digest inside the distro and
// only then moves it into place.
export const INSTALL = `umask 077
d=$1/$2
[ ! -L "$1" ] && [ ! -L "$d" ] || exit 1
mkdir -p -- "$d" && [ ! -L "$1" ] && [ ! -L "$d" ] && chmod 700 -- "$1" "$d" || exit 1
t=$(mktemp -- "$d/.lyk-XXXXXXXX") || exit 1
if cat >"$t" && [ "$(sha256sum <"$t")" = "$2  -" ] && chmod 755 -- "$t" && mv -f -T -- "$t" "$d/lyk"; then exit 0; fi
rm -f -- "$t"
exit 1`;

// CHECK prints the copy's device:inode:size:mtime:ctime when the folders are
// not symlinks and the copy is a plain file of user $3 that only its owner
// can write; with $4 = hash it then prints the copy's digest.
export const CHECK = `d=$1/$2
[ -d "$1" ] && [ ! -L "$1" ] && [ -d "$d" ] && [ ! -L "$d" ] || exit 1
s=$(find "$d/lyk" -maxdepth 0 -type f -user "$3" ! -perm /022 -printf '%D:%i:%s:%T@:%C@')
[ -n "$s" ] || exit 1
echo "$s"
[ "$4" != hash ] || sha256sum <"$d/lyk"`;

// WslDaemonRuntime keeps the daemon's copies of the bundled linux lyk inside
// the Lykeion distro, with the same rules as DaemonRuntime.
export class WslDaemonRuntime implements DaemonRuntimeLike {
  // checked maps a digest to the stat line of the copy last hashed for it.
  private readonly checked = new Map<string, string>();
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
  // verified returns the copy for hash when CHECK passes and the copy has
  // that digest. A copy whose stat line is unchanged since it was hashed is
  // not hashed again.
  async verified(hash: string): Promise<string | null> {
    if (!sha.test(hash)) return null;
    const check = (...mode: string[]) =>
      this.distro.run(['sh', '-c', CHECK, 'sh', ROOT, hash, USER, ...mode]);
    try {
      const known = this.checked.get(hash);
      if (known && (await check()).trim() === known) return this.binary(hash);
      this.checked.delete(hash);
      const [stat, digest] = (await check('hash')).trim().split('\n');
      if (digest !== `${hash}  -`) return null;
      this.checked.set(hash, stat);
      return this.binary(hash);
    } catch {
      return null;
    }
  }
  // ready makes sure a checked copy is there for the commands that run
  // before the first start, such as status, stop and prerequisites.
  async ready(): Promise<boolean> {
    try {
      if (await this.verified(this.sha256)) return true;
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
    // A bad bundle is checked here, so a failure below is WSL's, not the app's.
    if (!input || createHash('sha256').update(input).digest('hex') !== this.sha256)
      throw new Error(REINSTALL);
    try {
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
      throw new Error('Lykeion could not copy its runtime into Linux. Try again.');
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
    // Removing old copies is best-effort: the daemon has already started.
    try {
      // '/' never appears in a file name, so it separates them safely.
      const names = (
        await this.distro.run(['find', ROOT, '-mindepth', '1', '-maxdepth', '1', '-printf', '%f/'])
      ).split('/');
      const old = names.filter((name) => sha.test(name) && name !== hash && name !== previous);
      if (old.length)
        await this.distro.run(['rm', '-rf', '--', ...old.map((name) => `${ROOT}/${name}`)]);
    } catch {
      // The next start tries again.
    }
  }
}
