// A proof's page over a made-up server, for the tests of what it shows.
import { afterEach, expect, vi } from 'vitest';
import { h, nextTick, ref, ssrContextKey } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { keys } from '../apps/dashboard/src/api/keys';
import { workspaceId } from '../apps/dashboard/src/api/session';
import type { ProofDetail, ProofStep } from '../apps/dashboard/src/api/types';
import ProofPage from '../apps/dashboard/src/features/proofs/ProofPage.vue';
import { all, createTreeApp, node, textOf } from './daemon-tree';

export const statement = '/-- Primes go on. -/\ntheorem Statement : ∀ n, ∃ p > n, IsPrime p';
export const step = (key: string, extra: Partial<ProofStep> = {}): ProofStep => ({
  key,
  name: key,
  words: `Words of ${key}.`,
  lean: `theorem ${key}`,
  done: false,
  used: false,
  goals: [],
  ...extra,
});
export const check: ProofDetail['check'] = {
  key: 'check:1',
  at: '2026-12-25T10:00:00Z',
  accepted: true,
  statement,
  statement_sha256: 'h',
  entries: [
    { kind: 'open', name: '', words: '', lean: 'open Nat' },
    { kind: 'def', name: 'IsPrime', words: 'Prime means…', lean: 'def IsPrime' },
    { kind: 'def', name: 'Statement', words: 'Primes go on.', lean: statement },
  ],
  examples: [],
  close: [],
  messages: '',
  assumptions: '',
  assumptions_example: '',
};
export const approval: ProofDetail['approval'] = {
  statement,
  statement_sha256: 'h',
  check: 'check:1',
  approved_by: 'ana',
  approved_by_name: 'Ana',
  approved_at: '2026-12-25T11:00:00Z',
  lean_version: '',
  mathlib_commit: '',
};
const base: ProofDetail = {
  id: 'p1',
  number: 4,
  title: 'Infinitely many primes',
  status: 'background',
  waiting: '',
  owner_id: 'ana',
  owner_name: 'Ana',
  assignee: { type: 'team', id: 't', name: 'Proof Team' },
  research_id: null,
  steps: [],
  refused: null,
  updated_at: '2026-12-25T10:00:00Z',
  may_approve: true,
  stage: 'grounding',
  asked: 'Are there infinitely many primes?',
  asked_in: 'words',
  lean_version: 'leanprover/lean4:v4.37.1',
  mathlib_revision: 'v4.37.1',
  mathlib_commit: 'a'.repeat(40),
  source_card_id: null,
  check: null,
  approval: null,
  goals: [],
  recheck: null,
  solution_sha256: 's',
  open_decision: null,
  history: [],
};
export const agentRun = (status: string) => ({
  id: 'r1',
  status,
  attempt: 1,
  latest_text: 'x',
  kind: 'role',
  created_at: '2026-12-25T10:00:00Z',
});
export const proving: Partial<ProofDetail> = {
  status: 'proving',
  stage: 'experimentation',
  check,
  approval,
};
export const decision = (extra: object) =>
  ({ id: 'd1', kind: 'needs_decision', can_answer: true, proof_title: 'x', ...extra }) as never;

const cleanup: (() => void)[] = [];
afterEach(() => {
  cleanup.splice(0).forEach((fn) => fn());
  workspaceId.value = '';
  vi.unstubAllGlobals();
});

type Call = { method: string; path: string; body: unknown };
export async function mount(
  extra: Partial<ProofDetail> = {},
  { me = 'ana', replies = {} as Record<string, () => unknown> } = {},
) {
  const state = { proof: { ...base, ...extra } as ProofDetail };
  const calls: Call[] = [];
  vi.stubGlobal('Document', class {});
  vi.stubGlobal('ShadowRoot', class {});
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(private seen: (entries: { target: unknown }[]) => void) {}
      observe(target: object) {
        const attribute = (key: string, on: boolean) =>
          Object.assign(target, { props: { ...(target as Page['root']).props, [key]: on } });
        this.seen([
          {
            target: Object.assign(target, {
              scrollHeight: 900,
              clientHeight: 440,
              toggleAttribute: attribute,
            }),
          },
        ]);
      }
      unobserve() {}
      disconnect() {}
    },
  );
  vi.stubGlobal('document', { activeElement: null });
  vi.stubGlobal('window', { innerWidth: 1500, addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit = {}) => {
      const method = init.method ?? 'GET';
      if (method !== 'GET')
        calls.push({
          method,
          path,
          body:
            init.body instanceof FormData || !init.body ? init.body : JSON.parse(String(init.body)),
        });
      const reply = replies[`${method} ${path}`];
      if (reply) {
        const out = await reply();
        return out instanceof Response ? out : Response.json(out);
      }
      if (path === '/api/proofs/p1') return Response.json(state.proof);
      if (path === '/api/cards/p1/runs') return Response.json([agentRun('running')]);
      if (path.startsWith('/api/proofs/p1/runs')) return Response.json({ items: [] });
      return method === 'GET' ? Response.json([]) : Response.json({});
    }),
  );
  workspaceId.value = 'w';
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  client.setQueryData(keys.me, { id: me });
  client.setQueryData(keys.workspace('w'), { id: 'w', display_prefix: 'SMI' });
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:p(.*)*', component: { render: () => null } }],
  });
  await router.push('/proofs/p1');
  const id = ref('p1');
  const app = createTreeApp({ render: () => h(ProofPage, { id: id.value }) });
  app.use(VueQueryPlugin, { queryClient: client });
  app.use(router);
  app.provide(ssrContextKey, {});
  const root = node('root');
  app.mount(root);
  cleanup.push(() => {
    app.unmount();
    client.clear();
  });
  const text = () => textOf(root).replace(/\s+/g, ' ').trim();
  await vi.waitFor(() => expect(text()).toContain(state.proof.title));
  const button = (label: RegExp) =>
    all(root).find(
      (n) => n.tag === 'button' && label.test(String(n.props['aria-label'] ?? textOf(n)).trim()),
    );
  return {
    root,
    client,
    id,
    state,
    calls,
    text,
    button,
    click: async (label: RegExp) => {
      await (button(label)!.props.onClick as (e?: unknown) => unknown)({ currentTarget: null });
      await nextTick();
    },
    find: (tag: string) => all(root).filter((n) => n.tag === tag),
    links: () => all(root).flatMap((n) => (n.tag === 'a' ? [n.props.href] : [])),
  };
}
// The Decision that asks for the approval of check, or of what extra says.
export const asks = (extra: object = {}): Partial<ProofDetail> => ({
  status: 'approval',
  stage: 'hypotheses',
  check,
  open_decision: decision({
    cause: 'statement_approval',
    workspace_id: 'w',
    card_id: 'p1',
    text: 'Long text',
    statement_check: 'check:1',
    statement_sha256: 'h',
    ...extra,
  }),
});
export const recheck: NonNullable<ProofDetail['recheck']> = {
  verdict: 'accepted',
  reason: '',
  messages: '',
  used: [],
  statement_sha256: 'h',
  solution_sha256: 's',
  at: '2026-12-25T13:00:00Z',
};
export type Page = Awaited<ReturnType<typeof mount>>;
