// @vitest-environment node
import { expect, it, vi } from 'vitest';
import { installWslIPC } from '../apps/desktop/src/wsl-ipc.js';
import { WslSetupError, type SetupStep } from '../apps/desktop/src/wsl-setup.js';

type Handler = (event: unknown) => Promise<unknown>;
function fixture(setup: (onStep: (s: SetupStep) => void) => Promise<void> = async () => {}) {
  const handlers = new Map<string, Handler>();
  const sender = { send: vi.fn(), isDestroyed: vi.fn(() => false) };
  const distro = { state: vi.fn(async () => 'no-distro' as const), openTerminal: vi.fn() };
  const run = vi.fn(setup);
  installWslIPC(
    { handle: (channel: string, handler: Handler) => handlers.set(channel, handler) } as never,
    (event) => (event as unknown as { trusted: boolean }).trusted,
    distro,
    run,
  );
  const invoke = (channel: string, trusted = true) => handlers.get(channel)!({ trusted, sender });
  return { handlers, sender, distro, run, invoke };
}

it('refuses every WSL call from an untrusted sender', async () => {
  const f = fixture();
  expect([...f.handlers.keys()].sort()).toEqual([
    'lykeion:wsl:open-terminal',
    'lykeion:wsl:setup',
    'lykeion:wsl:state',
  ]);
  for (const channel of f.handlers.keys())
    await expect(f.invoke(channel, false)).rejects.toThrow('Invalid sender');
  expect(f.distro.state).not.toHaveBeenCalled();
  expect(f.distro.openTerminal).not.toHaveBeenCalled();
  expect(f.run).not.toHaveBeenCalled();
});

it('answers the state and opens the terminal', async () => {
  const f = fixture();
  await expect(f.invoke('lykeion:wsl:state')).resolves.toBe('no-distro');
  await f.invoke('lykeion:wsl:open-terminal');
  expect(f.distro.openTerminal).toHaveBeenCalledOnce();
});

it('sends setup steps to the window that asked, while it exists', async () => {
  const f = fixture(async (onStep) => {
    onStep('download');
    f.sender.isDestroyed.mockReturnValue(true);
    onStep('verify');
  });
  await expect(f.invoke('lykeion:wsl:setup')).resolves.toBeNull();
  expect(f.sender.send.mock.calls).toEqual([['lykeion:wsl:setup-step', 'download']]);
});

it('returns a setup failure with the state it revealed', async () => {
  const off = fixture(async () => {
    throw new WslSetupError('Virtualization is off on this PC.', 'no-virtualization');
  });
  await expect(off.invoke('lykeion:wsl:setup')).resolves.toEqual({
    message: 'Virtualization is off on this PC.',
    state: 'no-virtualization',
  });
  const other = fixture(async () => {
    throw new Error('Lykeion could not restart Linux.');
  });
  await expect(other.invoke('lykeion:wsl:setup')).resolves.toEqual({
    message: 'Lykeion could not restart Linux.',
  });
});
