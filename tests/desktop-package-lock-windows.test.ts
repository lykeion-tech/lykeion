import { describe, expect, it } from 'vitest';
import { existsSync, mkdtempSync, rmSync, statSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { once } from 'node:events';
import path from 'node:path';
import { execFileSync, spawn } from 'node:child_process';

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

// Runs on the Windows CI runner: the helper's Job Object must take the build down with it.
describe.runIf(process.platform === 'win32')('Windows packaging lock helper', () => {
  it('kills the build and its children when the helper is killed, then frees the lock', async () => {
    const temp = mkdtempSync(path.join(tmpdir(), 'desktop-lock-windows-'));
    try {
      const helper = path.join(temp, 'lock.exe');
      execFileSync('go', ['build', '-o', helper, 'scripts/desktop-package-lock-windows.go']);
      const lock = path.join(temp, 'lock');
      const heartbeat = path.join(temp, 'heartbeat');
      // The build starts a child of its own, like electron-builder starting makensis.
      const build = `
        const { spawn } = require('node:child_process');
        spawn(process.execPath, ['-e', "setInterval(() => require('node:fs').appendFileSync(process.argv[1], '.'), 50)", process.argv[1]], { stdio: 'ignore' });
        setInterval(() => {}, 1000);
      `;
      const first = spawn(helper, [lock, process.execPath, '-e', build, heartbeat]);
      await expect.poll(() => existsSync(heartbeat) && statSync(heartbeat).size > 0, { timeout: 15000 }).toBe(true);
      first.kill();
      await once(first, 'exit');
      await sleep(1000);
      const size = statSync(heartbeat).size;
      await sleep(1000);
      expect(statSync(heartbeat).size).toBe(size);

      const second = spawn(helper, [lock, process.execPath, '-e', 'process.exit(0)']);
      const [code] = await Promise.race([
        once(second, 'exit'),
        sleep(15000).then(() => ['timed out']),
      ]);
      expect(code).toBe(0);
    } finally {
      rmSync(temp, { recursive: true, force: true });
    }
  }, 60000);
});
