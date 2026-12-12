import { afterEach, expect, it, vi } from 'vitest';
import { h, nextTick, ref, ssrContextKey } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import SettingsView from './SettingsView.vue';
import { workspaceId } from '../../api/session';
import { keys } from '../../api/keys';

vi.mock('./settings/plugins/PluginsPanel.vue', () => ({
  default: { render: () => h('div', 'Plugins list') },
}));
vi.mock('./settings/plugins/PluginDetailSettings.vue', () => ({
  default: {
    props: ['slug'],
    setup: (props: { slug: string }) => () => h('div', 'Plugin page ' + props.slug),
  },
}));
const apps: Array<() => void> = [];
afterEach(() => {
  apps.splice(0).forEach((unmount) => unmount());
  workspaceId.value = '';
  vi.unstubAllGlobals();
});
async function mount(section: string, pluginSlug?: string) {
  vi.stubGlobal('document', { addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal('Document', class {});
  vi.stubGlobal('ShadowRoot', class {});
  vi.stubGlobal('window', { innerWidth: 1000, addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => Response.json([])),
  );
  workspaceId.value = 'w';
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  client.setQueryData(keys.me, { id: 'u', name: 'Researcher', email: 'r@example.test' });
  client.setQueryData(keys.workspace('w'), { id: 'w', name: 'Lab', description: '' });
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:path(.*)*', component: { render: () => null } }],
  });
  await router.push('/settings');
  const props = ref({ section, pluginSlug });
  const app = createTreeApp({ render: () => h(SettingsView, props.value) });
  app.use(VueQueryPlugin, { queryClient: client });
  app.use(router);
  app.provide(ssrContextKey, {});
  const root = node('root');
  app.mount(root);
  await nextTick();
  apps.push(() => {
    app.unmount();
    client.clear();
  });
  return { root, router };
}
const heading = (root: ReturnType<typeof node>) =>
  all(root).find((n) => n.props.class === 'settings-heading');

it('lists Plugins first under Connections, then Communication and Code', async () => {
  const { root } = await mount('plugins');
  const nav = all(root).find((n) => n.tag === 'nav' && n.props['aria-label'] === 'Settings')!;
  const connections = all(nav)
    .filter((n) => n.tag === 'section')
    .find((g) => all(g).some((n) => n.tag === 'strong' && textOf(n) === 'Connections'))!;
  expect(
    all(connections)
      .filter((n) => n.tag === 'button')
      .map(textOf),
  ).toEqual(['Plugins', 'Communication', 'Code']);
});
it('opens the Plugins list with a bare heading: no paragraph, no badge', async () => {
  const { root } = await mount('plugins');
  const head = heading(root)!;
  expect(
    all(head)
      .filter((n) => n.tag === 'h2')
      .map(textOf),
  ).toEqual(['Plugins']);
  expect(all(head).some((n) => n.tag === 'p')).toBe(false);
  expect(all(root).some((n) => n.props.class === 'scope-badge')).toBe(false);
  expect(textOf(root)).toContain('Plugins list');
  const active = all(root).find((n) => n.tag === 'button' && n.props['aria-current'] === 'page')!;
  expect(textOf(active)).toContain('Plugins');
});
it('hands the slug to the plugin page and drops the page heading', async () => {
  const { root } = await mount('plugins', 'notion');
  expect(heading(root)).toBeUndefined();
  expect(textOf(root)).toContain('Plugin page notion');
  expect(textOf(root)).not.toContain('Plugins list');
  const active = all(root).find((n) => n.tag === 'button' && n.props['aria-current'] === 'page')!;
  expect(textOf(active)).toContain('Plugins');
});
it('keeps the Communication badge', async () => {
  vi.doUnmock('./settings/CommunicationPanel.vue');
  const { root } = await mount('code');
  expect(all(root).some((n) => n.props.class === 'scope-badge')).toBe(true);
});
