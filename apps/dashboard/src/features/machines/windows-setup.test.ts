import { readFileSync } from 'node:fs';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import type {
  DesktopDaemonBridge,
  DesktopPrerequisites,
  DesktopWslBridge,
} from '../../../../desktop/src/daemon-types';
import { daemonSessionKey } from '../../lib/daemon-session';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import LocalSetupCheck from './LocalSetupCheck.vue';
import WindowsSetup from './WindowsSetup.vue';
import { windowsSetupCopy as copy } from './windows-setup-copy';

type State = Awaited<ReturnType<DesktopWslBridge['state']>>;
type Step = Parameters<Parameters<DesktopWslBridge['setup']>[0]>[0];

const cleanups: (() => void)[] = [];
afterEach(() => {
  cleanups.splice(0).forEach((fn) => fn());
  vi.unstubAllGlobals();
});
const settle = async () => {
  await new Promise((resolve) => setTimeout(resolve, 0));
  await nextTick();
};

async function mount(
  options: {
    state?: State | (() => Promise<State>);
    setup?: DesktopWslBridge['setup'];
    sandboxIssue?: Extract<DesktopPrerequisites, { cliAvailable: true }>['sandboxIssue'];
    owner?: string | null;
    status?: string;
  } = {},
) {
  const state = options.state ?? 'ready';
  const wsl = {
    state: vi.fn(typeof state === 'function' ? state : async () => state),
    setup: vi.fn(options.setup ?? (async () => {})),
    openTerminal: vi.fn(async () => {}),
  };
  const daemon = {
    refreshPrerequisites: vi.fn(async () => ({
      cliAvailable: true,
      sandbox: !options.sandboxIssue,
      claude: true,
      codex: false,
      ...(options.sandboxIssue ? { sandboxIssue: options.sandboxIssue } : {}),
    })),
    getSnapshot: vi.fn(async () => ({
      authenticatedUserID: options.owner ?? null,
      status: options.status ?? 'unknown',
    })),
    start: vi.fn(async () => ({})),
  };
  vi.stubGlobal('window', {
    lykeionDesktop: {
      platform: 'win32',
      wsl,
      daemon: daemon as unknown as DesktopDaemonBridge,
    },
  });
  const session = { update: vi.fn(async () => {}) };
  const ready = vi.fn();
  const root = node('root');
  const app = createTreeApp({
    render: () => h(WindowsSetup, { accountId: 'owner', 'onUpdate:ready': ready }),
  });
  app.provide(daemonSessionKey, session as never);
  app.mount(root);
  cleanups.push(() => app.unmount());
  await settle();
  const buttons = () => all(root).filter((n) => n.tag === 'button');
  return {
    root,
    wsl,
    daemon,
    session,
    ready,
    text: () => textOf(root).replace(/\s+/g, ' '),
    buttons,
    click: async () => {
      (buttons()[0]!.props.onClick as () => void)();
      await settle();
    },
    link: () => all(root).find((n) => n.tag === 'a')!,
  };
}

const expectView = (
  t: Awaited<ReturnType<typeof mount>>,
  sentence: string,
  button: string,
  anchor: string,
) => {
  expect(t.text()).toContain(sentence);
  expect(t.buttons()).toHaveLength(1);
  const [only] = t.buttons();
  // A native button is in the tab order and takes its name from its text.
  expect(textOf(only!).trim()).toBe(button);
  expect(only!.props.type).toBe('button');
  expect(only!.props.tabindex).toBeUndefined();
  expect(t.link().props.href).toBe(`https://app.lykeion.tech/docs/windows-setup/#${anchor}`);
  expect(textOf(t.link()).trim()).not.toBe('');
};

