import { afterEach, expect, it, vi } from 'vitest';
import { createRenderer, defineComponent, h, nextTick } from 'vue';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import AgentRunCard from './AgentRunCard.vue';
vi.mock('../../ui/RecordedMarkdown.vue', async () => {
  const { h } = await import('vue');
  return {
    __esModule: true,
    default: {
      props: ['content'],
      setup: (p: { content: string }) => () =>
        h('div', { class: 'recorded-markdown-stub' }, p.content),
    },
  };
});
vi.mock('../../ui/Modal.vue', async () => {
  const { h } = await import('vue');
  return {
    default: {
      setup:
        (_: unknown, { slots }: { slots: { default?: () => unknown } }) =>
        () =>
          h('div', { role: 'dialog' }, slots.default?.() as never),
    },
  };
});
import type {
  AgentDefinition,
  AgentRun,
  Comment,
  RunMessage,
  Runtime,
  StandingItem,
  StudyRecord,
} from '../../api/types';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import { all, node, textOf } from '../../../../../tests/daemon-tree';

// The live RunTurn spinner uses v-show, which needs an element style object.
const { createApp: createTreeApp } = createRenderer<
  ReturnType<typeof node>,
  ReturnType<typeof node>
>({
  createElement: (tag) => Object.assign(node(tag), { style: {} }),
  createText: (text) => node('#text', text),
  createComment: () => node('#comment'),
  setText: (n, text) => (n.text = text),
  setElementText: (n, text) => {
    n.children = [];
    n.text = text;
  },
  insert(child, parent, anchor) {
    child.parent?.children.splice(child.parent.children.indexOf(child), 1);
    child.parent = parent;
    const index = anchor ? parent.children.indexOf(anchor) : -1;
    if (index < 0) parent.children.push(child);
    else parent.children.splice(index, 0, child);
  },
  remove(child) {
    child.parent?.children.splice(child.parent.children.indexOf(child), 1);
    child.parent = null;
  },
  parentNode: (n) => n.parent,
  nextSibling: (n) => n.parent?.children[n.parent.children.indexOf(n) + 1] ?? null,
  patchProp: (n, key, _prev, next) => (n.props[key] = next),
});

