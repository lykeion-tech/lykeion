import { afterEach, expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { createMemoryHistory, createRouter } from 'vue-router';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import { api } from '../../api/client';
import { labRecordTitle, labKey, sourcePath } from './api';
import type { Card, StudyRecord } from '../../api/types';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import { mergeManualDecisionDraft, type ManualDecisionDraft } from '../decisions/manualDecisionDraft';
import AristotleWindow from './AristotleWindow.vue';
import LabAnswer from './LabAnswer.vue';

vi.mock('../coresearch/Aristotle.vue', () => ({ default: { render: () => null } }));
const cleanups: (() => void)[] = [];
afterEach(() => {
  cleanups.splice(0).forEach((fn) => fn());
  vi.unstubAllGlobals();
});
const settle = async () => {
  await new Promise((resolve) => setTimeout(resolve, 0));
  await nextTick();
};
const starter = 'What has the lab already decided about this study?';
const fact = { ref: 'study:s', title: 'Lab study', study_id: 's' };
const answer = {
  id: 'a',
  kind: 'answer',
  body: '',
  evidence: [{ ...fact, via: 'search' }],
  statements: [
    { kind: 'fact', text: 'Measured.', cites: [fact] },
    {
      kind: 'lesson',
      text: 'Repeat.',
      cites: [{ ref: 'lesson:l', title: 'Replication', facts: [fact] }],
    },
    { kind: 'gap', text: 'No record.', cites: [] },
  ],
};
async function mount(onlyAnswer = false, offline = false, pages?: (path: string) => unknown, extra: Record<string, unknown> = {}) {
  vi.stubGlobal('window', {
    innerWidth: 1000,
    innerHeight: 800,
    addEventListener() {},
    removeEventListener() {},
  });
  vi.stubGlobal('document', { addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal('requestAnimationFrame', (cb: () => void) => setTimeout(cb));
  workspaceId.value = 'lab';
  const calls: { path: string; method: string; body: any }[] = [];
  vi.stubGlobal('fetch', async (path: string, opts: RequestInit) => {
    const body = opts.body && JSON.parse(String(opts.body));
    calls.push({ path, method: opts.method!, body });
    const denied = offline && path.endsWith('/questions');
    const data =
      (opts.method === 'GET' && pages ? pages(path) : undefined) ??
      (denied
        ? { code: 'no_machine', error: 'Your machine is offline' }
        : opts.method === 'POST'
          ? {
              chat: { id: 'c', title: 'New chat' },
              message: { id: 'q', agent_run_id: 'run', kind: 'question', body: starter },
            }
          : path.includes('/messages')
            ? { messages: [], next_cursor: '' }
            : { chats: [], next_cursor: '' });
    return new Response(JSON.stringify(data), { status: denied ? 409 : 200 });
  });
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity, gcTime: Infinity } },
  });
  client.setQueryData(keys.cards('lab'), [{ id: 's', title: 'Lab study' }]);
  client.setQueryData(keys.runtimes('lab'), extra.runtimes ?? [
    { owner_id: 'me', harness: 'claude', status: 'online' },
  ]);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/studies/:cardId?', component: { render: () => null } },
      { path: '/machines', component: { render: () => null } },
    ],
  });
  await router.push('/studies/s');
  const submitManualQuestion = extra.draftChat ? (turn: unknown) => api('POST', `/api/lab/chats/${extra.draftChat}/questions`, turn, undefined, { workspace: 'lab' }) : undefined;
  const app = createTreeApp({
    render: () =>
      onlyAnswer
        ? h(LabAnswer, { message: (extra.answer as typeof answer | undefined) ?? answer, evidence: true })
        : h(AristotleWindow, { userId: 'me', studyId: 's', studyTitle: 'Lab study', submitManualQuestion, ...extra }),
  });
  app.use(VueQueryPlugin, { queryClient: client });
  app.use(router);
  const root = node('root');
  app.mount(root);
  cleanups.push(() => {
    app.unmount();
    client.clear();
  });
  const find = (label: string) =>
    all(root).find(
      (n) => n.tag === 'button' && (n.props['aria-label'] === label || textOf(n).trim() === label),
    );
  const click = async (label: string) => {
    const btn = find(label)!;
    (btn.props.onClick as Function)({ currentTarget: btn });
    await settle();
  };
  const composer = () => all(root).find((n) => n.props.placeholder === 'Ask Aristotle')!;
  await settle();
  const tryDraft = async (question: string) => {
    (composer().props.onInput as Function)({ target: { value: question } });
    await settle();
    const form = all(root).find((n) => n.tag === 'form')!;
    (form.props.onSubmit as Function)({ preventDefault() {} });
    await settle();
  };
  return { root, click, calls, composer, client, tryDraft };
}
it('opens and minimizes, suggests removable study context and shows starters', async () => {
  const t = await mount();
  await t.click('Ask Aristotle');
  expect(textOf(t.root)).toContain('This study: Lab study');
  await t.click('Remove context');
  expect(textOf(t.root)).not.toContain('This study:');
  expect(textOf(t.root)).not.toContain('Ask the lab');
  (t.composer().props.onFocus as Function)();
  await settle();
  expect(all(t.root).filter((n) => n.tag === 'button' && textOf(n).endsWith('?'))).toHaveLength(4);
  expect(t.calls.some((c) => c.method === 'POST')).toBe(false);
  expect(textOf(t.root)).not.toContain('Start voice chat');
  await t.click('Minimize');
  expect(t.composer()).toBeUndefined();
});
it('keeps new chats unsaved until the first message is sent', async () => {
  const t = await mount();
  await t.click('Ask Aristotle');
  await t.click('Switch chat');
  await t.click('New chat');
  await t.click('Switch chat');
  await t.click('New chat');
  expect(t.calls.some((c) => c.method === 'POST')).toBe(false);
  await t.tryDraft('Hello Aristotle');
  expect(t.calls.filter((c) => c.path === '/api/lab/chats' && c.method === 'POST')).toHaveLength(1);
  expect(t.calls.some((c) => c.path === '/api/lab/chats/c/questions' && c.body.text === 'Hello Aristotle')).toBe(true);
});
it('preserves the draft when the machine is offline', async () => {
  const t = await mount(false, true);
  await t.click('Ask Aristotle');
  (t.composer().props.onFocus as Function)();
  await settle();
  await t.tryDraft(starter);
  expect(t.calls.some((c) => c.path.endsWith('/questions'))).toBe(true);
  expect(textOf(t.root)).toContain('Your machine is offline');
  expect(t.composer().props.value ?? t.composer().value).toBe(starter);
  expect(all(t.root).find((n) => n.props.href === '/machines')).toBeDefined();
});
it('renders marked statements, links, evidence paths and flags a lesson', async () => {
  const t = await mount(true);
  for (const s of ['Lesson', 'No record.', 'Replication', 'Evidence'])
    expect(textOf(t.root)).toContain(s);
  expect(textOf(t.root)).not.toContain('via search');
  expect(all(t.root).some((n) => n.tag === 'span' && textOf(n) === 'Fact')).toBe(false);
  expect(all(t.root).some((n) => n.props.href === '/studies/s')).toBe(true);
  await t.click('Flag lesson');
  await t.click('Submit flag');
  expect(t.calls.find((c) => c.path === '/api/lessons/l/flag')?.body).toEqual({ reason: '' });
});

