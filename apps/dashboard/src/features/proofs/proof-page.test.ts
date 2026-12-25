import { afterEach, describe, expect, it, vi } from 'vitest';
import { h, nextTick, ref, ssrContextKey } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import type { AgentRun, ProofDetail, ProofStep } from '../../api/types';
import ProofPage from './ProofPage.vue';

vi.mock('../runs/AgentRunCard.vue', () => ({
  default: { props: ['run'], render: (c: { run: AgentRun }) => h('run-card', c.run.id) },
}));
vi.mock('../runs/HighlightedSource.vue', () => ({
  default: { props: ['code'], render: (c: { code: string }) => h('pre', c.code) },
}));

const statement = '/-- Primes go on. -/\ntheorem Statement : ∀ n, ∃ p > n, IsPrime p';
const step = (key: string, extra: Partial<ProofStep> = {}): ProofStep => ({
  key,
  name: key,
  words: `Words of ${key}.`,
  lean: `theorem ${key}`,
  done: false,
  used: false,
  goals: [],
  ...extra,
});
const check: ProofDetail['check'] = {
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
};
const approval: ProofDetail['approval'] = {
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
  open_decision: null,
  history: [],
};
const agentRun = (status: string) => ({
  id: 'r1',
  status,
  attempt: 1,
  latest_text: 'x',
  kind: 'role',
  created_at: '2026-12-25T10:00:00Z',
});
const proving: Partial<ProofDetail> = {
  status: 'proving',
  stage: 'experimentation',
  check,
  approval,
};
const decision = (extra: object) =>
  ({ id: 'd1', kind: 'needs_decision', can_answer: true, proof_title: 'x', ...extra }) as never;

const cleanup: (() => void)[] = [];
afterEach(() => {
  cleanup.splice(0).forEach((fn) => fn());
  workspaceId.value = '';
  vi.unstubAllGlobals();
});

