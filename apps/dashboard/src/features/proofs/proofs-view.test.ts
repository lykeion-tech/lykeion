import { afterEach, describe, expect, it, vi } from 'vitest';
import { h, nextTick, ssrContextKey, type Component } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import type { ProofRow } from '../../api/types';
import { rememberPage, lastPage } from '../../state/last-page';
import ProofsView from './ProofsView.vue';
import ProofPage from './ProofPage.vue';
import { leanName, mathlibName, proofStatusLabel, proofTone } from './proof-status';

// This tree has no page header for the list's button to move to.
vi.mock('vue', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue')>();
  return {
    ...actual,
    Teleport: {
      setup(_: unknown, { slots }: { slots: { default?: () => unknown } }) {
        return () => actual.h('div', slots.default?.() as never);
      },
    },
  };
});
vi.mock('./NewProof.vue', () => ({ default: { render: () => h('new-proof') } }));
vi.mock('../../ui/Modal.vue', () => ({
  default: {
    setup(_: unknown, { slots }: { slots: { default?: () => unknown } }) {
      return () => h('section', { role: 'dialog' }, slots.default?.() as never);
    },
  },
}));

const row = (extra: Partial<ProofRow> = {}): ProofRow => ({
  id: 'p1',
  number: 4,
  title: 'Infinitely many primes',
  status: 'background',
  waiting: '',
  owner_id: 'ana',
  owner_name: 'Ana',
  assignee: { type: 'team', id: 't', name: 'Proof Team' },
  research_id: null,
  steps: { done: 0, total: 0 },
  updated_at: '2026-12-25T10:00:00Z',
  may_approve: true,
  ...extra,
});

describe('proof status', () => {
  it.each([
    ['background', 'Looking for background', 'running'],
    ['statement', 'Writing the statement', 'running'],
    ['proving', 'Proving (2 of 7 steps)', 'running'],
    ['rechecking', 'Rechecking', 'running'],
    ['parked', 'Parked', ''],
    ['waiting', 'Waiting', ''],
    ['proved', 'Proved', 'proved'],
    ['disproved', 'Disproved', 'disproved'],
    ['not_settled', 'Not settled', ''],
    ['stopped', 'Stopped', ''],
    ['from_a_newer_server', 'Status unknown', ''],
  ])('reads %s the same for its owner and a colleague', (status, label, tone) => {
    const proof = row({ status, steps: { done: 2, total: 7 } });
    for (const me of ['ana', 'ben']) {
      expect(proofStatusLabel(proof, me)).toBe(label);
      expect(proofTone(proof, me)).toBe(tone);
    }
  });

  it('asks the owner for approval and tells a colleague who it waits for', () => {
    const proof = row({ status: 'approval' });
    expect(proofStatusLabel(proof, 'ana')).toBe('Needs your approval');
    expect(proofTone(proof, 'ana')).toBe('needed');
    const theirs = row({ status: 'approval', may_approve: false });
    expect(proofStatusLabel(theirs, 'ben')).toBe('Waiting for Ana');
    expect(proofTone(theirs, 'ben')).toBe('');
    // An admin decides once the owner has left.
    expect(proofStatusLabel(proof, 'ben')).toBe('Needs your approval');
  });

  it("leaves out the steps until there are any, and counts a page's own", () => {
    expect(proofStatusLabel(row({ status: 'proving' }), 'ana')).toBe('Proving');
    const steps = [{ done: true }, { done: false }] as never;
    expect(proofStatusLabel({ ...row({ status: 'proving' }), steps }, 'ana')).toBe(
      'Proving (1 of 2 steps)',
    );
  });

  it('names versions as people do', () => {
    expect(leanName('leanprover/lean4:v4.37.1')).toBe('Lean 4.37.1');
    expect(mathlibName({ mathlib_revision: 'v4.37.1', mathlib_commit: 'a'.repeat(40) })).toBe(
      'Mathlib 4.37.1',
    );
    expect(mathlibName({ mathlib_revision: 'b'.repeat(40), mathlib_commit: 'b'.repeat(40) })).toBe(
      'Mathlib bbbbbbb',
    );
  });
});

const cleanup: (() => void)[] = [];
afterEach(() => {
  cleanup.splice(0).forEach((fn) => fn());
  workspaceId.value = '';
  vi.unstubAllGlobals();
});

async function mount(
  respond: (path: string, init?: RequestInit) => Promise<Response>,
  component: Component = ProofsView,
  props = {},
) {
  vi.stubGlobal('Document', class {});
  vi.stubGlobal('ShadowRoot', class {});
  vi.stubGlobal('fetch', vi.fn(respond));
  workspaceId.value = 'w';
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  client.setQueryData(keys.me, { id: 'ana' });
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:p(.*)*', component: { render: () => null } }],
  });
  await router.push('/proofs');
  const app = createTreeApp({ render: () => h(component, props) });
  app.use(VueQueryPlugin, { queryClient: client });
  app.use(router);
  app.provide(ssrContextKey, {});
  const root = node('root');
  app.mount(root);
  cleanup.push(() => {
    app.unmount();
    client.clear();
  });
  await nextTick();
  return {
    root,
    client,
    text: () => textOf(root).replace(/\s+/g, ' ').trim(),
    button: (label: RegExp) =>
      all(root).find((n) => n.tag === 'button' && label.test(textOf(n).trim())),
  };
}