it('shows navigable study evidence instead of internal tool calls', async () => {
  const t = await mount(true, false, undefined, { answer: {
    ...answer,
    evidence: [
      { ref: 'record:r', title: 'fetch', study_id: 's' },
      { ref: 'study:s', title: 'Lab study', study_id: 's' },
      { ref: 'record:r2', title: 'search', study_id: 's' },
      { ref: 'unknown:x', title: 'call' },
    ],
  } });
  const evidence = all(t.root).find((n) => n.tag === 'section' && n.props.class === 'evidence')!;
  expect(textOf(evidence)).toContain('Lab study');
  expect(textOf(evidence)).not.toMatch(/fetch|search|call/);
  const links = all(evidence).filter((n) => n.props.href === '/studies/s');
  expect(links).toHaveLength(1);
});

it('keeps a changed answer with a note and links a saved proposal to the board', async () => {
  const note = 'Its sources have changed since this answer.';
  const plain = await mount(true);
  expect(textOf(plain.root)).not.toContain(note);
  const t = await mount(true, false, undefined, { answer: {
    ...answer,
    changed: true,
    evidence: [{ ref: 'proposal:p', title: 'To-do proposal', via: 'read' }],
  } });
  expect(textOf(t.root)).toContain(note);
  expect(textOf(t.root)).toContain('Measured.');
  expect(all(t.root).some((n) => n.props.href === '/studies')).toBe(true);
});

