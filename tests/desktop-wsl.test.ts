// @vitest-environment node
import { EventEmitter } from 'node:events';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  DISTRO,
  SETUP_VERSION,
  USER,
  WslDistro,
  decodeWslOutput,
  execWsl,
  virtualizationOff,
  linuxToUnc,
  uncToLinux,
  type Exec,
} from '../apps/desktop/src/wsl.js';

type Call = { file: string; args: string[]; input?: Buffer | string; env?: NodeJS.ProcessEnv };
type Reply = { code: number; stdout: string | Buffer; stderr?: string | Buffer } | Error;

// fake answers each call by the first matching rule and records every call.
function fake(rules: [(args: string[]) => boolean, Reply][]) {
  const calls: Call[] = [];
  const exec: Exec = async (file, args, opts) => {
    calls.push({ file, args, input: opts.input, env: opts.env });
    const rule = rules.find(([match]) => match(args));
    if (!rule) throw new Error(`unexpected call ${args.join(' ')}`);
    const reply = rule[1];
    if (reply instanceof Error) throw reply;
    return {
      code: reply.code,
      stdout: Buffer.from(reply.stdout),
      stderr: reply.stderr === undefined ? undefined : Buffer.from(reply.stderr),
    };
  };
  return { exec, calls };
}
const has = (word: string) => (args: string[]) => args.includes(word);
const utf16 = (text: string) =>
  Buffer.concat([Buffer.from([0xff, 0xfe]), Buffer.from(text, 'utf16le')]);
const status = { code: 0, stdout: 'Default Distribution: Ubuntu\r\nDefault Version: 2\r\n' };
const listed = { code: 0, stdout: utf16('Ubuntu\r\nLykeion\r\n') };

describe('decodeWslOutput', () => {
  const text = '  NAME       STATE           VERSION\r\n* Lykeion    Running         2\r\n';
  it('parses UTF-16LE output', () => {
    expect(decodeWslOutput(Buffer.from(text))).toBe(text);
    expect(decodeWslOutput(utf16(text))).toBe(text);
    expect(decodeWslOutput(Buffer.from(text, 'utf16le'))).toBe(text);
  });
});