type Call = { method: string; path: string; body: unknown };
async function mount(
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
        calls.push({ method, path, body: init.body ? JSON.parse(String(init.body)) : undefined });
      const reply = replies[`${method} ${path}`];
      if (reply) {
        const out = reply();
        return out instanceof Response ? out : Response.json(out);
      }
      if (path === '/api/proofs/p1') return Response.json(state.proof);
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
type Page = Awaited<ReturnType<typeof mount>>;
const notes = (t: Page) =>
  all(t.root)
    .filter((n) => n.tag === 'span' && /\bchip\b/.test(String(n.props.class)))
    .map((n) => textOf(n).trim())
    .slice(1); // the proof's own status comes first
const stages = (t: Page) =>
  t.find('li').map((n) => [textOf(n).trim(), n.props['aria-current'] ?? ''].join('|'));

describe('a proof on its way', () => {
  it('shows what was asked while agents look for background', async () => {
    const t = await mount();
    expect(t.text()).toContain('Proof Team is looking for related work in Mathlib');
    expect(t.text()).toContain('Are there infinitely many primes?');
    expect(t.text()).toContain('Not written yet');
    expect(stages(t)).toEqual(['Background|step', 'Statement|', 'Proof|', 'Recheck|']);
  });

  it('puts a statement given in Lean on the Lean side', async () => {
    const t = await mount({ asked: 'theorem x : 1 = 1', asked_in: 'lean', assignee: null });
    expect(t.text()).toContain('Agents are looking');
    expect(t.text()).toContain('No explanation yet');
    expect(textOf(t.find('pre')[0]!)).toBe('theorem x : 1 = 1');
  });

  it('shows the latest draft, and why Lean refused it', async () => {
    const t = await mount({ status: 'statement', stage: 'hypotheses', check });
    expect(t.text()).toContain('Latest draft, not approved.');
    expect(t.text()).toContain('Applies to what follows');
    expect(t.text()).toContain('You approve it before proof work starts.');
    const refused = { ...check!, accepted: false, entries: [], messages: 'unknown identifier' };
    const u = await mount(
      { status: 'statement', stage: 'hypotheses', check: refused },
      { me: 'ben' },
    );
    expect(u.text()).toContain('Lean didn’t accept the latest draft.');
    expect(u.text()).toContain('unknown identifier');
  });

  it('reads the statement and says who it waits for', async () => {
    const asks = { status: 'approval', stage: 'hypotheses', check } as const;
    const open_decision = decision({ cause: 'statement_approval', text: 'Long text' });
    const t = await mount({ ...asks, open_decision });
    expect(t.text()).toContain('This statement waits for your approval.');
    expect(t.links()).toContain('/decisions/d1');
    const theirs = await mount(
      {
        ...asks,
        may_approve: false,
        open_decision: decision({ cause: 'statement_approval', can_answer: false, text: '' }),
      },
      { me: 'ben' },
    );
    expect(theirs.text()).toContain('This statement waits for approval by Ana.');
    expect(theirs.links()).not.toContain('/decisions/d1');
  });

  it('shows each step, and the goals exactly as sent', async () => {
    const goal = 'ih : ∀ k ≤ n, k ∣ n !\n⊢ k ∣ (n + 1) !';
    const steps = [step('a', { done: true }), step('b', { goals: [goal] }), step('c')];
    const t = await mount(
      { ...proving, steps },
      { replies: { 'GET /api/cards/p1/runs': () => [agentRun('running')] } },
    );
    await vi.waitFor(() => expect(notes(t)).toContain('Agent working on this'));
    expect(notes(t)).toEqual([
      'Approved with the statement',
      'You approved this statement',
      'Builds in Lean',
      'Agent working on this',
      'Waiting for the step above',
    ]);
    expect(t.text()).toContain('Left to prove');
    expect(t.find('pre').map(textOf)).toContain(goal);
    expect(stages(t)).toEqual([
      'Background, done|',
      'Statement approved, done|',
      'Proof, 1 of 3 steps|step',
      'Recheck|',
    ]);
    expect(t.text()).not.toContain('Checked by Lean');
  });

  it('claims work on a step only while an agent runs', async () => {
    const t = await mount(
      { ...proving, steps: [step('a'), step('b')] },
      { replies: { 'GET /api/cards/p1/runs': () => [agentRun('queued')] } },
    );
    await vi.waitFor(() => expect(t.text()).toContain('Queued.'));
    expect(notes(t).slice(-2)).toEqual(['Not finished', 'Waiting for the step above']);
  });

  it('says what applies to what follows, and nothing of a line that ends it', async () => {
    const entries = [
      { kind: 'namespace', name: '', words: '', lean: 'namespace A' },
      { kind: 'end', name: '', words: '', lean: 'end A' },
    ];
    const t = await mount({
      status: 'statement',
      stage: 'hypotheses',
      check: { ...check!, entries },
    });
    expect(t.text().split('Applies to what follows')).toHaveLength(2);
    expect(t.text()).not.toContain('No explanation yet');
  });

  it('says that a block scrolls when it does', async () => {
    const t = await mount({ asked_in: 'lean', asked: 'theorem x : True' });
    expect(t.find('pre')[0]!.props['data-scrolls']).toBe(true);
    expect(t.text()).toContain('Scroll the block to read it all.');
  });

  it('keeps the last good steps when the newest version doesn’t build', async () => {
    const refused = { key: 'check:9', at: '2026-12-25T12:00:00Z', messages: 'expected token' };
    const t = await mount({ ...proving, steps: [step('a', { done: true })], refused });
    expect(t.text()).toContain('The newest version doesn’t build.');
    expect(t.text()).toContain('from the last version that did');
    expect(t.text()).toContain('Words of a.');
    expect(t.find('details').map(textOf).join()).toContain('expected token');
    for (const status of ['stopped', 'not_settled']) {
      const over = { ...proving, status, stage: 'done' as const, refused };
      const held = await mount({ ...over, steps: [step('a', { done: true })] });
      expect(held.text()).toContain('from the last version that did');
      expect((await mount(over)).text()).not.toContain('doesn’t build');
    }
    const none = await mount({ ...proving, refused });
    expect(none.text()).toContain('The newest version doesn’t build.');
    expect(none.text()).not.toContain('from the last version that did');
  });

  it('says that Lean is being set up', async () => {
    const run = {
      id: 'r1',
      status: 'running',
      attempt: 1,
      latest_text: '',
      kind: 'role',
      created_at: '2026-12-25T10:00:00Z',
    };
    const message = 'Setting up Lean on this machine. This can take up to 30 minutes.';
    const t = await mount(
      {},
      {
        replies: {
          'GET /api/cards/p1/runs': () => [run],
          'GET /api/agent-runs/r1/messages?after_attempt=0&after=0': () => [
            { attempt: 1, seq: 1, type: 'status', content: { type: 'lean_setup', message } },
          ],
        },
      },
    );
    await vi.waitFor(() => expect(t.text()).toContain(message));
    expect(t.text()).not.toContain('looking for related work');
  });

  it('says why it waits, and never guesses', async () => {
    const t = await mount({ status: 'waiting', waiting: 'Update Lykeion on this machine' });
    expect(t.text()).toContain('Update Lykeion on this machine');
    const silent = await mount({ status: 'waiting' });
    expect(silent.text()).toContain('no reason was given');
  });

  it('brings a machine’s failure and its Decision', async () => {
    const text =
      'Ada’s laptop needs 18 GB. Free some space in Storage settings. Choose Try again or Park.';
    const t = await mount({
      status: 'waiting',
      open_decision: decision({ cause: 'machine_failures', text }),
    });
    expect(t.text()).toContain(text);
    expect(t.links()).toEqual(expect.arrayContaining(['/decisions/d1', '/settings/storage']));
    const theirs = await mount({
      status: 'waiting',
      open_decision: decision({
        cause: 'recheck_timeout',
        text: 'The check ran out of time',
        can_answer: false,
      }),
    });
    expect(theirs.text()).toContain('Only the proof owner or a workspace owner or admin');
    expect(theirs.links()).not.toContain('/decisions/d1');
  });

  it('claims no work on a proof that is held, and lets its owner go on', async () => {
    const held = { ...proving, status: 'parked', steps: [step('a', { done: true }), step('b')] };
    const t = await mount(held);
    expect(notes(t).slice(-2)).toEqual(['Builds in Lean', 'Not finished']);
    await t.click(/^Go on$/);
    (t.find('textarea')[0]!.props['onUpdate:modelValue'] as (v: string) => void)('Try induction');
    await nextTick();
    await (t.find('form')[0]!.props.onSubmit as (e: unknown) => unknown)({ preventDefault() {} });
    expect(t.calls[0]).toEqual({
      method: 'POST',
      path: '/api/cards/p1/redo',
      body: { guidance: 'Try induction' },
    });
    const theirs = await mount({ ...held, may_approve: false }, { me: 'ben' });
    expect(theirs.text()).toContain('parked until Ana goes on with it');
    expect(theirs.button(/^Go on$/)).toBeUndefined();
  });

  it('says what a recheck does', async () => {
    const t = await mount({
      ...proving,
      status: 'rechecking',
      stage: 'validation',
      steps: [step('a', { done: true })],
    });
    expect(t.text()).toContain('checked again from scratch');
    expect(notes(t).at(-1)).toBe('Builds in Lean');
  });
});

describe('a proof that ended', () => {
  it.each([
    ['proved', 'Lean checked this proof against the approved statement.'],
    ['disproved', 'Lean checked a proof that the approved statement is false.'],
  ])('%s: only the steps its theorem rests on are checked', async (status, line) => {
    const steps = [step('a', { done: true, used: true }), step('b', { done: true })];
    const t = await mount({ ...proving, status, stage: 'done', steps });
    expect(t.text()).toContain(line);
    expect(notes(t).at(-1)).toBe('Checked by Lean');
    expect(t.text()).not.toContain('Words of b.');
    expect(stages(t).at(-1)).toBe('Rechecked, done|');
    expect(t.button(/^Stop$/)).toBeUndefined();
    expect(t.button(/^Change the statement$/)).toBeUndefined();
  });

  it.each([
    ['stopped', 'stopped before it had a result'],
    ['not_settled', 'without a result that Lean checked'],
  ])('%s: nothing left to steer', async (status, line) => {
    const t = await mount({ ...proving, status, stage: 'done' });
    expect(t.text()).toContain(line);
    expect(stages(t)).toEqual([
      'Background, done|',
      'Statement approved, done|',
      'Proof|',
      'Recheck|',
    ]);
    expect(t.button(/^Stop$/)).toBeUndefined();
    expect(t.button(/^Change the statement$/)).toBeUndefined();
  });
});

describe('steering a proof', () => {
  it('changes the statement for its owner alone, once there is one', async () => {
    expect((await mount(proving)).button(/^Change the statement$/)).toBeDefined();
    const theirs = await mount({ ...proving, may_approve: false }, { me: 'ben' });
    expect(theirs.button(/^Change the statement$/)).toBeUndefined();
    expect((await mount()).button(/^Change the statement$/)).toBeUndefined();
  });

  it('says what stops, needs a note, and keeps it when the server refuses', async () => {
    const path = '/api/proofs/p1/statement/change';
    let refuses = true;
    const t = await mount(proving, {
      replies: {
        [`POST ${path}`]: () =>
          refuses
            ? Response.json({ error: 'This proof has ended.' }, { status: 409 })
            : new Response(null, { status: 204 }),
      },
    });
    await t.click(/^Change the statement$/);
    expect(t.text()).toContain('Proof work on the current statement stops.');
    const submit = () =>
      (t.find('form')[0]!.props.onSubmit as (e: unknown) => unknown)({ preventDefault() {} });
    await submit();
    expect(t.calls).toEqual([]);
    (t.find('textarea')[0]!.props['onUpdate:modelValue'] as (v: string) => void)(' Use ℕ ');
    await nextTick();
    await submit();
    await vi.waitFor(() => expect(t.text()).toContain('This proof has ended.'));
    refuses = false;
    await submit();
    expect(t.calls.at(-1)).toEqual({ method: 'POST', path, body: { guidance: 'Use ℕ' } });
    await vi.waitFor(() => expect(t.find('dialog')).toEqual([]));
  });

  it('stops only once confirmed', async () => {
    const ask = vi.fn(() => false);
    const t = await mount(proving);
    vi.stubGlobal('confirm', ask);
    await t.click(/^Stop$/);
    expect(ask).toHaveBeenCalledWith('Stop SMI-4? A stopped proof can’t be started again.');
    expect(t.calls).toEqual([]);
    ask.mockReturnValue(true);
    await t.click(/^Stop$/);
    expect(t.calls[0]).toEqual({
      method: 'POST',
      path: '/api/cards/p1/stop',
      body: { reason: 'Stopped by user' },
    });
  });

  it('renames from the heading, and never to nothing', async () => {
    const t = await mount();
    const rename = async (value: string) => {
      await t.click(/^Infinitely many primes$/);
      const input = t.find('input')[0]!;
      (input.props['onUpdate:modelValue'] as (v: string) => void)(value);
      await (input.props.onBlur as () => unknown)();
      await nextTick();
    };
    await rename('  ');
    expect(t.calls).toEqual([]);
    expect(t.text()).toContain('Infinitely many primes');
    t.state.proof = { ...t.state.proof, title: 'Euclid' };
    await rename(' Euclid ');
    expect(t.calls[0]).toEqual({
      method: 'PATCH',
      path: '/api/cards/p1/properties',
      body: { title: 'Euclid' },
    });
    await vi.waitFor(() => expect(t.button(/^Euclid$/)).toBeDefined());
    const theirs = await mount({ may_approve: false }, { me: 'ben' });
    expect(theirs.button(/^Infinitely many primes$/)).toBeUndefined();
  });

  const edit = async (t: Page, value?: string) => {
    const input = t.find('input')[0]!;
    if (value !== undefined) (input.props['onUpdate:modelValue'] as (v: string) => void)(value);
    await (input.props.onBlur as () => unknown)();
    await nextTick();
  };

  it('leaves a title an agent gave while the untouched field was open', async () => {
    const t = await mount();
    await t.click(/^Infinitely many primes$/);
    t.client.setQueryData(keys.proof('w', 'p1'), { ...t.state.proof, title: 'Agent title' });
    await nextTick();
    await edit(t);
    expect(t.calls).toEqual([]);
    expect(t.button(/^Agent title$/)).toBeDefined();
  });

  it('keeps a refused title to try again', async () => {
    const t = await mount(
      {},
      {
        replies: {
          'PATCH /api/cards/p1/properties': () =>
            Response.json({ error: 'database unavailable' }, { status: 503 }),
        },
      },
    );
    await t.click(/^Infinitely many primes$/);
    expect(t.find('input')[0]!.props.maxlength).toBe('200');
    await edit(t, 'Euclid');
    await vi.waitFor(() => expect(t.text()).toContain('database unavailable'));
    await vi.waitFor(() => expect(t.find('input')).toHaveLength(1));
    await edit(t);
    await vi.waitFor(() => expect(t.calls).toHaveLength(2));
    expect(t.calls[1]!.body).toEqual({ title: 'Euclid' });
  });

  it('stops a proof while its new title is being saved', async () => {
    let save!: () => void;
    const t = await mount(proving, {
      replies: {
        'PATCH /api/cards/p1/properties': () =>
          new Response(
            new ReadableStream({
              start: (c) => {
                save = () => (c.enqueue(new TextEncoder().encode('{}')), c.close());
              },
            }),
          ),
      },
    });
    vi.stubGlobal('confirm', () => true);
    await t.click(/^Infinitely many primes$/);
    await edit(t, 'Euclid');
    expect(t.button(/^Stop$/)!.props.disabled).toBe(false);
    expect(t.button(/^Change the statement$/)!.props.disabled).toBe(false);
    await t.click(/^Stop$/);
    expect(t.calls.map((c) => c.path)).toContain('/api/cards/p1/stop');
    save();
  });

  it('keeps a loaded proof when a refresh fails', async () => {
    const t = await mount(proving);
    vi.mocked(fetch).mockImplementation(async () =>
      Response.json({ error: 'database unavailable' }, { status: 503 }),
    );
    await t.client.invalidateQueries({ queryKey: keys.proof('w', 'p1'), exact: true });
    await vi.waitFor(() => expect(t.text()).toContain('database unavailable'));
    expect(t.text()).toContain('Prime means…');
  });
});

describe('activity', () => {
  const run = (id: string, board_column: string, round: number, minute: string) => ({
    id,
    board_column,
    round,
    kind: 'role',
    role: 'agent',
    status: 'completed',
    attempt: 1,
    created_at: `2026-12-25T10:${minute}:00Z`,
    started_at: `2026-12-25T10:${minute}:00Z`,
  });
  it('shows rounds by the proof’s stages with comments, and returns focus', async () => {
    const t = await mount(proving, {
      replies: {
        'GET /api/cards/p1/runs': () => [
          run('r1', 'grounding', 1, '00'),
          run('r2', 'experimentation', 3, '10'),
          run('r3', 'experimentation', 4, '20'),
        ],
        'GET /api/proofs/p1/runs?limit=100': () => ({
          items: [
            { id: 'x', stage: 'experimentation', round: 4, status: 'failed', elapsed_seconds: 61 },
          ],
        }),
        'GET /api/cards/p1/comments': () => [
          { id: 'c1', body: 'Use Euclid', author_id: 'ana', created_at: '2026-12-25T10:15:00Z' },
        ],
      },
    });
    const opener = t.button(/^Activity$/)!;
    const focus = vi.fn();
    opener.focus = focus;
    vi.stubGlobal('document', { activeElement: opener });
    await t.click(/^Activity$/);
    await vi.waitFor(() => expect(t.find('run-card').map(textOf)).toEqual(['r1', 'r2', 'r3']));
    await vi.waitFor(() => expect(t.text()).toContain('Proof, round 2 · Failed · 1m 1s'));
    expect(t.find('h3').map(textOf)).toEqual([
      'Background',
      'Proof',
      'Proof, round 2 · Failed · 1m 1s',
    ]);
    expect(t.text()).toContain('Use Euclid');
    (t.find('textarea')[0]!.props['onUpdate:modelValue'] as (v: string) => void)('Thanks');
    await nextTick();
    await (t.find('form')[0]!.props.onSubmit as (e: unknown) => unknown)({ preventDefault() {} });
    expect(t.calls[0]).toEqual({
      method: 'POST',
      path: '/api/cards/p1/comments',
      body: { body: 'Thanks' },
    });
    await t.click(/^Close pane$/);
    await vi.waitFor(() => expect(focus).toHaveBeenCalled());
    expect(t.find('run-card')).toEqual([]);
  });
});