it('opens what an answer says of a proof on its page', async () => {
  // The same cases as TestRefPathMatchesDashboard.
  for (const kind of ['proof', 'record', 'comment'])
    expect(sourcePath({ ref: kind + ':x', title: '', proof_id: 'p' })).toBe('/proofs/p');
  const t = await mount(true, false, undefined, { answer: {
    ...answer,
    statements: [{ kind: 'fact', text: 'Not proved yet.', cites: [{ ref: 'proof:p', title: 'Primes', proof_id: 'p' }] }],
    evidence: [
      { ref: 'record:r', title: 'Lean check', proof_id: 'p' },
      { ref: 'proof:p', title: 'Primes', proof_id: 'p' },
    ],
  } });
  const evidence = all(t.root).find((n) => n.tag === 'section' && n.props.class === 'evidence')!;
  expect(textOf(evidence)).toBe('EvidencePrimes');
  expect(all(evidence).filter((n) => n.props.href === '/proofs/p')).toHaveLength(1);
});

it('omits internal record and comment citations while preserving study evidence', async () => {
  const t = await mount(true, false, undefined, { answer: {
    ...answer,
    statements: [{ kind: 'fact', text: 'The run was blocked.', cites: [
      { ref: 'record:r', title: 'hand_in', study_id: 's' },
      { ref: 'comment:c', title: 'internal comment', study_id: 's' },
    ] }],
    evidence: [fact],
  } });
  expect(textOf(t.root)).toContain('The run was blocked.');
  expect(textOf(t.root)).not.toContain('hand_in');
  expect(textOf(t.root)).not.toContain('internal comment');
  expect(all(t.root).some((n) => n.props.href === '/studies/s')).toBe(true);
});

it('keeps lesson backing facts without links to removed raw source panels', async () => {
  const t = await mount(true, false, undefined, { answer: {
    ...answer,
    statements: [{ kind: 'lesson', text: 'Repeat.', cites: [{
      ref: 'lesson:l', title: 'Replication', facts: [
        { ref: 'record:r', title: 'Recorded fact', study_id: 's' },
        { ref: 'comment:c', title: 'Comment fact', study_id: 's' },
      ],
    }] }],
  } });
  expect(textOf(t.root)).toContain('Recorded fact');
  expect(textOf(t.root)).toContain('Comment fact');
  expect(all(t.root).some((n) => String(n.props.href ?? '').includes('?cite='))).toBe(false);
  await t.click('Flag lesson');
  await t.click('Submit flag');
  expect(t.calls.some((c) => c.path === '/api/lessons/l/flag')).toBe(true);
});