describe('WslDistro.state', () => {
  it('no-wsl when wsl.exe is missing', async () => {
    const { exec } = fake([[() => true, Object.assign(new Error('spawn'), { code: 'ENOENT' })]]);
    expect(await new WslDistro(exec).state()).toBe('no-wsl');
  });
  it('wsl1-only when WSL 2 cannot be made the default', async () => {
    const { exec, calls } = fake([
      [has('--status'), { code: 0, stdout: utf16('Versione predefinita: 1\r\n') }],
      [
        has('--set-default-version'),
        {
          code: 1,
          stdout: utf16(
            'Aggiornamento necessario.\r\nCodice errore: Wsl/WSL_E_WSL2_NEEDS_KERNEL_UPDATE\r\n',
          ),
        },
      ],
    ]);
    expect(await new WslDistro(exec).state()).toBe('wsl1-only');
    expect(calls[1].args).toEqual(['--set-default-version', '2']);
  });
  it('no-virtualization when Hyper-V or the Virtual Machine Platform is off', async () => {
    const hcs = fake([
      [has('--status'), { code: 1, stdout: 'Error code: Wsl/HCS_E_HYPERV_NOT_INSTALLED\r\n' }],
    ]);
    expect(await new WslDistro(hcs.exec).state()).toBe('no-virtualization');
    const vmp = fake([
      [has('--status'), { code: 0, stdout: 'Versione predefinita: 1\r\n' }],
      [
        has('--set-default-version'),
        {
          code: 1,
          stdout: utf16('Abilitare la funzionalità.\r\nCodice errore: Wsl/0x80370102\r\n'),
        },
      ],
    ]);
    expect(await new WslDistro(vmp.exec).state()).toBe('no-virtualization');
  });
  it('no-distro when Lykeion is not listed', async () => {
    const { exec, calls } = fake([
      [has('--status'), status],
      [has('--list'), { code: 0, stdout: utf16('Ubuntu\r\nLykeionX\r\n') }],
    ]);
    expect(await new WslDistro(exec).state()).toBe('no-distro');
    expect(calls[1].args).toEqual(['--list', '--quiet']);
  });
  it('no-distro from a localized Italian error, by its error code', async () => {
    const italian = utf16(
      'Nessuna distribuzione con il nome specificato.\r\nCodice errore: Wsl/Service/WSL_E_DISTRO_NOT_FOUND\r\n',
    );
    const unlisted = fake([
      [has('--status'), status],
      [has('--list'), { code: 1, stdout: italian }],
    ]);
    expect(await new WslDistro(unlisted.exec).state()).toBe('no-distro');
    // Removed between the listing and the marker read.
    const vanished = fake([
      [has('--status'), status],
      [has('--list'), listed],
      [has('cat'), { code: 1, stdout: italian }],
    ]);
    expect(await new WslDistro(vanished.exec).state()).toBe('no-distro');
  });
  it('stale-distro when the setup marker is older or missing', async () => {
    const older = fake([
      [has('--status'), status],
      [has('--list'), listed],
      [has('cat'), { code: 0, stdout: `${SETUP_VERSION - 1}\n` }],
    ]);
    expect(await new WslDistro(older.exec).state()).toBe('stale-distro');
    const missing = fake([
      [has('--status'), status],
      [has('--list'), listed],
      [has('cat'), { code: 1, stdout: '' }],
    ]);
    expect(await new WslDistro(missing.exec).state()).toBe('stale-distro');
  });
  it('ready when the setup marker matches', async () => {
    const { exec, calls } = fake([
      [has('--status'), status],
      [has('--list'), listed],
      [has('cat'), { code: 0, stdout: `${SETUP_VERSION}\n` }],
    ]);
    expect(await new WslDistro(exec).state()).toBe('ready');
    expect(calls[2].args).toEqual([
      '-d',
      DISTRO,
      '-u',
      USER,
      '--exec',
      'cat',
      '/etc/lykeion-setup',
    ]);
  });
});

// Captured on an Italian Windows PC with virtualization off and no distros.
const italianStatus = utf16(
  'Versione predefinita: 2\r\n' +
    'WSL1 non è supportato con la configurazione del computer corrente.\r\n' +
    'Per usare WSL1, è necessario abilitare il componente facoltativo "Sottosistema Windows per Linux".\r\n' +
    'Impossibile avviare WSL2 perché la virtualizzazione non è abilitata in questo computer.\r\n' +
    'Verificare che il componente facoltativo "Piattaforma macchina virtuale" sia abilitato e che la virtualizzazione sia attivata nelle impostazioni del firmware del computer.\r\n\r\n' +
    'Abilitare "Virtual Machine Platform" eseguendo: wsl.exe --install --no-distribution\r\n\r\n' +
    'Per informazioni, visitare https://aka.ms/enablevirtualization\r\n',
);
const italianNoDistros = utf16(
  'sottosistema Windows per Linux non ha distribuzioni installate.\r\n' +
    'Per risolvere il problema, installare una distribuzione con le istruzioni seguenti:\r\n' +
    "Usare 'wsl.exe --list --online' per elencare le distribuzioni disponibili\r\n" +
    "e 'wsl.exe --install <Distro>' per l'installazione.\r\n",
);
const notFound = utf16(
  'Nessuna distribuzione con il nome specificato.\r\nCodice errore: Wsl/Service/WSL_E_DISTRO_NOT_FOUND\r\n',
);
const probe = (args: string[]) => args.join(' ').includes('HypervisorPresent');

