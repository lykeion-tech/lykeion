import { afterEach, describe, expect, it, vi } from 'vitest';
import { h, nextTick, ssrContextKey } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import NewProof from './NewProof.vue';
import { useProofs } from '../../api/queries';

// Stands in for the list, without its teleported header button.
const List = {
  props: { projectId: String },
  setup(props: { projectId?: string }) {
    const proofs = useProofs(() => props.projectId);
    return () => h('list', (proofs.data.value ?? []).map((p) => p.title).join('|'));
  },
};

vi.mock('../coresearch/Aristotle.vue', () => ({ default: { render: () => null } }));

const row = (id: string, title: string, extra = {}) => ({
  id,
  number: 1,
  title,
  status: 'background',
  waiting: '',
  owner_id: 'ana',
  owner_name: 'Ana',
  assignee: { type: 'team', id: 't', name: 'Proof Team' },
  research_id: null,
  steps: { done: 0, total: 0 },
  updated_at: '2026-12-26T10:00:00Z',
  may_approve: true,
  ...extra,
});

const cleanup: (() => void)[] = [];
afterEach(() => {
  cleanup.splice(0).forEach((fn) => fn());
  workspaceId.value = '';
  vi.unstubAllGlobals();
});

async function mount(listed: () => unknown[], projectId?: string) {
  vi.stubGlobal('Document', class {});
  vi.stubGlobal('ShadowRoot', class {});
  vi.stubGlobal('window', { innerWidth: 1512, addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal('document', { addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal('localStorage', { getItem: () => null, setItem() {} });
  const reads: string[] = [];
  vi.stubGlobal('fetch', async (path: string, init: RequestInit = {}) => {
    const method = init.method ?? 'GET';
    if (method === 'POST' && path === '/api/proofs')
      return Response.json(
        {
          ...row('p9', 'Every even number above 2 is a sum of primes'),
          steps: [],
          stage: 'grounding',
        },
        { status: 201 },
      );
    if (path.startsWith('/api/proofs/versions'))
      return Response.json([
        {
          lean_version: 'leanprover/lean4:v4.37.1',
          mathlib_revision: 'v4.37.1',
          mathlib_commit: 'a'.repeat(40),
          default: true,
          ready: true,
        },
      ]);
    if (path.startsWith('/api/proofs')) {
      reads.push(path);
      return Response.json(listed());
    }
    if (path.startsWith('/api/teams'))
      return Response.json([
        { id: 't', name: 'Proof Team', stage: 'proof', source: 'shipped', added: false },
      ]);
    return Response.json([]);
  });
  workspaceId.value = 'w';
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: 30_000 } },
  });
  client.setQueryData(keys.me, { id: 'ana' });
  client.setQueryData(keys.workspace('w'), { name: 'Lab' });
  client.setQueryData([...keys.proofs('w'), 'list', ''], listed());
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:p(.*)*', component: { render: () => null } }],
  });
  await router.push('/proofs');
  const app = createTreeApp({
    render: () => h('div', [h(List, { projectId }), h(NewProof, { projectId })]),
  });
  app.use(VueQueryPlugin, { queryClient: client });
  app.use(router);
  app.component('Teleport', {
    setup:
      (_: unknown, { slots }: { slots: { default?: () => unknown } }) =>
      () =>
        slots.default?.(),
  });
  app.provide(ssrContextKey, {});
  const root = node('root');
  app.mount(root);
  cleanup.push(() => {
    app.unmount();
    client.clear();
  });
  const text = () => textOf(root).replace(/\s+/g, ' ').trim();
  return { root, client, text, reads };
}

async function create(t: Awaited<ReturnType<typeof mount>>) {
  await vi.waitFor(() => expect(t.text()).toContain('Lean 4.37.1'));
  const area = all(t.root).find((n) => n.tag === 'textarea')!;
  (area.props['onUpdate:modelValue'] as (v: string) => void)('Goldbach');
  await nextTick();
  const create = () =>
    all(t.root).find((n) => n.tag === 'button' && /Create proof/.test(textOf(n)))!;
  await vi.waitFor(() => expect(create().props.disabled).toBe(false));
  const form = all(t.root).find((n) => n.tag === 'form')!;
  await (form.props.onSubmit as (e: unknown) => unknown)({ preventDefault() {} });
}

const listed = (t: Awaited<ReturnType<typeof mount>>) =>
  (t.client.getQueryData([...keys.proofs('w'), 'list', '']) as { id: string }[]).map((p) => p.id);

describe('the proof list after a proof is created', () => {
  it('shows the first proof even when the list read still answers empty', async () => {
    const t = await mount(() => []);
    await create(t);
    expect(listed(t)).toEqual(['p9']);
    expect(textOf(all(t.root).find((n) => n.tag === 'list')!)).toContain(
      'Every even number above 2',
    );
  });

  // The header button is teleported, which this renderer cannot update, so the
  // list is read from the cache the table renders.
  it('adds the new proof beside the ones already listed', async () => {
    const t = await mount(() => [row('p1', 'Infinitely many primes')]);
    await create(t);
    await vi.waitFor(() => expect(listed(t)).toEqual(['p9', 'p1']));
    expect(textOf(all(t.root).find((n) => n.tag === 'list')!)).toBe(
      'Every even number above 2 is a sum of primes|Infinitely many primes',
    );
  });

  it('does not list it twice once the list read includes it', async () => {
    let created = false;
    const t = await mount(() =>
      created
        ? [
            row('p9', 'Every even number above 2 is a sum of primes'),
            row('p1', 'Infinitely many primes'),
          ]
        : [row('p1', 'Infinitely many primes')],
    );
    created = true;
    await create(t);
    await vi.waitFor(() => expect(listed(t)).toContain('p9'));
    await new Promise((r) => setTimeout(r, 50));
    expect(listed(t)).toEqual(['p9', 'p1']);
  });

  it("leaves another project's list alone", async () => {
    const t = await mount(() => [row('p1', 'Infinitely many primes')]);
    const other = [...keys.proofs('w'), 'list', 'other'];
    t.client.setQueryData(other, [row('p2', 'Other project')]);
    await create(t);
    await vi.waitFor(() => expect(listed(t)).toEqual(['p9', 'p1']));
    expect((t.client.getQueryData(other) as { id: string }[]).map((p) => p.id)).toEqual(['p2']);
  });
});