const disposals: (() => void)[] = [];
afterEach(() => {
  disposals.splice(0).forEach((dispose) => dispose());
  workspaceId.value = '';
  vi.unstubAllGlobals();
});
const run: AgentRun = {
  id: 'run-1',
  workspace_id: 'w',
  card_id: 'c',
  responsible_user_id: 'u',
  board_column: 'grounding',
  round: 1,
  role: 'leader',
  harness: 'claude',
  status: 'completed',
  queue_reason: null,
  runtime_id: null,
  dispatched_at: null,
  started_at: null,
  completed_at: null,
  attempt: 1,
  max_attempts: 1,
  model: 'Recorded model',
  error: '',
  failure_reason: null,
  cost_usd: 0,
  created_at: '2026-11-03T10:00:00Z',
  handoff_note: '',
  agent_id: 'a',
  agent_name: 'Ada',
  assignment: '',
  latest_text: '',
  answer: 'A **three-line** preview.',
  last_activity_at: null,
};
const visibleAgent: AgentDefinition = {
  id: 'a',
  workspace_id: 'w',
  name: 'Ada',
  avatar_url: 'emoji:🐸',
  description: '',
  instructions: '',
  harness: 'claude',
  model: '',
  visibility: 'workspace',
  owner_id: 'u',
  stage: '',
  laboratory: '',
  runtime_id: null,
  archived_at: null,
  created_at: '',
  updated_at: '',
};
function setup(
  extra: Partial<AgentRun> = {},
  runtime: Runtime | null = null,
  replies: Comment[] = [],
  overrides?: unknown[],
  agent: AgentDefinition | null = visibleAgent,
  standing?: StandingItem[],
  outputs?: StudyRecord[],
) {
  vi.stubGlobal('window', { addEventListener() {}, removeEventListener() {} });
  workspaceId.value = 'w';
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  client.setQueryData(keys.members('w'), [{ user_id: 'u', name: 'Owner' }]);
  client.setQueryData(['ws', 'w', 'run-reactions', 'c', 'run-1'], []);
  client.setQueryData(keys.card('w', 'c'), {
    id: 'c',
    machine_label: 'Bench',
    machine_notice: 'The study machine needs attention.',
  });
  const merged = { ...run, ...extra };
  if (standing)
    client.setQueryData(
      [...keys.recordsAll('w', 'c'), 'standing', merged.board_column, merged.round],
      standing,
    );
  if (outputs) client.setQueryData([...keys.recordsAll('w', 'c'), 'kind', 'output'], outputs);
  const messages: RunMessage[] = [
    {
      agent_run_id: 'run-1',
      attempt: 1,
      seq: 1,
      type: 'tool_use',
      tool: 'Bash',
      content: { id: 'tool-1', input: { command: 'printf recorded' } },
      created_at: run.created_at,
    },
    {
      agent_run_id: 'run-1',
      attempt: 1,
      seq: 2,
      type: 'tool_result',
      tool: '',
      content: { tool_use_id: 'tool-1', content: 'Full recorded transcript.' },
      created_at: run.created_at,
    },
  ];
  const fetch = vi.fn(async (path: string, _init?: RequestInit) =>
    path.includes('/standing')
      ? Response.json({ error: 'unavailable' }, { status: 500 })
      : Response.json(overrides ?? messages),
  );
  vi.stubGlobal('fetch', fetch);
  const cancelled: string[] = [];
  const opened: string[] = [];
  const root = node('root');
  const app = createTreeApp({
    render: () =>
      h(AgentRunCard, {
        run: { ...run, ...extra },
        agent,
        study: 'Study',
        position: 1,
        studyId: 'c',
        runtime,
        replies,
        authorId: 'u',
        onCancelComment: (id: string) => cancelled.push(id),
        onOpenOutput: (key: string) => opened.push(key),
      }),
  });
  app.component(
    'RouterLink',
    defineComponent({
      props: { to: { type: String, required: true }, ariaLabel: String },
      setup:
        (props, { slots }) =>
        () =>
          h('a', { href: props.to, 'aria-label': props.ariaLabel }, slots.default?.()),
    }),
  );
  app.use(VueQueryPlugin, { queryClient: client });
  app.mount(root);
  disposals.push(() => {
    app.unmount();
    client.clear();
  });
  const header = () =>
    all(root).find((n) => n.tag === 'button' && n.props['aria-expanded'] !== undefined)!;
  const clickHeader = async () => {
    expect(header(), textOf(root)).toBeTruthy();
    (header().props.onClick as () => void)();
    await nextTick();
  };
  return { root, client, fetch, cancelled, opened, header, clickHeader };
}
it('links the agent avatar to its profile when the run has an agent', async () => {
  const { root } = setup();
  await nextTick();
  const link = all(root).find((n) => n.tag === 'a' && n.props.href === '/agents/a');
  expect(link?.props['aria-label']).toBe('Open Ada’s agent details');
});
it('does not link an avatar for a legacy or deleted agent', async () => {
  const { root } = setup({ agent_id: null });
  await nextTick();
  expect(all(root).some((n) => n.tag === 'a' && String(n.props.href).startsWith('/agents/'))).toBe(
    false,
  );
});
it('shows the configured agent avatar and does not link an inaccessible agent', async () => {
  const visible = setup();
  await nextTick();
  expect(textOf(visible.root)).toContain('🐸');
  const inaccessible = setup({}, null, [], undefined, null);
  await nextTick();
  expect(all(inaccessible.root).some((n) => n.tag === 'a' && n.props.href === '/agents/a')).toBe(
    false,
  );
  expect(textOf(inaccessible.root)).toContain('Ada');
  const wrongAgent = setup({}, null, [], undefined, { ...visibleAgent, id: 'other' });
  await nextTick();
  expect(all(wrongAgent.root).some((n) => n.tag === 'a' && n.props.href === '/agents/a')).toBe(
    false,
  );
});
it('lets the author remove a reply and uses the round send control', async () => {
  const item: Comment = {
    id: 'reply',
    workspace_id: 'w',
    card_id: 'c',
    author_id: 'u',
    body: 'Hello',
    created_at: run.created_at,
    delivery: null,
  };
  const { root, cancelled } = setup({}, null, [item]);
  await nextTick();
  const remove = all(root).find((n) => n.props['aria-label'] === 'Remove comment')!;
  expect(remove).toBeTruthy();
  (remove.props.onClick as () => void)();
  expect(cancelled).toEqual(['reply']);
  const send = all(root).find((n) => n.props['aria-label'] === 'Send reply to Ada')!;
  expect(String(send.props.class)).toContain('round-send');
});
it('does not offer removal for another member’s reply', async () => {
  const item: Comment = {
    id: 'reply',
    workspace_id: 'w',
    card_id: 'c',
    author_id: 'other',
    body: 'Hello',
    created_at: run.created_at,
    delivery: null,
  };
  const { root } = setup({}, null, [item]);
  await nextTick();
  expect(all(root).some((n) => n.props['aria-label'] === 'Remove comment')).toBe(false);
});
it('explains that a saved file reply is pending delivery in an eligible run', async () => {
  const item: Comment = {
    id: 'file-reply',
    workspace_id: 'w',
    card_id: 'c',
    author_id: 'u',
    body: '',
    created_at: run.created_at,
    delivery: null,
    attachments: [{ id: 'a', name: 'photo.png', content_type: 'image/png', size_bytes: 2 }],
  };
  const { root } = setup({ status: 'completed' }, null, [item]);
  await nextTick();
  expect(textOf(root)).toContain('Saved · files are pending delivery in an eligible run');
});
it('keeps the final answer visible and opens its transcript separately', async () => {
  const { root, fetch } = setup();
  await nextTick();
  expect(textOf(root)).toContain('A **three-line** preview.');
  expect(all(root).some((n) => n.props.class === 'agent-turn')).toBe(false);
  const log = all(root).find((n) => n.props['aria-label'] === 'Open full log')!;
  (log.props.onClick as () => void)();
  await vi.waitFor(() => expect(textOf(root)).toContain('Full recorded transcript.'));
  expect(textOf(root)).toContain('Run finished');
  expect(fetch.mock.calls.map(([path]) => path)).toEqual([
    '/api/agent-runs/run-1/messages?after_attempt=0&after=0',
  ]);
  const close = all(root).find((n) => n.props['aria-label'] === 'Close full log')!;
  (close.props.onClick as () => void)();
  await nextTick();
  expect(all(root).some((n) => n.props.class === 'agent-turn')).toBe(false);
});
it('labels a completed rerun with a failed script and displays its recorded error', async () => {
  const { root } = setup(
    { kind: 'rerun', status: 'completed', answer: '' },
    null,
    [],
    [
      {
        agent_run_id: run.id,
        body: { steps: [{ of: 'r28', exit_status: 1, stderr: 'FileNotFoundError: data.csv' }] },
      },
    ],
  );
  await vi.waitFor(() => expect(textOf(root)).toContain('Replay failed'));
  const log = all(root).find((n) => n.props['aria-label'] === 'Open full log')!;
  (log.props.onClick as () => void)();
  await nextTick();
  expect(textOf(root)).toContain('Script r28 · Exit status 1');
  expect(textOf(root)).toContain('FileNotFoundError: data.csv');
});
it('names a Lean check in a rerun log and displays why it was rejected', async () => {
  const { root } = setup(
    { kind: 'rerun', status: 'completed', answer: '' },
    null,
    [],
    [
      {
        agent_run_id: run.id,
        body: {
          steps: [
            { of: 'r28', exit_status: 0 },
            { of: 'r29', exit_status: 1, stderr: 'bad is unfinished: it uses sorry.', lean: true },
          ],
        },
      },
    ],
  );
  await vi.waitFor(() => expect(textOf(root)).toContain('Replay failed'));
  const log = all(root).find((n) => n.props['aria-label'] === 'Open full log')!;
  (log.props.onClick as () => void)();
  await nextTick();
  expect(textOf(root)).toContain('Script r28 · Exit status 0');
  expect(textOf(root)).toContain('Lean check r29 · Exit status 1');
  expect(textOf(root)).toContain('bad is unfinished: it uses sorry.');
});
it('adds a reaction without opening the full log', async () => {
  const { root, fetch } = setup();
  const control = all(root).find((n) => n.props['aria-label'] === 'Add run reaction')!;
  (control.props.onClick as () => void)();
  await nextTick();
  const emoji = all(root).find((n) => n.tag === 'button' && n.props['aria-label'] === '👍')!;
  (emoji.props.onClick as () => void)();
  await vi.waitFor(() => expect(fetch).toHaveBeenCalled());
  expect(fetch.mock.calls[0]?.[0]).toBe('/api/cards/c/runs/run-1/reactions');
  expect(all(root).some((n) => n.props.class === 'agent-turn')).toBe(false);
});
it.each(['running', 'dispatched'] as const)(
  'shows a working indicator while the run is %s',
  async (status) => {
    const { root } = setup({ status });
    await nextTick();
    expect(textOf(root)).toContain('Working…');
    expect(all(root).some((n) => String(n.props.class).includes('live-dot'))).toBe(true);
    expect(all(root).some((n) => String(n.props.class).includes('run-status-spinner'))).toBe(true);
  },
);
it.each(['queued', 'completed', 'failed', 'cancelled'] as const)(
  'does not show a working spinner when the run is %s',
  async (status) => {
    const { root } = setup({ status });
    await nextTick();
    expect(all(root).some((n) => String(n.props.class).includes('run-status-spinner'))).toBe(false);
  },
);
it('omits the run environment while retaining machine notices', async () => {
  const { root } = setup({ machine_name: 'Old bench', machine_owner_id: 'u' });
  await nextTick();
  expect(textOf(root)).not.toContain('Old bench (Owner)');
  expect(all(root).some((n) => n.props['aria-label'] === 'Run environment')).toBe(false);
  expect(textOf(root)).not.toContain('Runs on: Bench');
  expect(textOf(root)).toContain('The study machine needs attention.');
});
it('sends a reply as a comment without starting a follow-up run', async () => {
  const { root, fetch } = setup();
  const field = all(root).find(
    (n) => n.tag === 'textarea' && n.props['aria-label'] === 'Reply to Ada',
  )!;
  expect(field).toBeTruthy();
  (field.props.onInput as (event: unknown) => void)({ target: { value: 'Please check this.' } });
  await nextTick();
  const form = all(root).find((n) => n.tag === 'form' && n.props['aria-label'] === 'Reply to Ada')!;
  (form.props.onSubmit as (event: { preventDefault(): void }) => void)({ preventDefault() {} });
  await vi.waitFor(() => expect(fetch).toHaveBeenCalled());
  const [path, options] = fetch.mock.calls.find(([url]) =>
    url.endsWith('/comments'),
  ) as unknown as [string, RequestInit];
  expect(path).toContain('/api/cards/c/comments');
  expect(JSON.parse(options.body as string)).toEqual({
    body: 'Please check this.',
    target_run_id: 'run-1',
  });
  expect(
    fetch.mock.calls.filter(([, init]) => init?.method === 'POST').map(([url]) => url),
  ).toEqual(['/api/cards/c/comments']);
  expect(textOf(root)).not.toContain('Waiting for an eligible agent run');
});