describe('the proof list', () => {
  it('shows each theorem, its status, why it waits and who works it', async () => {
    const t = await mount(async () =>
      Response.json([
        row({ status: 'approval', owner_id: 'gone', owner_name: 'Ben' }),
        row({
          id: 'p2',
          title: 'Every odd number above 1 is prime',
          status: 'waiting',
          waiting: 'Update Lykeion on this machine',
          assignee: null,
        }),
      ]),
    );
    expect(t.text()).toContain('Loading proofs…');
    await vi.waitFor(() => expect(t.text()).toContain('Infinitely many primes'));
    expect(t.text()).not.toContain('Loading proofs…');
    const cells = all(t.root)
      .filter((n) => n.tag === 'td')
      .map((n) => textOf(n).trim());
    expect(cells[1]).toBe('Needs your approval');
    expect(cells[2]).toBe('Proof Team');
    expect(cells[4]).toContain('Update Lykeion on this machine');
    expect(cells[5]).toBe('Waiting');
    expect(cells[6]).toBe('Unassigned');
    const links = all(t.root).filter((n) => n.tag === 'a');
    expect(links.map((n) => n.props.href)).toEqual(['/proofs/p1', '/proofs/p2']);
  });

  it.each([
    ['the lab’s list', {}, '/api/proofs'],
    ['a project’s list', { projectId: 'r' }, '/api/proofs?research_id=r'],
  ])('deletes a proof from %s only once confirmed', async (_, props, list) => {
    let rows = [row(), row({ id: 'p2', title: 'Another theorem' })];
    let refuse = true;
    const deleted: string[] = [];
    const respond = async (path: string, init?: RequestInit) => {
      if (init?.method !== 'DELETE') return Response.json(path === list ? rows : []);
      deleted.push(path);
      if (refuse) return Response.json({ error: 'database unavailable' }, { status: 503 });
      rows = rows.slice(1);
      return new Response(null, { status: 204 });
    };
    const t = await mount(respond, ProofsView, props);
    const ofIt = [keys.proof('w', 'p1'), keys.runs('w', 'p1'), keys.comments('w', 'p1')];
    for (const key of [...ofIt, keys.runs('w', 'p2')]) t.client.setQueryData(key, []);
    await vi.waitFor(() => expect(t.text()).toContain('Infinitely many primes'));
    const press = (n?: { props: Record<string, unknown> }) => (n!.props.onClick as () => void)();
    press(all(t.root).find((n) => n.props['aria-label'] === 'Delete proof Infinitely many primes'));
    await nextTick();
    expect(t.text()).toContain('Delete Infinitely many primes?');
    expect(deleted).toEqual([]);

    press(t.button(/^Delete proof$/));
    await vi.waitFor(() => expect(t.text()).toContain('database unavailable'));
    expect(t.text()).toContain('Delete Infinitely many primes?');

    refuse = false;
    press(t.button(/^Delete proof$/));
    await vi.waitFor(() => expect(t.text()).not.toContain('Infinitely many primes'));
    expect(deleted).toEqual(['/api/cards/p1', '/api/cards/p1']);
    expect(t.text()).toContain('Another theorem');
    for (const key of ofIt) expect(t.client.getQueryState(key)).toBeUndefined();
    expect(t.client.getQueryState(keys.runs('w', 'p2'))).toBeDefined();
  });

  it('says one sentence in an empty lab and opens New proof', async () => {
    const t = await mount(async () => Response.json([]));
    await vi.waitFor(() =>
      expect(t.text()).toBe('Prove a theorem and have Lean check it.New proof'),
    );
    (t.button(/^New proof$/)!.props.onClick as () => void)();
    await nextTick();
    expect(all(t.root).some((n) => n.tag === 'new-proof')).toBe(true);
    // Another workspace never inherits the open window.
    workspaceId.value = 'other';
    await nextTick();
    expect(all(t.root).some((n) => n.tag === 'new-proof')).toBe(false);
  });

  it('shows an error with a way to try again', async () => {
    let fails = true;
    const t = await mount(async () =>
      fails
        ? Response.json({ error: 'database unavailable' }, { status: 503 })
        : Response.json([row()]),
    );
    await vi.waitFor(() => expect(t.text()).toContain('database unavailable'));
    expect(t.text()).not.toContain('Prove a theorem');
    fails = false;
    (t.button(/^Retry$/)!.props.onClick as () => void)();
    await vi.waitFor(() => expect(t.text()).toContain('Infinitely many primes'));
  });

  it('says an older server has no proofs, with nothing to start', async () => {
    const t = await mount(async () => new Response('404 page not found', { status: 404 }));
    await vi.waitFor(() => expect(t.text()).toBe('Update your Lykeion server to use proofs.'));
    expect(t.button(/New proof/)).toBeUndefined();
  });
});

describe('a proof address', () => {
  it('says when there is no such proof', async () => {
    const t = await mount(
      async () => Response.json({ error: 'not found' }, { status: 404 }),
      ProofPage,
      { id: 'p1' },
    );
    await vi.waitFor(() => expect(t.text()).toContain('This proof isn’t available.'));
  });

  it('is where Lykeion reopens', async () => {
    const saved = new Map<string, string>();
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => saved.get(key) ?? null,
      setItem: (key: string, value: string) => void saved.set(key, value),
    });
    workspaceId.value = 'w';
    rememberPage({ path: '/proofs/p1', fullPath: '/proofs/p1', meta: { page: 'proofs' } } as never);
    expect(lastPage()).toBe('/proofs/p1');
    expect(lastPage('other')).toBe('/coresearch');
  });
});