describe('Windows setup', () => {
  it.each([
    [
      'no-wsl',
      'Lykeion runs agents in WSL, the Linux environment built into Windows. Turn it on once: open PowerShell as administrator, run wsl --install --no-distribution, then restart your PC.',
      'Check again',
      'turn-on-wsl',
    ],
    [
      'wsl1-only',
      'Your PC has an older WSL. Run wsl --update in PowerShell, then come back.',
      'Check again',
      'update-wsl',
    ],
    [
      'no-virtualization',
      'WSL needs virtualization, which is off on this PC. Turn on Virtual Machine Platform, or ask your IT team to enable virtualization.',
      'Check again',
      'virtualization',
    ],
    [
      'no-distro',
      "Set up Lykeion's Linux environment. This downloads about 390 MB and takes a few minutes.",
      'Set up',
      'set-up',
    ],
    ['stale-distro', "Lykeion's Linux environment needs an update.", 'Update', 'set-up'],
  ] as const)(
    '%s shows its sentence, one button and its guide link',
    async (state, sentence, button, anchor) => {
      const t = await mount({ state });
      expectView(t, sentence, button, anchor);
      expect(t.ready).not.toHaveBeenCalledWith(true);
    },
  );

  it('shows commands as code', async () => {
    const t = await mount({ state: 'no-wsl' });
    expect(
      all(t.root)
        .filter((n) => n.tag === 'code')
        .map(textOf),
    ).toEqual(['wsl --install --no-distribution']);
  });

  it.each(['wsl_interop', 'wsl_automount'] as const)(
    '%s offers to restore the protection',
    async (sandboxIssue) => {
      const t = await mount({ sandboxIssue });
      expectView(
        t,
        "Lykeion's Linux environment was changed so agents could reach Windows. Set it up again to restore the protection.",
        'Set up again',
        'protection',
      );
      // Never ready on the way: the tools would flash before the warning.
      expect(t.ready).not.toHaveBeenCalledWith(true);
      await t.click();
      expect(t.wsl.setup).toHaveBeenCalledOnce();
    },
  );

  it('shows nothing and reports ready once Linux is set up', async () => {
    const t = await mount();
    expect(t.text()).toBe('');
    expect(t.ready).toHaveBeenLastCalledWith(true);
  });

  it('asks again when Windows does not answer', async () => {
    let calls = 0;
    const t = await mount({
      state: async () => {
        if (!calls++) throw new Error('WSL did not respond');
        return 'no-distro';
      },
    });
    expectView(t, "Windows didn't answer in time.", 'Try again', 'set-up');
    await t.click();
    expect(t.text()).toContain('about 390 MB');
    expect(t.wsl.setup).not.toHaveBeenCalled();
  });

  it('shows each setup step, then connects the signed-in account', async () => {
    let report!: (step: Step) => void;
    let finish!: () => void;
    let state: State = 'no-distro';
    const t = await mount({
      state: async () => state,
      setup: (onStep) => {
        report = onStep;
        return new Promise((resolve) => (finish = resolve));
      },
    });
    await t.click();
    expect(t.buttons()[0]!.props['aria-disabled']).toBe(true);
    await t.click();
    expect(t.wsl.setup).toHaveBeenCalledOnce();
    for (const [step, label] of [
      ['download', 'Downloading Linux'],
      ['verify', 'Checking the download'],
      ['import', 'Installing'],
      ['packages', 'Installing tools'],
      ['harden', 'Securing'],
      ['restart', 'Restarting'],
      ['done', 'Done'],
    ] as const) {
      report(step);
      await nextTick();
      const status = all(t.root).find((n) => n.props.role === 'status')!;
      expect(textOf(status).trim()).toBe(label);
    }
    state = 'ready';
    finish();
    await settle();
    expect(t.ready).toHaveBeenLastCalledWith(true);
    expect(t.session.update).toHaveBeenCalledWith('owner');
    expect(t.daemon.start).not.toHaveBeenCalled();
  });

  it('starts the daemon again when setup restarted Linux under it', async () => {
    const t = await mount({ sandboxIssue: 'wsl_interop', owner: 'owner', status: 'running' });
    await t.click();
    expect(t.daemon.start).toHaveBeenCalledOnce();
    expect(t.session.update).not.toHaveBeenCalled();
  });

  it('leaves a stopped daemon stopped after setup', async () => {
    const t = await mount({ sandboxIssue: 'wsl_interop', owner: 'owner', status: 'stopped' });
    await t.click();
    expect(t.daemon.start).not.toHaveBeenCalled();
  });

  it('a failed setup shows the error and tries again', async () => {
    const message = 'Lykeion could not download Linux. Check your connection and try again.';
    const t = await mount({ state: 'no-distro', setup: () => Promise.reject({ message }) });
    await t.click();
    expectView(t, message, 'Try again', 'set-up');
    expect(textOf(all(t.root).find((n) => n.props.role === 'alert')!)).toContain(message);
    expect(t.session.update).not.toHaveBeenCalled();
    await t.click();
    expect(t.wsl.setup).toHaveBeenCalledTimes(2);
  });

  it('a failure that reveals a Windows state shows that state', async () => {
    const t = await mount({
      state: 'no-distro',
      setup: () =>
        Promise.reject({
          message: 'Virtualization is off on this PC.',
          state: 'no-virtualization',
        }),
    });
    await t.click();
    expectView(t, 'WSL needs virtualization', 'Check again', 'virtualization');
  });

  it('a setup that Windows does not answer asks to try again', async () => {
    const t = await mount({
      state: 'no-distro',
      setup: () => Promise.reject({ message: 'WSL did not respond' }),
    });
    await t.click();
    expectView(t, "Windows didn't answer in time.", 'Try again', 'set-up');
  });

  it('keeps showing a running setup after leaving the page', async () => {
    let finish!: () => void;
    const setup: DesktopWslBridge['setup'] = (onStep) => {
      onStep('packages');
      return new Promise((resolve) => (finish = resolve));
    };
    const first = await mount({ state: 'no-distro', setup });
    await first.click();
    cleanups.splice(0).forEach((fn) => fn());
    const second = await mount({ state: 'no-distro' });
    expect(second.text()).toContain('Installing tools');
    expect(second.buttons()[0]!.props['aria-disabled']).toBe(true);
    finish();
    await settle();
    expect(second.text()).toContain('about 390 MB');
    expect(second.buttons()[0]!.props['aria-disabled']).toBe(false);
  });

  it('lists the error sentences the desktop app really uses', () => {
    const source = ['wsl-setup.ts', 'wsl.ts']
      .map((file) => readFileSync(`apps/desktop/src/${file}`, 'utf8'))
      .join('\n');
    for (const sentence of Object.values(copy.errors)) expect(source).toContain(sentence);
  });
});

describe('provider sign-in on Windows', () => {
  function check() {
    const root = node('root');
    const app = createTreeApp(LocalSetupCheck);
    app.mount(root);
    cleanups.push(() => app.unmount());
    return root;
  }
  it('points to the Lykeion terminal and opens it', () => {
    const openTerminal = vi.fn(() => Promise.reject(new Error('no wsl.exe')));
    vi.stubGlobal('window', { lykeionDesktop: { platform: 'win32', wsl: { openTerminal } } });
    const root = check();
    expect(textOf(root)).toContain('Run these in the Lykeion terminal');
    expect(textOf(root)).not.toContain('Check provider sign-in in your terminal');
    const button = all(root).find((n) => n.tag === 'button')!;
    expect(textOf(button).trim()).toBe('Open Lykeion terminal');
    (button.props.onClick as () => void)();
    expect(openTerminal).toHaveBeenCalledOnce();
  });
  it('is unchanged elsewhere', () => {
    vi.stubGlobal('window', { lykeionDesktop: { platform: 'darwin' } });
    const root = check();
    expect(textOf(root)).toContain('Check provider sign-in in your terminal');
    expect(all(root).some((n) => n.tag === 'button')).toBe(false);
  });
});