it('follows cursors for older chats and messages and replaces revoked answers on refresh', async () => {
  let revoked = false;
  const pages = (path: string) => {
    if (path === '/api/lab/chats')
      return { chats: [{ id: 'c', title: 'First' }], next_cursor: 'chat-token' };
    if (path.endsWith('?cursor=chat-token'))
      return { chats: [{ id: 'older', title: 'Second' }], next_cursor: '' };
    if (path.endsWith('?cursor=msg-token'))
      return {
        messages: [{ id: 'q', agent_run_id: 'run', kind: 'question', body: 'Earlier question' }],
        next_cursor: '',
      };
    if (path.includes('/messages'))
      return {
        messages: [
          revoked
            ? {
                id: 'a',
                kind: 'failure',
                body: 'Answer unavailable.',
                statements: [],
                evidence: [],
              }
            : answer,
        ],
        next_cursor: 'msg-token',
      };
  };
  const t = await mount(false, false, pages);
  await t.click('Ask Aristotle');
  await t.click('Switch chat');
  await t.click('More chats');
  await t.click('Second');
  expect(textOf(t.root)).toContain('Measured.');
  await t.click('Earlier messages');
  expect(textOf(t.root)).toContain('Earlier question');
  revoked = true;
  await t.client.invalidateQueries({ queryKey: labKey('lab') });
  await settle();
  expect(textOf(t.root)).toContain('Answer unavailable.');
  expect(textOf(t.root)).not.toContain('Measured.');
  expect(textOf(t.root)).not.toContain('Replication');
});
it('offers a compact connection action when no machine is online', async () => {
  const t = await mount();
  t.client.setQueryData(keys.runtimes('lab'), []);
  await t.click('Ask Aristotle');
  await t.click('Select model');
  expect(textOf(t.root)).toContain('Connect machine');
  expect(textOf(t.root)).not.toContain('Connect a machine');
});
it('uses the owner Codex runtime without exposing other members models', async () => {
  const t = await mount();
  t.client.setQueryData(keys.runtimes('lab'), [
    { owner_id: 'me', harness: 'codex', status: 'online' },
    {
      owner_id: 'another',
      harness: 'claude',
      status: 'online',
      models: [{ value: 'private-model', label: 'Private model' }],
    },
  ]);
  await t.click('Ask Aristotle');
  await t.click('Select model');
  expect(textOf(t.root)).toContain('Codex');
  expect(textOf(t.root)).toContain('Default');
  expect(textOf(t.root)).not.toContain('Your machines · Select model');
  expect(textOf(t.root)).not.toContain('Private model');
  await t.click('Select model');
  (t.composer().props.onFocus as Function)();
  await settle();
  await t.tryDraft(starter);
  expect(t.calls.find((c) => c.path.endsWith('/questions'))?.body.harness).toBe('codex');
});
it('picks a harness without closing the menu, then a model with its description', async () => {
  const t = await mount();
  t.client.setQueryData(keys.runtimes('lab'), [
    { owner_id: 'me', harness: 'claude', status: 'online' },
    {
      owner_id: 'me',
      harness: 'codex',
      status: 'online',
      models: [{ value: 'gpt-x', label: 'GPT X', description: 'For long tasks' }],
    },
  ]);
  await t.click('Ask Aristotle');
  await t.click('Select model');
  expect(textOf(t.root)).toContain('Default (Recommended)');
  await t.click('Codex');
  expect(textOf(t.root)).toContain('For long tasks');
  await t.click('GPT X — For long tasks');
  expect(textOf(t.root)).not.toContain('For long tasks');
  (t.composer().props.onFocus as Function)();
  await settle();
  await t.tryDraft(starter);
  expect(t.calls.find((c) => c.path.endsWith('/questions'))?.body).toMatchObject({ harness: 'codex', model: 'gpt-x' });
});
it('searches a long model list, and asks with the one chosen', async () => {
  const t = await mount();
  t.client.setQueryData(keys.runtimes('lab'), [
    {
      owner_id: 'me',
      harness: 'opencode',
      status: 'online',
      models: Array.from({ length: 20 }, (_, i) => ({
        value: `openrouter/acme/m-${i}`,
        label: `OpenRouter/Acme ${i}`,
      })),
    },
  ]);
  await t.click('Ask Aristotle');
  await t.click('Select model');
  expect(textOf(t.root)).toContain('20 models');
  await t.click('Acme 7');
  expect(textOf(t.root)).not.toContain('20 models');
  (t.composer().props.onFocus as Function)();
  await settle();
  await t.tryDraft(starter);
  expect(t.calls.find((c) => c.path.endsWith('/questions'))?.body).toMatchObject({
    harness: 'opencode',
    model: 'openrouter/acme/m-7',
  });
});
it('offers canonical text and binary file records and excludes detached or mismatched attachments', () => {
  const card = { attachments: [{ id: 'file', record_key: 'c1', name: 'Protocol' }] } as Card;
  const row: StudyRecord = {
    id: 'r',
    card_id: 's',
    board_column: 'grounding',
    round: 0,
    role: 'server',
    agent_run_id: null,
    superseded_at: null,
    created_at: '2026-11-03',
    key: 'c1',
    kind: 'call',
    body: { server: 'attachments' },
    blob_key: '',
  };
  expect(labRecordTitle(row, card, 'lab')).toBe('File · Protocol');
  expect(labRecordTitle({ ...row, blob_key: 'lab/attachments/file.text' }, card, 'lab')).toBe(
    'File · Protocol',
  );
  expect(
    labRecordTitle({ ...row, blob_key: 'lab/coresearch-uploads/file.text' }, card, 'lab'),
  ).toBe('');
  expect(labRecordTitle({ ...row, key: 'c2' }, card, 'lab')).toBe('');
});

