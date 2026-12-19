import type { IpcMain, IpcMainInvokeEvent } from 'electron';
import type { WslSetupFailure } from './daemon-types.js';
import { WslSetupError, type SetupStep } from './wsl-setup.js';
import type { WslDistro } from './wsl.js';

// installWslIPC answers the Windows setup screen. Every call needs a trusted
// sender; setup reports its steps only to the window that asked.
export function installWslIPC(
  ipc: Pick<IpcMain, 'handle'>,
  trusted: (event: IpcMainInvokeEvent) => boolean,
  distro: Pick<WslDistro, 'state' | 'openTerminal'>,
  setup: (onStep: (step: SetupStep) => void) => Promise<void>,
): void {
  const handle = (channel: string, run: (event: IpcMainInvokeEvent) => unknown) =>
    ipc.handle(channel, async (event) => {
      if (!trusted(event)) throw new Error('Invalid sender');
      return run(event);
    });
  handle('lykeion:wsl:state', () => distro.state());
  handle('lykeion:wsl:open-terminal', () => distro.openTerminal());
  // A failure is returned, not thrown: IPC keeps only an error's message and
  // prefixes it, and the screen also needs the state.
  handle('lykeion:wsl:setup', async ({ sender }): Promise<WslSetupFailure | null> => {
    try {
      await setup((step) => {
        if (!sender.isDestroyed()) sender.send('lykeion:wsl:setup-step', step);
      });
      return null;
    } catch (error) {
      const state = error instanceof WslSetupError ? error.state : undefined;
      return { message: (error as Error).message, ...(state ? { state } : {}) };
    }
  });
}