it('explains when a running Codex cannot receive live input', async () => {
  const { root } = setup({ status: 'running', harness: 'codex' });
  const field = all(root).find(
    (n) => n.tag === 'textarea' && n.props['aria-label'] === 'Reply to Ada',
  )!;
  (field.props.onInput as (event: unknown) => void)({ target: { value: 'Please check this.' } });
  await nextTick();
  expect(textOf(root)).toContain('Codex cannot receive replies during this run');
});

it.each(['study', 'proof'])('names the %s that keeps a reply', async (kind) => {
  const type = async (root: ReturnType<typeof node>) => {
    const field = all(root).find(
      (n) => n.tag === 'textarea' && n.props['aria-label'] === 'Reply to Ada',
    )!;
    (field.props.onInput as (event: unknown) => void)({ target: { value: 'Check this.' } });
    await nextTick();
  };
  const done = setup();
  done.client.setQueryData(keys.card('w', 'c'), { id: 'c', kind });
  await type(done.root);
  expect(textOf(done.root)).toContain(`This reply will be saved as a ${kind} comment.`);
  const codex = setup({ status: 'running', harness: 'codex' });
  codex.client.setQueryData(keys.card('w', 'c'), { id: 'c', kind });
  await type(codex.root);
  expect(textOf(codex.root)).toContain(`the reply is saved as a ${kind} comment.`);
});

