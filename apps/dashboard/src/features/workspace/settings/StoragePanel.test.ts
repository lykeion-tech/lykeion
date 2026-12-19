import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { renderToString } from '@vue/server-renderer';
import { afterEach, expect, it, vi } from 'vitest';
import { createSSRApp } from 'vue';
import { keys } from '../../../api/keys';
import { workspaceId } from '../../../api/session';
import type { StorageMachine, StorageReport } from '../../../api/types';
import { all, createTreeApp, node, textOf } from '../../../../../../tests/daemon-tree';
import StoragePanel from './StoragePanel.vue';

afterEach(() => {
  workspaceId.value = '';
  vi.unstubAllGlobals();
});

it.each([
  ['web', undefined, 'Open the Lykeion desktop app on this machine to check local storage.'],
  ['desktop', {}, 'This machine has not reported storage yet.'],
])('explains missing storage on %s and shows reported storage', async (_name, bridge, notice) => {
  vi.stubGlobal('window', { lykeionDesktop: bridge });
  workspaceId.value = 'workspace';
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  const time = '2026-11-22T08:00:00Z';
  const machine: StorageMachine = {
    daemon_id: 'pending',
    name: 'Machine without a report',
    online: true,
    last_seen_at: time,
    snapshot: null,
  };
  client.setQueryData(keys.me, { id: 'owner' });
  client.setQueryData<StorageReport>([...keys.storage('workspace'), 'owner'], {
    machines: [
      machine,
      {
        ...machine,
        daemon_id: 'reported',
        name: 'Machine with a report',
        snapshot: {
          measured_at: time,
          received_at: time,
          categories: [{ key: 'state', path: '/state', bytes: 0, complete: true }],
          filesystems: [],
        },
      },
    ],
  });
  const app = createSSRApp(StoragePanel);
  app.use(VueQueryPlugin, { queryClient: client });
  const html = await renderToString(app);
  client.clear();
  expect(html).toContain(notice);
  expect(html).toContain('Total measured');
});

const GiB = 1024 ** 3;
async function renderReport(report: StorageReport) {
  vi.stubGlobal('window', {});
  workspaceId.value = 'workspace';
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(keys.me, { id: 'owner' });
  client.setQueryData<StorageReport>([...keys.storage('workspace'), 'owner'], report);
  const app = createSSRApp(StoragePanel);
  app.use(VueQueryPlugin, { queryClient: client });
  const html = await renderToString(app);
  client.clear();
  return html;
}
const reported = (
  overrides: Partial<NonNullable<StorageMachine['snapshot']>> = {},
): StorageMachine => ({
  daemon_id: 'mac',
  name: 'Mac.lan',
  online: true,
  last_seen_at: '2026-12-18T08:00:00Z',
  low_space: true,
  snapshot: {
    measured_at: '2026-12-18T08:00:00Z',
    received_at: '2026-12-18T08:00:00Z',
    categories: [
      { key: 'workspaces', path: '/work', bytes: 14 * GiB, complete: true, filesystem_id: '1' },
      { key: 'environments', path: '/env', bytes: 0, complete: true, filesystem_id: '1' },
      { key: 'state', path: '/state', bytes: 0, complete: true, filesystem_id: '1' },
    ],
    filesystems: [
      {
        id: '1',
        available_bytes: 14 * GiB,
        total_bytes: 494 * GiB,
        paths: ['/Users'],
        low_space: true,
      },
    ],
    items: [
      {
        key: 'workspaces/scope-a',
        kind: 'study',
        path: '/work/scope-a',
        bytes: 12.4 * GiB,
        complete: true,
        filesystem_id: '1',
        in_use: false,
        label: 'How does sleep affect memory consolidation?',
      },
      {
        key: 'workspaces/.caches',
        kind: 'cache',
        path: '/work/.caches',
        bytes: 1.5 * GiB,
        complete: true,
        filesystem_id: '1',
        in_use: true,
        label: 'Download cache',
      },
    ],
    ...overrides,
  },
});

