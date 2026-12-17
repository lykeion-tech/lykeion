import { afterEach, expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import UpdatesView from './UpdatesView.vue';

vi.mock('./ReleaseHighlights.vue', () => ({ default: { render: () => h('div') } }));

const apps: Array<() => void> = [];
afterEach(() => {
  apps.splice(0).forEach((unmount) => unmount());
  vi.unstubAllGlobals();
});
type Check =
  { state: 'current' | 'unavailable' | 'error' } | { state: 'downloaded'; version: string };
function mount(updates: { check(): Promise<Check>; install?(): Promise<boolean> }) {
  vi.stubGlobal('window', { lykeionDesktop: { platform: 'darwin', updates } });
  const root = node('root');
  const app = createTreeApp({ render: () => h(UpdatesView) });
  app.mount(root);
  apps.push(() => app.unmount());
  const button = () =>
    all(root).find((n) => n.tag === 'button' && /Check now|Restart and update/.test(textOf(n)))!;
  const click = async () => {
    (button().props.onClick as () => void)();
    await new Promise((r) => setTimeout(r, 0));
    await nextTick();
  };
  return { root, button, click };
}

it('checks first, then restarts into the downloaded version on the next click', async () => {
  const install = vi.fn(() => new Promise<boolean>(() => {}));
  const t = mount({ check: async () => ({ state: 'downloaded', version: '0.2.9' }), install });
  expect(textOf(t.button())).toContain('Check now');
  await t.click();
  expect(install).not.toHaveBeenCalled();
  expect(textOf(t.button())).toContain('Restart and update');
  expect(textOf(t.root)).toContain('Version 0.2.9 is ready. Restart Lykeion to install it.');
  await t.click();
  expect(install).toHaveBeenCalledOnce();
  expect(textOf(t.root)).toContain('Restarting to install version 0.2.9…');
  expect(t.button().props.disabled).toBe(true);
});

it('falls back to installing on quit when the restart is refused', async () => {
  const install = vi.fn(async () => false);
  const t = mount({ check: async () => ({ state: 'downloaded', version: '0.2.9' }), install });
  await t.click();
  await t.click();
  expect(install).toHaveBeenCalledOnce();
  expect(textOf(t.root)).toContain(
    'Lykeion could not restart. Version 0.2.9 installs when you quit Lykeion.',
  );
  expect(textOf(t.button())).toContain('Check now');
  expect(t.button().props.disabled).toBe(false);
});

it('keeps checking only on a desktop build that cannot restart into an update', async () => {
  const check = vi.fn(async (): Promise<Check> => ({ state: 'downloaded', version: '0.2.9' }));
  const t = mount({ check });
  await t.click();
  expect(textOf(t.root)).toContain('Version 0.2.9 is ready. It installs when you quit Lykeion.');
  expect(textOf(t.button())).toContain('Check now');
  await t.click();
  expect(check).toHaveBeenCalledTimes(2);
});

it('stays on Check now when no update was found', async () => {
  const install = vi.fn(async () => true);
  const t = mount({ check: async () => ({ state: 'current' }), install });
  await t.click();
  expect(textOf(t.root)).toContain('Lykeion is up to date.');
  expect(textOf(t.button())).toContain('Check now');
  await t.click();
  expect(install).not.toHaveBeenCalled();
});