it.each([
  ['study', 'Replay finished. See Study Review for the validation outcome.'],
  ['proof', 'Recheck finished. The proof’s page shows its outcome.'],
])('says where a %s shows what its finished rerun found', async (kind, line) => {
  const { root, client } = setup({ kind: 'rerun', answer: '' }, null, [], [
    { agent_run_id: run.id, body: { steps: [] } },
  ]);
  client.setQueryData(keys.card('w', 'c'), { id: 'c', kind });
  await vi.waitFor(() => expect(textOf(root)).toContain(line));
});

// Stopping a recheck would only queue it again.
it.each([
  ['study', 'rerun', true],
  ['proof', 'role', true],
  ['proof', 'rerun', false],
])('lets a person stop a %s’s %s run: %s', async (card, kind, may) => {
  const { root, client } = setup({ kind, answer: '', status: 'running' });
  client.setQueryData(keys.card('w', 'c'), { id: 'c', kind: card });
  await nextTick();
  expect(all(root).some((n) => n.props.title === 'Stop run')).toBe(may);
});

it('does not treat a truncated interim excerpt as the final answer', async () => {
  const { root } = setup({
    answer: '',
    status: 'cancelled',
    latest_text: '{"answer":"A useful finding.\\n\\nAnother incomplete',
  });
  await nextTick();
  expect(textOf(root)).not.toContain('A useful finding. Another incomplete');
  expect(textOf(root)).not.toContain('{"answer"');
});