describe('WslDistro.missing', () => {
  const enter = (args: string[]) => args.join(' ') === `-d ${DISTRO} --exec true`;
  it('is true only on WSL_E_DISTRO_NOT_FOUND from entering the distro', async () => {
    const { exec, calls } = fake([[enter, { code: 1, stdout: notFound }]]);
    expect(await new WslDistro(exec).missing()).toBe(true);
    expect(calls.map((call) => call.args)).toEqual([['-d', DISTRO, '--exec', 'true']]);
  });
  it('is false when --list fails but the distro is there', async () => {
    const { exec } = fake([
      [has('--list'), { code: 1, stdout: '' }],
      [enter, { code: 0, stdout: '' }],
    ]);
    expect(await new WslDistro(exec).missing()).toBe(false);
  });
  it('is false on any other failure', async () => {
    for (const reply of [
      { code: 1, stdout: utf16('Errore imprevisto.\r\nCodice errore: Wsl/Service/E_UNEXPECTED\r\n') },
      { code: 1, stdout: '' },
      Object.assign(new Error('WSL did not respond'), { code: 'ETIMEDOUT' }),
      Object.assign(new Error('spawn'), { code: 'ENOENT' }),
    ]) {
      const { exec } = fake([[enter, reply]]);
      expect(await new WslDistro(exec).missing()).toBe(false);
    }
  });
});

describe('WslDistro.state on captured Windows output', () => {
  for (const code of [0, 1]) {
    it(`no-virtualization when --status exits ${code} and no hypervisor is present`, async () => {
      const { exec, calls } = fake([
        [probe, { code: 0, stdout: 'False\r\n' }],
        [has('--status'), { code, stdout: italianStatus }],
        [has('--list'), { code: 1, stdout: italianNoDistros }],
      ]);
      expect(await new WslDistro(exec).state()).toBe('no-virtualization');
      const ps = calls.find((call) => probe(call.args))!;
      expect(ps.file).toMatch(/powershell\.exe$/i);
      expect(ps.args).toEqual([
        '-NoProfile',
        '-NonInteractive',
        '-Command',
        '(Get-CimInstance Win32_ComputerSystem).HypervisorPresent',
      ]);
    });
  }
  it('keeps the answer when a hypervisor is present or the probe fails', async () => {
    const present = fake([
      [probe, { code: 0, stdout: 'True\r\n' }],
      [has('--status'), { code: 0, stdout: italianStatus }],
      [has('--list'), { code: 1, stdout: italianNoDistros }],
    ]);
    expect(await new WslDistro(present.exec).state()).toBe('no-distro');
    const failing = fake([
      [probe, new Error('powershell missing')],
      [has('--status'), { code: 1, stdout: italianStatus }],
    ]);
    expect(await new WslDistro(failing.exec).state()).toBe('no-wsl');
  });
  it('reads error codes from stderr', async () => {
    const { exec } = fake([
      [has('--status'), status],
      [has('--list'), listed],
      [has('cat'), { code: 1, stdout: '', stderr: notFound }],
    ]);
    expect(await new WslDistro(exec).state()).toBe('no-distro');
  });
  it('throws when WSL does not respond instead of asking for setup again', async () => {
    const { exec } = fake([
      [has('--status'), status],
      [has('--list'), listed],
      [has('cat'), Object.assign(new Error('timed out'), { code: 'ETIMEDOUT' })],
    ]);
    await expect(new WslDistro(exec).state()).rejects.toThrow('WSL did not respond');
    const status_ = fake([
      [has('--status'), Object.assign(new Error('timed out'), { code: 'ETIMEDOUT' })],
    ]);
    await expect(new WslDistro(status_.exec).state()).rejects.toThrow('WSL did not respond');
  });
});

describe('virtualizationOff', () => {
  it('recognises the import failure captured with virtualization off', () => {
    expect(
      virtualizationOff(
        'Codice errore: Wsl/Service/RegisterDistro/CreateVm/HCS/HCS_E_SERVICE_NOT_AVAILABLE',
      ),
    ).toBe(true);
    expect(virtualizationOff('Codice errore: Wsl/Service/WSL_E_DISTRO_NOT_FOUND')).toBe(false);
  });
});

