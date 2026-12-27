import { afterEach, describe, expect, it, vi } from 'vitest';
import { defineComponent, h, nextTick, ssrContextKey } from 'vue';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import type { ProofDetail } from '../../api/types';
import ProofActivity from './ProofActivity.vue';
import AgentRunCard from '../runs/AgentRunCard.vue';

const run = (status: string) => ({
  id: 'r1',
  status,
  attempt: 1,
  latest_text: 'x',
  kind: 'role',
  role: 'leader',
  board_column: 'grounding',
  round: 1,
  created_at: '2026-12-25T10:00:00Z',
  started_at: '2026-12-25T10:00:00Z',
});
const proof = (status: string) =>
  ({
    id: 'p1',
    number: 4,
    title: 'Infinitely many primes',
    status,
    waiting: '',
    owner_id: 'ana',
    owner_name: 'Ana',
    assignee: null,
    research_id: null,
    steps: [],
    updated_at: '2026-12-25T10:00:00Z',
    may_approve: true,
    stage: status === 'stopped' ? 'done' : 'grounding',
  }) as unknown as ProofDetail;

const cleanup: (() => void)[] = [];
afterEach(() => {
  cleanup.splice(0).forEach((fn) => fn());
  workspaceId.value = '';
  vi.unstubAllGlobals();
});

async function mount(component: object, props: object, status: string) {
  vi.stubGlobal('window', { addEventListener() {}, removeEventListener() {}, innerWidth: 1500 });
  vi.stubGlobal('Document', class {});
  vi.stubGlobal('ShadowRoot', class {});
  vi.stubGlobal('fetch', async (path: string) => {
    if (path === '/api/cards/p1/runs')
      return Response.json([
        status === 'preparing'
          ? { ...run('dispatched'), started_at: null, dispatched_at: '2026-12-25T10:00:00Z' }
          : run(status === 'stopped' ? 'cancelled' : 'running'),
      ]);
    if (path.startsWith('/api/proofs/p1/runs')) return Response.json({ items: [] });
    if (path === '/api/cards/p1') return Response.json({ id: 'p1', kind: 'proof' });
    return Response.json([]);
  });
  workspaceId.value = 'w';
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  client.setQueryData(keys.me, { id: 'ana' });
  const app = createTreeApp({ render: () => h(component as never, props) });
  app.use(VueQueryPlugin, { queryClient: client });
  app.component(
    'RouterLink',
    defineComponent({
      props: { to: { type: String, required: true } },
      setup:
        (_, { slots }) =>
        () =>
          h('a', slots.default?.()),
    }),
  );
  app.provide(ssrContextKey, {});
  const root = node('root');
  app.mount(root);
  cleanup.push(() => {
    app.unmount();
    client.clear();
  });
  await nextTick();
  const composers = () =>
    all(root).filter((n) => n.tag === 'textarea' && n.props.placeholder === 'Leave a comment…');
  return { root, composers, text: () => textOf(root) };
}

describe('the comment boxes in a proof’s Activity', () => {
  it('offers one comment box while the proof runs', async () => {
    const t = await mount(ProofActivity, { proof: proof('background') }, 'background');
    await vi.waitFor(() => expect(t.text()).toContain('Background'));
    await vi.waitFor(() => expect(t.composers().length).toBeGreaterThan(0));
    expect(t.composers()).toHaveLength(1);
    expect(t.composers()[0]!.props['aria-label']).toBe('Comment');
  });

  it.each(['stopped', 'not_settled'])('offers none once the proof is %s', async (status) => {
    const t = await mount(ProofActivity, { proof: proof(status) }, 'stopped');
    await vi.waitFor(() => expect(t.text()).toContain('Background'));
    await new Promise((r) => setTimeout(r, 50));
    expect(t.composers()).toHaveLength(0);
  });
});

describe('the spinner in a proof’s Activity', () => {
  it.each(['preparing', 'background'])('turns while an agent works (%s)', async (status) => {
    const t = await mount(ProofActivity, { proof: proof('background') }, status);
    await vi.waitFor(() => expect(t.text()).toContain('Working…'));
    expect(all(t.root).filter((n) => n.props.class === 'run-status-spinner')).toHaveLength(1);
  });
});

describe('a run card outside a proof', () => {
  it('keeps its reply box', async () => {
    const t = await mount(
      AgentRunCard,
      { run: run('running'), study: 'Study', position: 1, studyId: 'p1' },
      'background',
    );
    await vi.waitFor(() => expect(t.composers()).toHaveLength(1));
    expect(t.composers()[0]!.props['aria-label']).toMatch(/^Reply to /);
  });
});