it('does not expose a structured excerpt when its answer is not available', async () => {
  const { root } = setup({
    answer: '',
    status: 'cancelled',
    latest_text: '{"status":"done","papers":[',
  });
  await nextTick();
  expect(textOf(root)).not.toContain('{"status"');
});

it('shows a final report separately from its full log and offers per-run stop', async () => {
  const { root } = setup({
    status: 'completed',
    answer: 'Final **answer** with [source](https://example.org).',
  });
  await nextTick();
  expect(all(root).some((n) => n.props['aria-label'] === 'Open full log')).toBe(true);
  expect(all(root).some((n) => n.props.class === 'agent-turn')).toBe(false);
  const log = all(root).find((n) => n.props['aria-label'] === 'Open full log')!;
  (log.props.onClick as () => void)();
  await nextTick();
  expect(all(root).some((n) => n.props.class === 'agent-turn')).toBe(true);
  const running = setup({ id: 'active-run', status: 'running' });
  await nextTick();
  expect(all(running.root).some((n) => n.props['aria-label'] === 'Stop Ada run')).toBe(true);
});

it('cancels only the selected active run from its card', async () => {
  const { root, fetch } = setup({ id: 'run-1', status: 'running' });
  const stop = all(root).find((n) => n.props['aria-label'] === 'Stop Ada run')!;
  expect(stop).toBeTruthy();
  (stop.props.onClick as () => void)();
  await vi.waitFor(() =>
    expect(
      fetch.mock.calls.some(
        ([path, init]) => path === '/api/agent-runs/run-1/cancel' && init?.method === 'POST',
      ),
    ).toBe(true),
  );
  expect(fetch.mock.calls.some(([path]) => path.includes('/cards/c/stop'))).toBe(false);
});

it('allows a file-only reply attached to this run', async () => {
  class UploadRequest {
    upload: { onprogress?: (e: unknown) => void } = {};
    status = 200;
    responseText = JSON.stringify({ id: 'attachment-1', name: 'photo.png', size_bytes: 2 });
    onload?: () => void;
    open() {}
    setRequestHeader() {}
    send() {
      queueMicrotask(() => this.onload?.());
    }
  }
  vi.stubGlobal('XMLHttpRequest', UploadRequest);
  const { root, fetch } = setup();
  const picker = all(root).find((n) => n.tag === 'input' && n.props.type === 'file')!;
  expect(picker).toBeTruthy();
  (picker.props.onChange as (e: unknown) => void)({
    target: { files: [new File(['hi'], 'photo.png')], value: '' },
  });
  await vi.waitFor(() => expect(textOf(root)).toContain('photo.png'));
  const form = all(root).find((n) => n.tag === 'form' && n.props['aria-label'] === 'Reply to Ada')!;
  (form.props.onSubmit as (e: { preventDefault(): void }) => void)({ preventDefault() {} });
  await vi.waitFor(() =>
    expect(fetch.mock.calls.some(([url]) => url === '/api/cards/c/comments')).toBe(true),
  );
  const [, init] = fetch.mock.calls.find(([url]) => url === '/api/cards/c/comments')!;
  expect(JSON.parse(String(init?.body))).toEqual({
    body: '',
    target_run_id: 'run-1',
    attachment_ids: ['attachment-1'],
  });
});

