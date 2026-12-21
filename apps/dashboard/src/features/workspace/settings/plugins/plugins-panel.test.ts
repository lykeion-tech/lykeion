import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { all, createTreeApp, node, textOf } from '../../../../../../../tests/daemon-tree';
import PluginsPanel from './PluginsPanel.vue';
import { workspaceId } from '../../../../api/session';

const call = vi.fn();
vi.mock('../../../../api/client', () => ({
  api: (...a: unknown[]) => call(...a),
  ApiError: Error,
}));

let role = 'owner';
let googleConfigured = true;
let failing = false;
async function settle() {
  for (let i = 0; i < 6; i++) {
    await nextTick();
    await new Promise((r) => setTimeout(r, 0));
  }
}
const apps: Array<() => void> = [];
beforeEach(() => {
  vi.stubGlobal('document', {
    activeElement: null,
    addEventListener() {},
    removeEventListener() {},
  });
  role = 'owner';
  googleConfigured = true;
  failing = false;
  call.mockReset().mockImplementation(async (method: string, path: string) => {
    if (method === 'GET' && path === '/api/workspaces') return [{ id: 'w', role }];
    if (method === 'GET' && path === '/api/plugins') {
      if (failing) throw new Error('offline');
      return {
        google_configured: googleConfigured,
        plugins: [
          { slug: 'notion', status: 'connected', revision: 3 },
          { slug: 'linear', status: 'needs_reconnect', revision: 1 },
          { slug: 'overleaf', status: 'connected' },
        ],
      };
    }
    return undefined;
  });
});
afterEach(() => {
  apps.splice(0).forEach((unmount) => unmount());
  workspaceId.value = '';
  vi.unstubAllGlobals();
});
async function mount(path = '/settings/plugins') {
  workspaceId.value = 'w';
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:path(.*)*', component: { render: () => null } }],
  });
  await router.push(path);
  const root = node('root');
  const app = createTreeApp({ render: () => h(PluginsPanel) });
  app.use(VueQueryPlugin, { queryClient: client });
  app.use(router);
  app.mount(root);
  apps.push(() => app.unmount());
  await settle();
  return { root, router };
}
const rows = (root: ReturnType<typeof node>) =>
  all(root).filter((n) => n.props.class === 'app-row');
const row = (root: ReturnType<typeof node>, slug: string) =>
  rows(root).find((n) => n.props['data-app'] === slug)!;

it('lists the 13 research apps and neither Slack nor GitHub', async () => {
  const { root } = await mount();
  const slugs = rows(root).map((n) => n.props['data-app']);
  expect(slugs).toHaveLength(13);
  expect(slugs).not.toContain('slack');
  expect(slugs).not.toContain('github');
  expect(slugs[0]).toBe('notion');
});
it('puts the toolbar straight under the page heading, with no paragraph or badge', async () => {
  const { root } = await mount();
  const section = all(root).find((n) => n.props.class === 'plugins')!;
  expect(section.children[0].props.class).toBe('toolbar');
  expect(all(section).some((n) => n.tag === 'p')).toBe(false);
  expect(all(section).some((n) => String(n.props.class ?? '').includes('badge'))).toBe(false);
});
it('shows each status in text and the right button for an owner', async () => {
  const { root } = await mount();
  expect(textOf(row(root, 'notion'))).toContain('Connected');
  expect(textOf(row(root, 'notion'))).toContain('Manage');
  expect(textOf(row(root, 'linear'))).toContain('Reconnect needed');
  expect(textOf(row(root, 'zotero'))).toContain('Not connected');
  expect(textOf(row(root, 'zotero'))).toContain('Connect');
  // Overleaf is set up in the user's own CLI, so the server's state never makes it "Connected".
  expect(textOf(row(root, 'overleaf'))).toContain('Not connected');
  expect(textOf(row(root, 'overleaf'))).toContain('Set up');
});
it('offers only View to a member', async () => {
  role = 'member';
  const { root } = await mount();
  expect(textOf(row(root, 'notion'))).toContain('View');
  expect(textOf(row(root, 'notion'))).not.toContain('Manage');
});
it('links each row to its page', async () => {
  const { root } = await mount();
  const link = all(row(root, 'google-drive')).find((n) => n.props.class === 'name')!;
  expect(link.props.href).toBe('/settings/connections/plugins/google-drive');
});
it('filters by the address and says so when nothing matches', async () => {
  const { root, router } = await mount('/settings/plugins?q=notion');
  expect(rows(root).map((n) => n.props['data-app'])).toEqual(['notion']);
  await router.push('/settings/plugins?q=zzzz');
  await settle();
  expect(rows(root)).toHaveLength(0);
  expect(textOf(root)).toContain('No apps match “zzzz”.');
});
it('stores the category in the address', async () => {
  const { root, router } = await mount();
  const pill = all(root).find((n) => n.tag === 'button' && textOf(n) === 'Storage')!;
  (pill.props.onClick as () => void)();
  await settle();
  expect(router.currentRoute.value.query.category).toBe('storage');
  expect(rows(root).length).toBeGreaterThan(0);
  expect(rows(root).length).toBeLessThan(13);
});
it('shows Retry when the list cannot load', async () => {
  failing = true;
  const { root } = await mount();
  expect(textOf(root)).toContain('Could not load plugins.');
  expect(all(root).some((n) => n.tag === 'button' && textOf(n) === 'Retry')).toBe(true);
});

it('marks Google apps as Not configured with a disabled Connect button when Google sign-in is unconfigured', async () => {
  googleConfigured = false;
  const { root } = await mount();
  for (const slug of ['google-drive', 'google-docs', 'google-calendar']) {
    const r = row(root, slug);
    expect(textOf(r)).toContain('Not configured');
    const btn = all(r).find((n) => n.tag === 'button')!;
    expect(btn.props.disabled).toBe(true);
  }
  const zoteroBtn = all(row(root, 'zotero')).find(
    (n) => n.tag === 'a' && n.props.class === 'button',
  );
  expect(zoteroBtn).toBeDefined();
});