it('keeps waiting for the second question when the first fails out of order', async () => {
  const t = await mount(false, false, (path) =>
    path.includes('/messages')
      ? {
          messages: [
            { id: 'q1', kind: 'question', body: 'First' },
            { id: 'q2', kind: 'question', body: 'Second' },
            { id: 'f1', kind: 'failure', body: 'First failed' },
          ],
          next_cursor: '',
          pending: true,
        }
      : { chats: [{ id: 'chat', title: 'Overlapping questions' }], next_cursor: '' },
  );
  await t.click('Ask Aristotle');
  await t.click('Switch chat');
  await t.click('Overlapping questions');
  expect(textOf(t.root)).toContain('Working…');
  expect(all(t.root).some((n) => String(n.props.class).includes('run-status-spinner'))).toBe(true);
  expect(textOf(t.root)).not.toContain('Retry question');
});

it('places new chat in the menu header and deletes the selected chat', async () => {
  const pages = (path: string) => path.includes('/messages')
    ? { messages: [{ id: 'old', kind: 'question', body: 'Previous question', statements: [], evidence: [] }], next_cursor: '' }
    : { chats: [{ id: 'c', title: 'Previous chat' }], next_cursor: '' };
  const t = await mount(false, false, pages);
  await t.click('Ask Aristotle');
  await t.click('Switch chat');
  expect(all(t.root).some((n) => n.tag === 'button' && n.props['aria-label'] === 'New chat')).toBe(true);
  await t.click('Previous chat');
  expect(textOf(t.root)).toContain('Previous question');
  await t.click('Switch chat');
  await t.click('Delete Previous chat');
  expect(t.calls.find((c) => c.method === 'DELETE')?.path).toBe('/api/lab/chats/c');
  expect(textOf(t.root)).not.toContain('Previous question');
});

it('does not send a question while chat deletion is pending', async () => {
  const pages = (path: string) => path.includes('/messages')
    ? { messages: [], next_cursor: '' }
    : { chats: [{ id: 'c', title: 'Previous chat' }], next_cursor: '' };
  const t = await mount(false, false, pages);
  await t.click('Ask Aristotle');
  await t.click('Switch chat');
  await t.click('Previous chat');
  let finish!: () => void;
  const pending = new Promise<void>((resolve) => { finish = resolve; });
  const originalFetch = globalThis.fetch;
  vi.stubGlobal('fetch', async (path: string, opts: RequestInit) => {
    if (opts.method === 'DELETE') await pending;
    return originalFetch(path, opts);
  });
  await t.click('Switch chat');
  await t.click('Delete Previous chat');
  await t.tryDraft('A question during deletion');
  expect(t.calls.some((c) => c.path.endsWith('/questions'))).toBe(false);
  finish();
  await settle();
  expect(textOf(t.root)).not.toContain('Previous chat');
});