it('does not send a reply while a file upload is pending and allows removal', async () => {
  class PendingUpload {
    upload = {};
    open() {}
    setRequestHeader() {}
    send() {}
  }
  vi.stubGlobal('XMLHttpRequest', PendingUpload);
  const { root, fetch } = setup();
  const picker = all(root).find((n) => n.tag === 'input' && n.props.type === 'file')!;
  (picker.props.onChange as (e: unknown) => void)({
    target: { files: [new File(['hi'], 'pending.png')], value: '' },
  });
  await nextTick();
  const send = all(root).find((n) => n.props['aria-label'] === 'Send reply to Ada')!;
  expect(send.props.disabled).toBe(true);
  const form = all(root).find((n) => n.tag === 'form' && n.props['aria-label'] === 'Reply to Ada')!;
  (form.props.onSubmit as (e: { preventDefault(): void }) => void)({ preventDefault() {} });
  expect(fetch.mock.calls.some(([url]) => url === '/api/cards/c/comments')).toBe(false);
  const remove = all(root).find((n) => n.props['aria-label'] === 'Remove pending.png')!;
  (remove.props.onClick as () => void)();
  await nextTick();
  expect(textOf(root)).not.toContain('pending.png');
});

it('offers stop for a queued run without stopping the study', async () => {
  const { root } = setup({ status: 'queued' });
  expect(all(root).some((n) => n.props['aria-label'] === 'Stop Ada run')).toBe(true);
});

it('does not label an interim text as the final message when no accepted answer exists', async () => {
  const { root } = setup({ status: 'completed', answer: '', latest_text: 'intermediate thought' });
  await vi.waitFor(() => expect(textOf(root)).toContain('Final message unavailable'));
  expect(textOf(root)).not.toContain('Full recorded transcript.');
  expect(textOf(root)).not.toContain('intermediate thought');
});

it('says what a finished report run wrote instead of a missing final message', async () => {
  const { root } = setup({
    status: 'completed',
    role: 'reporter',
    kind: 'report',
    answer: '',
    hand_in: { status: 'done', reason: null, concepts: [{}, {}], facts: [{}, {}, {}], links: [{}] },
  });
  await vi.waitFor(() => expect(textOf(root)).toContain('Wrote the study report'));
  expect(textOf(root)).toContain('2 concepts, 3 facts and 1 link');
  expect(textOf(root)).not.toContain('Final message unavailable');
  const open = all(root).find((n) => n.props.href === '/decisions/report/c');
  expect(open && textOf(open)).toBe('Open the report');
});

it('shows the report summary instead of the Codex structured output', async () => {
  const raw = '{"concepts":[{"key":"sleep"}],"facts":[],"links":[]}';
  const { root, fetch } = setup(
    {
      status: 'completed',
      role: 'reporter',
      kind: 'report',
      harness: 'codex',
      answer: '',
      hand_in: { status: 'done', concepts: [{}], facts: [], links: [] },
    },
    null,
    [],
    [
      {
        agent_run_id: 'run-1',
        attempt: 1,
        seq: 1,
        type: 'text',
        tool: '',
        content: raw,
        created_at: run.created_at,
      },
    ],
  );
  await vi.waitFor(() => expect(fetch).toHaveBeenCalled());
  await new Promise((resolve) => setTimeout(resolve, 100));
  expect(textOf(root)).toContain('1 concept, 0 facts and 0 links');
  expect(textOf(root)).not.toContain(raw);
  expect(textOf(root)).toContain('Open the report');
});

it('says why a report run could not write the report', async () => {
  const { root } = setup({
    status: 'completed',
    role: 'reporter',
    kind: 'report',
    answer: '',
    hand_in: { status: 'could_not_do', reason: 'The study has no records yet.' },
  });
  await vi.waitFor(() =>
    expect(textOf(root)).toContain(
      "Couldn't write the study report: The study has no records yet.",
    ),
  );
  expect(textOf(root)).not.toContain('Final message unavailable');
});

it('keeps the answer expanded with no model name or fold control', async () => {
  const { root } = setup({ answer: 'Final **answer**', model: 'Secret model' });
  await nextTick();
  expect(textOf(root)).toContain('Final **answer**');
  expect(textOf(root)).not.toContain('Secret model');
  expect(
    all(root).some(
      (n) =>
        n.props['aria-expanded'] !== undefined && String(n.props['aria-label']).includes('Run 1'),
    ),
  ).toBe(false);
});

