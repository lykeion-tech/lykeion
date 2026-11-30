import { afterEach, expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import SourceStudyLink from './cowrite/SourceStudyLink.vue';
import { workspaceId } from '../../api/session';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';

const cleanups: (() => void)[] = [];
afterEach(() => {
  cleanups.splice(0).forEach((f) => f());
  vi.unstubAllGlobals();
});
async function mount(sourceCardId: string | null | undefined, status: number) {
  vi.stubGlobal('window', { addEventListener() {}, removeEventListener() {} });
  workspaceId.value = 'lab';
  vi.stubGlobal(
    'fetch',
    vi.fn(
      async () =>
        new Response(JSON.stringify(status === 200 ? { id: 's1', number: 42 } : { error: 'x' }), {
          status,
        }),
    ),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:pathMatch(.*)*', component: { render: () => null } }],
  });
  await router.push('/');
  const app = createTreeApp({ render: () => h(SourceStudyLink, { sourceCardId }) });
  app.use(VueQueryPlugin, { queryClient: client });
  app.use(router);
  const root = node('root');
  app.mount(root);
  cleanups.push(() => {
    app.unmount();
    client.clear();
  });
  for (let i = 0; i < 8; i++) await new Promise((r) => setTimeout(r, 0));
  await nextTick();
  return root;
}

it('links a paper project to the study it came from', async () => {
  const root = await mount('s1', 200);
  expect(textOf(root)).toContain('From study #42');
  const link = all(root).find((n) => n.tag === 'a')!;
  expect(link.props.href).toBe('/decisions/report/s1');
});
it('shows nothing without a source study or when the study cannot be read', async () => {
  expect(textOf(await mount(null, 200))).not.toContain('From study');
  expect(textOf(await mount('s1', 404))).not.toContain('From study');
});