const manual = { title: 'Human title', context: '', deadline: null, card_id: null };
it('saves manual edits before a purpose-specific turn and preserves them offline', async () => {
  const save = vi.fn((turn: unknown) => api('POST', '/api/lab/chats/draft/questions', turn, undefined, { workspace: 'lab' }));
  const t = await mount(false, true, undefined, { draftChat: 'draft', manualDraft: manual, submitManualQuestion: save });
  await t.tryDraft('Refine this note');
  expect(save).toHaveBeenCalledOnce();
  const post = t.calls.find(c => c.path === '/api/lab/chats/draft/questions');
  expect(post?.body).toMatchObject({ user_request: 'Refine this note', current_draft: manual, harness: 'claude' });
  expect(post?.body.request_id).toMatch(/^[a-f0-9-]{36}$/);
  expect(textOf(t.root)).toContain('Your draft is saved');
  expect(t.composer().props.value).toBe('Refine this note');
  expect(t.calls.some(c => c.path === '/api/decisions/manual')).toBe(false);
  expect(t.calls.some(c => c.path === '/api/lab/chats' && c.method === 'GET')).toBe(false);
});
it('accepts only valid final proposals and never parses streamed or unknown output', async () => {
  const onManualProposal = vi.fn();
  const question = { id: 'q', agent_run_id: 'run', kind: 'question', body: 'Draft please', current_draft: manual, statements: [], evidence: [] };
  let proposal: unknown = { message: 'Proposal', draft: { ...manual, title: 'Suggested', unknown: true } };
  const pages = (path: string) => path.includes('/messages') ? { messages: [question, { id: 'a1', agent_run_id: 'run', kind: 'answer', body: '{title: stream}', proposal, statements: [], evidence: [] }], next_cursor: '', pending: false } : undefined;
  const t = await mount(false, false, pages, { draftChat: 'draft', manualDraft: manual,  onManualProposal });
  expect(onManualProposal).not.toHaveBeenCalled();
  expect(textOf(t.root)).not.toContain('{title: stream}');
  proposal = { message: 'A suggestion', draft: { ...manual, title: 'Suggested' } };
  // A real completion has a new immutable message identity.
  vi.stubGlobal('fetch', async () => new Response(JSON.stringify({ messages: [question, { id: 'a2', agent_run_id: 'run', kind: 'answer', body: '', proposal, statements: [], evidence: [] }], pending: false, next_cursor: '' })));
  await t.client.invalidateQueries({ queryKey: labKey('lab') }); await settle();
  expect(onManualProposal).toHaveBeenCalledWith(expect.objectContaining({ draft: { ...manual, title: 'Suggested' }, input: manual }));
  expect(textOf(t.root)).toContain('Proposal');
});
it('stops a draft question without restoring composer text and permits a fresh turn', async () => {
  let pending = true;
  const t = await mount(false, false, path => path.includes('/messages') ? { messages: [{ id: 'q', agent_run_id: 'run', kind: 'question', body: 'Previous question', current_draft: manual, statements: [], evidence: [] }], next_cursor: '', pending } : undefined, { draftChat: 'draft', manualDraft: manual,  });
  pending = false;
  await t.click('Stop drafting');
  expect(t.calls.some(c => c.path === '/api/lab/chats/draft/questions/q/cancel')).toBe(true);
  expect(t.composer().props.value).toBe('');
  expect(textOf(t.root)).toContain('Previous question');
  await t.tryDraft('A fresh question');
  expect(t.calls.some(c => c.path.endsWith('/questions') && c.body.user_request === 'A fresh question')).toBe(true);
});