function textMessage(
  seq: number,
  type: RunMessage['type'],
  tool: string,
  content: unknown,
): RunMessage {
  return {
    agent_run_id: 'run-1',
    attempt: 1,
    seq,
    type,
    tool,
    content,
    created_at: run.created_at,
  };
}
it('shows an explicit terminal output marker instead of earlier text', async () => {
  const { root } = setup(
    { answer: '', harness: 'claude' },
    null,
    [],
    [
      textMessage(1, 'text', '', 'interim'),
      textMessage(2, 'status', 'lykeion.final_output', { text: 'Authoritative terminal result' }),
    ],
  );
  await vi.waitFor(() => expect(textOf(root)).toContain('Authoritative terminal result'));
  expect(textOf(root)).not.toContain('interim');
});
it('recovers old completed Codex final text but not Claude interim text', async () => {
  const messages = [
    textMessage(1, 'text', '', 'first'),
    textMessage(2, 'text', '', 'actual Codex final'),
  ];
  const codex = setup({ answer: '', harness: 'codex' }, null, [], messages);
  await vi.waitFor(() => expect(textOf(codex.root)).toContain('actual Codex final'));
  const claude = setup({ answer: '', harness: 'claude' }, null, [], messages);
  await vi.waitFor(() => expect(textOf(claude.root)).toContain('Final message unavailable'));
  expect(textOf(claude.root)).not.toContain('actual Codex final');
});

const grounding = {
  status: 'done',
  finding: 'Mice show X.',
  papers: [
    { id: '10.1000/a', why: 'Direct test' },
    { id: '10.1000/b', why: '' },
  ],
};
const items: StandingItem[] = [
  { kind: 'paper', id: '10.1000/a', text: 'Direct test', round: 1, title: 'A title', year: 2013 },
  { kind: 'paper', id: '10.1000/b', round: 1 },
];
const card = (hand_in: Record<string, unknown>, extra: Partial<AgentRun> = {}, standing = items) =>
  setup(
    { hand_in, answer: 'The full message.', ...extra },
    null,
    [],
    undefined,
    visibleAgent,
    standing,
  );
const fold = (root: ReturnType<typeof node>) =>
  all(root).find((n) => n.tag === 'button' && textOf(n).endsWith('the full message'));
const stub = (root: ReturnType<typeof node>) =>
  all(root).some((n) => String(n.props.class).includes('recorded-markdown-stub'));

