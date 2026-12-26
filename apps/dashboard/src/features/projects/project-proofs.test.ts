import { afterEach, expect, it, vi } from 'vitest';
import { h, nextTick, ref, ssrContextKey } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import ProjectDetail from './ProjectDetail.vue';

vi.mock('../studies/StudyBoard.vue', () => ({ default: { render: () => h('board') } }));
vi.mock('./ProjectCoresearch.vue', () => ({ default: { render: () => h('chats') } }));
vi.mock('../proofs/NewProof.vue', () => ({
  default: {
    props: ['projectId'],
    render: (c: { $props: object }) => h('new-proof', { ...c.$props }),
  },
}));

const proof = (id: string, status: string) => ({
  ...{ id, number: 4, title: `Theorem ${id}`, status, waiting: '', owner_id: 'ana' },
  ...{ owner_name: 'Ana', assignee: null, steps: { done: 0, total: 0 }, may_approve: true },
});
const cleanup: (() => void)[] = [];
afterEach(() => {
  cleanup.splice(0).forEach((fn) => fn());
  workspaceId.value = '';
  vi.unstubAllGlobals();
});

async function mount(proofs: () => Response) {
  const asked: string[] = [];
  vi.stubGlobal('Document', class {});
  vi.stubGlobal('ShadowRoot', class {});
  vi.stubGlobal('document', { activeElement: null });
  vi.stubGlobal('window', { innerWidth: 1500, addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal('fetch', async (path: string) => {
    asked.push(path);
    return path.startsWith('/api/proofs') ? proofs() : Response.json([]);
  });
  workspaceId.value = 'w';
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  client.setQueryData(keys.me, { id: 'ana' });
  const project = ref({
    ...{ id: 'r', name: 'Number theory', description: '', status: 'planned', priority: 'none' },
    ...{ lead_type: null, lead_id: null, studies: [{ id: 'c', board_column: 'done' }] },
  });
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:p(.*)*', component: { render: () => null } }],
  });
  const app = createTreeApp({
    render: () => h(ProjectDetail, { project: project.value as never }),
  });
  app.use(VueQueryPlugin, { queryClient: client });
  app.use(router);
  app.provide(ssrContextKey, {});
  const root = node('root');
  app.mount(root);
  cleanup.push(() => {
    app.unmount();
    client.clear();
  });
  await vi.waitFor(() => expect(client.isFetching()).toBe(0));
  await nextTick();
  const tab = (name: string) => all(root).find((n) => n.props['data-project-tab'] === name);
  return {
    ...{ root, asked, project, tab, text: () => textOf(root).replace(/\s+/g, ' ') },
    show: async (name: string) => {
      (tab(name)!.props.onClick as () => void)();
      await nextTick();
    },
  };
}

it('lists the project’s proofs with their status, apart from its studies', async () => {
  const t = await mount(() => Response.json([proof('a', 'proved'), proof('b', 'approval')]));
  expect(t.asked).toContain('/api/proofs?research_id=r');
  expect(t.asked).not.toContain('/api/proofs');
  expect(t.text()).toContain('1/1');
  expect(t.text()).not.toContain('Theorem a');
  await t.show('Proofs');
  expect(t.tab('Proofs')!.props['aria-selected']).toBe(true);
  expect(all(t.root).some((n) => n.tag === 'board')).toBe(false);
  expect(t.text()).toContain('Theorem a');
  expect(t.text()).toContain('Needs your approval');
  expect(all(t.root).flatMap((n) => (n.tag === 'a' ? [n.props.href] : []))).toContain('/proofs/a');
  t.project.value = { ...t.project.value, id: 'r2' };
  await nextTick();
  expect(t.tab('Studies')!.props['aria-selected']).toBe(true);
});

it('starts a proof in the project when it has none', async () => {
  const t = await mount(() => Response.json([]));
  await t.show('Proofs');
  expect(t.text()).toContain('Prove a theorem and have Lean check it.');
  const start = all(t.root).find((n) => n.tag === 'button' && /New proof/.test(textOf(n)))!;
  (start.props.onClick as () => void)();
  await nextTick();
  expect(all(t.root).find((n) => n.tag === 'new-proof')!.props.projectId).toBe('r');
});

it('shows no Proofs with a server that has none, but does when loading them failed', async () => {
  const old = await mount(() => Response.json({ error: 'not found' }, { status: 404 }));
  expect(old.tab('Proofs')).toBeUndefined();
  expect(old.tab('Coresearches')).toBeDefined();
  const down = await mount(() => Response.json({ error: 'database unavailable' }, { status: 503 }));
  await down.show('Proofs');
  expect(down.tab('Proofs')).toBeDefined();
  await vi.waitFor(() => expect(down.text()).toContain('database unavailable'));
});

it('moves through the views with the arrows, both ways', async () => {
  const t = await mount(() => Response.json([]));
  const list = all(t.root).find((n) => n.props.role === 'tablist')!;
  const seen: unknown[] = [];
  for (const key of ['ArrowRight', 'ArrowRight', 'ArrowRight', 'ArrowLeft']) {
    (list.props.onKeydown as (e: unknown) => void)({
      ...{ key, preventDefault() {}, currentTarget: { querySelector: () => null } },
    });
    await nextTick();
    seen.push(
      all(t.root).find((n) => n.props['aria-selected'] === true)!.props['data-project-tab'],
    );
  }
  expect(seen).toEqual(['Coresearches', 'Proofs', 'Studies', 'Proofs']);
});