describe('execWsl', () => {
  // sh and sleep stand in for wsl.exe; Windows has neither.
  it.skipIf(process.platform === 'win32')('captures stderr and reports timeouts distinguishably', async () => {
    const done = await execWsl('sh', ['-c', 'cat; echo err >&2; exit 2'], {
      input: 'in',
      timeout: 5000,
    });
    expect(done.code).toBe(2);
    expect(done.stdout.toString()).toBe('in');
    expect(done.stderr?.toString()).toBe('err\n');
    await expect(execWsl('sleep', ['5'], { timeout: 100 })).rejects.toMatchObject({
      code: 'ETIMEDOUT',
    });
  });
  it('rejects a missing program as ENOENT', async () => {
    await expect(execWsl('/nonexistent/wsl.exe', [], { timeout: 1000 })).rejects.toMatchObject({
      code: 'ENOENT',
    });
  });
});

describe('UNC paths', () => {
  it('linuxToUnc / uncToLinux round-trip', () => {
    expect(linuxToUnc('/home/lykeion/x')).toBe('\\\\wsl.localhost\\Lykeion\\home\\lykeion\\x');
    expect(uncToLinux(linuxToUnc('/home/lykeion/x'))).toBe('/home/lykeion/x');
    expect(uncToLinux('\\\\wsl$\\Lykeion\\home\\lykeion\\x')).toBe('/home/lykeion/x');
    expect(uncToLinux('\\\\wsl.localhost\\Other\\x')).toBeNull();
    expect(uncToLinux('C:\\x')).toBeNull();
    expect(uncToLinux('\\\\wsl.localhost\\Lykeion\\home\\..\\etc')).toBeNull();
    expect(() => linuxToUnc('home/x')).toThrow();
  });
});