it('draws a treemap with a detail panel, a low-space banner and Copy path on the web', async () => {
  const html = await renderReport({ machines: [reported()] });
  expect(html).toContain('aria-label="How does sleep affect memory consolidation?, 12.4 GiB"');
  expect(html).toContain('Agents reopen this folder when the study runs again.');
  expect(html).toContain(
    'Only 14 GiB (3%) free on /Users. Agent runs may fail when the disk is full.',
  );
  expect(html).toContain('role="alert"');
  expect(html).toContain('14 GiB free of 494 GiB');
  expect(html).toContain('Copy path');
  expect(html).not.toContain('Reveal in Finder');
  expect(html).toContain('/work/scope-a');
});

it('marks an item a running agent holds', async () => {
  const machine = reported();
  machine.snapshot!.items = [machine.snapshot!.items![1]];
  const html = await renderReport({ machines: [machine] });
  expect(html).toContain('In use by a running agent');
  expect(html).toContain('Safe to delete: recreated when needed.');
});

it('keeps the category view for daemons that send no items', async () => {
  const html = await renderReport({ machines: [reported({ items: undefined })] });
  expect(html).toContain('Total measured');
  expect(html).not.toContain('class="treemap"');
});

it('shows no treemap and no NaN when every item is empty', async () => {
  const machine = reported();
  machine.low_space = false;
  machine.snapshot!.filesystems[0].low_space = false;
  machine.snapshot!.items = machine.snapshot!.items!.map((it) => ({ ...it, bytes: 0 }));
  const html = await renderReport({ machines: [machine] });
  expect(html).not.toContain('NaN');
  expect(html).not.toContain('class="treemap"');
  expect(html).not.toContain('role="alert"');
});

it('shows no measurement time, in either view', async () => {
  for (const machine of [
    reported(),
    reported({ items: undefined }),
    { ...reported(), online: false },
  ]) {
    const html = await renderReport({ machines: [machine] });
    expect(html).not.toContain('Measured 12');
    expect(html).not.toContain('Last known measurement');
  }
});

it('draws a sliver of a tile with no text that would spill out of it', async () => {
  const machine = reported();
  machine.snapshot!.items!.push({
    key: 'state',
    kind: 'state',
    path: '/state',
    bytes: 86,
    complete: true,
    filesystem_id: '1',
    in_use: false,
    label: 'Daemon state',
  });
  const html = await renderReport({ machines: [machine] });
  const tile = [...html.matchAll(/<button([^>]*)>(.*?)<\/button>/gs)].find((m) =>
    m[1]!.includes('aria-label="Daemon state, 86 B"'),
  );
  expect(tile?.[1]).toMatch(/class="[^"]*\btiny\b/);
  expect(tile?.[2]).not.toContain('86 B');
});

it.each([
  ['win32', 'Show in Explorer'],
  ['darwin', 'Reveal in Finder'],
])('names the file manager on %s', async (platform, label) => {
  const revealPath = vi.fn(async () => true);
  vi.stubGlobal('window', {
    lykeionDesktop: {
      platform,
      revealPath,
      daemon: { getSnapshot: async () => ({ daemonID: 'mac' }) },
    },
  });
  workspaceId.value = 'workspace';
  const client = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
  client.setQueryData(keys.me, { id: 'owner' });
  client.setQueryData<StorageReport>([...keys.storage('workspace'), 'owner'], {
    machines: [reported()],
  });
  const root = node('root');
  const app = createTreeApp(StoragePanel);
  app.use(VueQueryPlugin, { queryClient: client });
  app.mount(root);
  const reveal = () => all(root).find((n) => n.tag === 'button' && textOf(n).trim() === label);
  await vi.waitFor(() => expect(reveal()).toBeTruthy());
  (reveal()!.props.onClick as () => void)();
  expect(revealPath).toHaveBeenCalledWith('/work/scope-a');
  app.unmount();
  client.clear();
});