it('does not replay an old proposal after the person cleared and saved its context then reloaded', async () => {
  let current = { ...manual };
  let messages: unknown[] = [];
  const autosave = vi.fn((value: any) => { current = value.draft; });
  const pages = (path: string) => path.includes('/messages') ? { messages, pending: false, next_cursor: '' } : undefined;
  const first = await mount(false, false, pages, { draftChat: 'draft', manualDraft: current,  onManualProposal: autosave });
  messages = [
    { id: 'q-old', agent_run_id: 'old', kind: 'question', body: 'Help', current_draft: manual, statements: [], evidence: [] },
    { id: 'a-old', agent_run_id: 'old', kind: 'answer', body: '', proposal: { message: 'Proposed context', draft: { ...manual, context: 'AI context' } }, statements: [], evidence: [] },
  ];
  await first.client.invalidateQueries({ queryKey: labKey('lab') }); await settle();
  expect(current.context).toBe('AI context');
  current = { ...current, context: '' }; autosave.mockClear();
  await mount(false, false, pages, { draftChat: 'draft', manualDraft: current, appliedMessageId: 'a-old', onManualProposal: autosave });
  expect(autosave).not.toHaveBeenCalled();
  expect(current.context).toBe('');
});

it('recovers an unapplied completion that finished while the draft view was unmounted', async () => {
  const apply = vi.fn();
  const pages = (path: string) => path.includes('/messages') ? {
    messages: [
      { id: 'q-away', agent_run_id: 'away', kind: 'question', body: 'Draft while away', current_draft: manual, statements: [], evidence: [] },
      { id: 'a-away', agent_run_id: 'away', kind: 'answer', body: '', proposal: { message: 'Finished while away', draft: { ...manual, context: 'Recovered proposal' } }, statements: [], evidence: [] },
    ], pending: false, next_cursor: '',
  } : undefined;
  await mount(false, false, pages, { draftChat: 'draft', manualDraft: manual, onManualProposal: apply });
  expect(apply).toHaveBeenCalledWith(expect.objectContaining({ draft: { ...manual, context: 'Recovered proposal' } }));
});

it('recovers the newest unapplied proposal across a page boundary using its frozen question', async () => {
  const apply = vi.fn();
  const base = { ...manual, context: 'Frozen input' };
  const latest = { id: 'a-new', agent_run_id: 'new', kind: 'answer', body: '', proposal: { message: 'New proposal', draft: { ...base, context: 'New context' } }, statements: [], evidence: [] };
  const pages = (path: string) => path.endsWith('?cursor=older')
    ? { messages: [{ id: 'a-old', agent_run_id: 'old', kind: 'answer', body: '', proposal: { message: 'Old', draft: manual }, statements: [], evidence: [] }, { id: 'q-new', agent_run_id: 'new', kind: 'question', body: 'New question', current_draft: base, statements: [], evidence: [] }], next_cursor: '', pending: false }
    : path.includes('/messages') ? { messages: [latest], next_cursor: 'older', pending: false } : undefined;
  const t = await mount(false, false, pages, { draftChat: 'draft', manualDraft: manual, appliedMessageId: 'a-old', onManualProposal: apply });
  await settle();
  expect(t.calls.some(c => c.path.endsWith('?cursor=older'))).toBe(true);
  expect(apply).toHaveBeenCalledExactlyOnceWith({ messageId: 'a-new', draft: latest.proposal.draft, input: base });
  await t.client.invalidateQueries({ queryKey: labKey('lab') }); await settle();
  expect(apply).toHaveBeenCalledTimes(1);
});
it('does not replay older proposals when the applied answer is paged past', async () => {
  const apply = vi.fn();
  const pair = (id: string) => [
    { id: 'q-' + id, agent_run_id: id, kind: 'question', body: id, current_draft: manual, statements: [], evidence: [] },
    { id, agent_run_id: id, kind: 'answer', body: '', proposal: { message: id, draft: { ...manual, context: id } }, statements: [], evidence: [] },
  ];
  const pages = (path: string) => path.endsWith('?cursor=older') ? { messages: pair('old'), next_cursor: '', pending: false } : path.includes('/messages') ? { messages: pair('applied'), next_cursor: 'older', pending: false } : undefined;
  const t = await mount(false, false, pages, { draftChat: 'draft', manualDraft: manual, appliedMessageId: 'applied', onManualProposal: apply });
  expect(apply).not.toHaveBeenCalled();
  await t.click('Earlier messages');
  expect(textOf(t.root)).toContain('old');
  expect(apply).not.toHaveBeenCalled();
});