it('shows the finding, a numbered source list and a folded message', async () => {
  const { root } = card(grounding);
  await vi.waitFor(() => expect(textOf(root)).toContain('Mice show X.'));
  expect(textOf(root)).toContain('Sources · 2');
  expect(all(root).filter((n) => n.tag === 'li')).toHaveLength(2);
  const link = all(root).find(
    (n) => n.tag === 'a' && n.props.href === 'https://doi.org/10.1000/a',
  )!;
  expect(link.props['aria-label']).toBe('A title, DOI, opens in a new tab');
  expect(link.props.target).toBe('_blank');
  expect(link.props.rel).toBe('noopener noreferrer');
  expect(textOf(root)).toContain('2013');
  const button = fold(root)!;
  expect(button.props['aria-expanded']).toBe(false);
  expect(button.props['aria-controls']).toBeTruthy();
  expect(all(root).filter((n) => n.props.id === button.props['aria-controls'])).toHaveLength(1);
  expect(textOf(button)).toBe('Read the full message');
  expect(stub(root)).toBe(false);
  (button.props.onClick as () => void)();
  await vi.waitFor(() => expect(stub(root)).toBe(true));
  expect(fold(root)!.props['aria-expanded']).toBe(true);
  expect(textOf(fold(root)!)).toBe('Hide the full message');
  expect(textOf(root)).toContain('The full message.');
});
it('renders the finding as text', async () => {
  const { root } = card({ ...grounding, finding: '<b>bold</b> *x*' });
  await vi.waitFor(() => expect(textOf(root)).toContain('<b>bold</b> *x*'));
  expect(all(root).some((n) => n.tag === 'b' && textOf(n) === 'bold')).toBe(false);
});
it('omits the list heading when nothing stands', async () => {
  const { root } = card(grounding, {}, []);
  await vi.waitFor(() => expect(textOf(root)).toContain('Mice show X.'));
  expect(textOf(root)).not.toContain('Sources ·');
  expect(all(root).some((n) => n.tag === 'ol')).toBe(false);
  expect(fold(root)).toBeTruthy();
});
it('tags items corrected this round', async () => {
  const { root } = card(grounding, { round: 2 }, [
    { kind: 'paper', id: '10.1000/a', round: 2 },
    { kind: 'paper', id: '10.1000/b', round: 1 },
  ]);
  await vi.waitFor(() => expect(textOf(root)).toContain('Sources · 2'));
  expect(textOf(root).split('corrected this round')).toHaveLength(2);
});
it('uses the first sentence for older runs', async () => {
  const { root } = card(
    { status: 'done', papers: grounding.papers },
    { answer: 'I found two papers. More.' },
  );
  await vi.waitFor(() => expect(textOf(root)).toContain('I found two papers.'));
  expect(textOf(root)).not.toContain('More.');
  expect(fold(root)!.props['aria-expanded']).toBe(false);
});
it('shows the reason for could_not_do', async () => {
  const { root } = card({ status: 'could_not_do', reason: 'no data', finding: null }, {}, []);
  await vi.waitFor(() => expect(textOf(root)).toContain('Could not complete: no data'));
  expect(fold(root)).toBeTruthy();
});
it("keeps today's display for member runs", async () => {
  const { root } = card(grounding, { role: 'member' });
  await vi.waitFor(() => expect(stub(root)).toBe(true));
  expect(textOf(root)).toContain('The full message.');
  expect(fold(root)).toBeUndefined();
  expect(all(root).some((n) => n.tag === 'ol')).toBe(false);
});
it('falls back to the hand-in when standing fails', async () => {
  const { root, fetch } = setup({ hand_in: grounding, answer: 'The full message.' });
  await vi.waitFor(() => expect(all(root).filter((n) => n.tag === 'li')).toHaveLength(2));
  expect(
    fetch.mock.calls.some(([path]) => path === '/api/cards/c/standing?column=grounding&round=1'),
  ).toBe(true);
  const links = all(root).filter(
    (n) => n.tag === 'a' && String(n.props.href).startsWith('https://doi.org/'),
  );
  expect(links.map((n) => textOf(n))).toEqual(['10.1000/a', '10.1000/b']);
  const later = setup({ hand_in: grounding, answer: 'The full message.', round: 2 });
  await vi.waitFor(() => expect(all(later.root).filter((n) => n.tag === 'li')).toHaveLength(2));
  expect(textOf(later.root)).not.toContain('corrected this round');
  const values = setup({
    board_column: 'experimentation',
    hand_in: {
      status: 'done',
      finding: 'Fit.',
      values: [
        { name: '', value: '1', file: '' },
        { name: 'r', value: '0.5', file: '' },
      ],
    },
    answer: 'The full message.',
  });
  await vi.waitFor(() => expect(textOf(values.root)).toContain('Files and values · 1'));
  expect(textOf(values.root)).toContain('0.5');
});
it('opens a Validation source that names an output file', async () => {
  const output: StudyRecord = {
    id: 'r1',
    card_id: 'c',
    board_column: 'experimentation',
    round: 1,
    kind: 'output',
    role: 'agent',
    key: 'out-1',
    body: { name: 'fit.json' },
    blob_key: '',
    agent_run_id: 'run-0',
    superseded_at: null,
    created_at: '',
  };
  const { root, opened } = setup(
    {
      board_column: 'validation',
      hand_in: { status: 'done', finding: 'Holds.' },
      answer: 'The full message.',
    },
    null,
    [],
    undefined,
    visibleAgent,
    [
      { kind: 'source', id: 'fit.json', round: 1 },
      { kind: 'source', id: 'notes.txt', round: 1 },
    ],
    [output],
  );
  await vi.waitFor(() => expect(textOf(root)).toContain('Sources · 2'));
  const named = (name: string) =>
    all(root).find((n) => (n.tag === 'button' || n.tag === 'a') && textOf(n) === name);
  (named('fit.json')!.props.onClick as () => void)();
  expect(opened).toEqual(['out-1']);
  expect(named('notes.txt')).toBeUndefined();
  expect(textOf(root)).toContain('notes.txt');
});