describe('WslDistro commands', () => {
  afterEach(() => vi.unstubAllEnvs());
  it('run never builds a shell string', async () => {
    vi.stubEnv('WSLENV', 'USERPROFILE/p');
    const { exec, calls } = fake([[() => true, { code: 0, stdout: 'ok\n' }]]);
    const distro = new WslDistro(exec);
    expect(await distro.run(['ls', '-la', '/home/lykeion/a b; rm -rf /'])).toBe('ok\n');
    expect(calls[0].args).toEqual([
      '-d',
      'Lykeion',
      '-u',
      'lykeion',
      '--exec',
      'ls',
      '-la',
      '/home/lykeion/a b; rm -rf /',
    ]);
    expect(calls[0].env?.WSL_UTF8).toBe('1');
    // WSLENV would forward Windows variables into the distro.
    expect(calls[0].env).not.toHaveProperty('WSLENV');
    await distro.run(['id'], { user: 'root' });
    expect(calls[1].args.slice(0, 5)).toEqual(['-d', 'Lykeion', '-u', 'root', '--exec']);
    const failing = fake([[() => true, { code: 2, stdout: '' }]]);
    await expect(new WslDistro(failing.exec).run(['false'])).rejects.toThrow();
  });
  it('writePrivate sends data on stdin, not argv', async () => {
    const { exec, calls } = fake([[() => true, { code: 0, stdout: '' }]]);
    await new WslDistro(exec).writePrivate('/home/lykeion/.lyk/token', 'lyk_secret-token');
    expect(calls[0].input).toBe('lyk_secret-token');
    expect(calls[0].args.join(' ')).not.toContain('lyk_secret-token');
    expect(calls[0].args.slice(0, 7)).toEqual([
      '-d',
      'Lykeion',
      '-u',
      'lykeion',
      '--exec',
      'sh',
      '-c',
    ]);
    expect(calls[0].args.slice(-2)).toEqual(['sh', '/home/lykeion/.lyk/token']);
  });
  it('readPrivate rejects a world-readable file', async () => {
    const { exec } = fake([
      [() => true, { code: 0, stdout: '1000\n1000:644:1:5:regular file\nhello' }],
    ]);
    await expect(new WslDistro(exec).readPrivate('/home/lykeion/x')).rejects.toThrow(
      'Invalid private desktop file',
    );
  });
  it('readPrivate returns content and validates the stat line', async () => {
    const read = (stdout: string, code = 0) =>
      new WslDistro(fake([[() => true, { code, stdout }]]).exec).readPrivate('/home/lykeion/x');
    expect(await read('1000\n1000:600:1:5:regular file\nhello')).toBe('hello');
    expect(await read('', 3)).toBeNull();
    for (const bad of [
      '1000\n0:600:1:5:regular file\nhello', // owned by root
      '1000\n1000:600:2:5:regular file\nhello', // hard link
      '1000\n1000:600:1:70000:regular file\nhello', // too large
      '1000\n1000:600:1:5:fifo\nhello', // not a regular file
      '1000\n1000:600:1:9:regular file\nhello', // size changed while reading
    ])
      await expect(read(bad)).rejects.toThrow('Invalid private desktop file');
    await expect(read('', 4)).rejects.toThrow('Invalid private desktop file');
  });
  it('exists, privateDir and spawnHold pass argv only', async () => {
    vi.stubEnv('WSLENV', 'USERPROFILE/p');
    const { exec, calls } = fake([
      [has('-e'), { code: 1, stdout: '' }],
      [() => true, { code: 0, stdout: '' }],
    ]);
    const spawned: {
      file: string;
      args: string[];
      opts: { env?: NodeJS.ProcessEnv };
      unref: boolean;
    }[] = [];
    const spawn = (file: string, args: string[], opts: object) => {
      const child = { file, args, opts, unref: false };
      spawned.push(child);
      return Object.assign(new EventEmitter(), { unref: () => void (child.unref = true) });
    };
    const distro = new WslDistro(exec, spawn);
    expect(await distro.exists('/home/lykeion/missing')).toBe(false);
    await distro.privateDir('/home/lykeion/.lyk');
    expect(calls[1].args.slice(5)).toEqual([
      'install',
      '-d',
      '-m',
      '700',
      '--',
      '/home/lykeion/.lyk',
    ]);
    distro.spawnHold('/home/lykeion/.lyk/bin/lyk', { LYK_SERVER_URL: 'https://app.lykeion.tech' });
    expect(spawned[0].args).toEqual([
      '-d',
      'Lykeion',
      '-u',
      'lykeion',
      '--exec',
      'env',
      '-i',
      'LYK_SERVER_URL=https://app.lykeion.tech',
      '/home/lykeion/.lyk/bin/lyk',
      'daemon',
      'hold',
    ]);
    expect(spawned[0].opts).toMatchObject({ detached: true, windowsHide: true, stdio: 'ignore' });
    expect(spawned[0].unref).toBe(true);
    expect(spawned[0].opts.env).toBeDefined();
    expect(spawned[0].opts.env).not.toHaveProperty('WSLENV');
    expect(() => distro.spawnHold('lyk', {})).toThrow();
    expect(() => distro.spawnHold('/x/lyk', { 'A=B': 'c' })).toThrow();
    distro.openTerminal();
    expect(spawned[1].args).toEqual(['-d', 'Lykeion', '-u', 'lykeion', '--cd', '~']);
  });
  it('spawnHold swallows an asynchronous spawn failure', () => {
    const child = Object.assign(new EventEmitter(), { unref: () => undefined });
    const distro = new WslDistro(fake([]).exec, () => child);
    distro.spawnHold('/home/lykeion/.lyk/bin/lyk', {});
    expect(() => child.emit('error', new Error('spawn wsl.exe ENOENT'))).not.toThrow();
  });
});