it.each([false, true])('matches interleaved answers to their actual question (paged=%s) across pending marker and reload', async paged => {
  const input = { ...manual, context: 'A' };
  let current: ManualDecisionDraft = { ...manual, context: 'B' };
  const q1 = { id: 'q1', agent_run_id: 'run1', kind: 'question', body: 'First', current_draft: input, statements: [], evidence: [] };
  const q2 = { id: 'q2', agent_run_id: 'run2', kind: 'question', body: 'Second', current_draft: current, statements: [], evidence: [] };
  const answer = { id: 'a1', agent_run_id: 'run1', kind: 'answer', body: '', proposal: { message: 'First answer', draft: { ...input, context: 'AI A' } }, statements: [], evidence: [] };
  const pages = (path: string) => path.endsWith('?cursor=older') ? { messages: [q1], next_cursor: '', pending: true } : path.includes('/messages') ? { messages: paged ? [q2, answer] : [q1, q2, answer], next_cursor: paged ? 'older' : '', pending: true } : undefined;
  const apply = vi.fn((value: any) => { current = mergeManualDecisionDraft(current, value.draft, value.input); });
  const t = await mount(false, false, pages, { draftChat: 'draft', manualDraft: current, onManualProposal: apply });
  await settle();
  expect(apply).toHaveBeenCalledExactlyOnceWith({ messageId: 'a1', draft: answer.proposal.draft, input });
  expect(current.context).toBe('B');
  // Marker PUT remains pending while newer human edits and history refresh occur.
  current.context = 'Human after proposal';
  await t.client.invalidateQueries({ queryKey: labKey('lab') }); await settle();
  expect(apply).toHaveBeenCalledTimes(1);
  await mount(false, false, pages, { draftChat: 'draft', manualDraft: current, appliedMessageId: 'a1', onManualProposal: apply });
  expect(apply).toHaveBeenCalledTimes(1);
  expect(current.context).toBe('Human after proposal');
});

it('keeps an uncorrelated legacy proposal visible without guessing its frozen input', async () => {
  const apply = vi.fn();
  const pages = (path: string) => path.includes('/messages') ? { messages: [
    { id: 'q', kind: 'question', current_draft: manual, body: 'Help', statements: [], evidence: [] },
    { id: 'a', kind: 'answer', proposal: { message: 'Legacy proposal', draft: manual }, body: '', statements: [], evidence: [] },
  ], next_cursor: '', pending: false } : undefined;
  const t = await mount(false, false, pages, { draftChat: 'draft', manualDraft: manual, onManualProposal: apply });
  expect(apply).not.toHaveBeenCalled();
  expect(textOf(t.root)).toContain('Legacy proposal');
});

it('lists only the harnesses whose runtime is available, by registry name', async () => {
  const t = await mount(false, false, undefined, {
    runtimes: [
      { owner_id: 'me', harness: 'claude', status: 'online' },
      { owner_id: 'me', harness: 'kimi', status: 'online' },
      { owner_id: 'me', harness: 'qwen', status: 'offline' },
      { owner_id: 'me', harness: 'devin', status: 'online', unhealthy_reason: 'sign_in' },
      { owner_id: 'other', harness: 'codex', status: 'online' },
    ],
  });
  await t.click('Ask Aristotle');
  const model = all(t.root).find((n) => n.tag === 'button' && /model/i.test(String(n.props['aria-label'] ?? '')));
  (model!.props.onClick as Function)({ currentTarget: model });
  await settle();
  const rows = all(t.root).filter((n) => String(n.props.class ?? '').includes('model-name'));
  expect(rows.slice(0, 2).map((n) => textOf(n).trim())).toEqual(['Claude Code', 'Kimi Code']);
  expect(textOf(t.root)).not.toMatch(/Qwen|Devin|Codex/);
});
