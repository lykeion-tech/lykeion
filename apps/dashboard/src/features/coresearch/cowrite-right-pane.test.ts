// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { h, nextTick, type Component } from 'vue';
import { createTreeApp, node, all, textOf } from '../../../../../tests/daemon-tree';
import CowriteRightPane from './cowrite/CowriteRightPane.vue';
import ProjectInfoPane from './cowrite/ProjectInfoPane.vue';
import ComputePanel from './cowrite/ComputePanel.vue';
import CowriteSidebar from './cowrite/CowriteSidebar.vue';
import CommentsPane from './cowrite/CommentsPane.vue';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { workspaceId } from '../../api/session';
// Stands in for the drawn PDF: it says it has pages as soon as it is mounted.
vi.mock('./cowrite/PdfViewer.vue', () => ({
  default: {
    emits: ['view'],
    mounted(this: { $emit: (e: string, v: object) => void }) {
      this.$emit('view', { page: 1, pages: 3, zoom: 1, fit: true });
    },
    render: () => 'PDF pages',
  },
}));
const cleanup: (() => void)[] = [];
const calls: { url: string; body: unknown }[] = [];
let compute: { kernels: unknown[]; machines: unknown[] };
beforeEach(() => {
  workspaceId.value = 'ws';
  calls.length = 0;
  compute = { kernels: [], machines: [] };
  vi.stubGlobal('window', {
    addEventListener() {},
    removeEventListener() {},
    getSelection: () => null,
  });
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      calls.push({
        url: String(url),
        body: init?.body ? JSON.parse(String(init.body)) : undefined,
      });
      return new Response(JSON.stringify(String(url).endsWith('/compute') ? compute : []));
    }),
  );
});
afterEach(() => {
  cleanup.splice(0).forEach((f) => f());
  vi.unstubAllGlobals();
});
function mount(component: Component, props: Record<string, unknown> = {}) {
  const root = node('root'),
    client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const app = createTreeApp({ render: () => h(component, props) });
  app.use(VueQueryPlugin, { queryClient: client });
  app.mount(root);
  cleanup.push(() => {
    app.unmount();
    client.clear();
  });
  return root;
}
async function click(root: ReturnType<typeof node>, label: string, event = 'onClick') {
  const button = all(root).find(
    (n) => n.tag === 'button' && (n.props['aria-label'] === label || textOf(n).trim() === label),
  );
  expect(button, label).toBeTruthy();
  (button!.props[event] as (e: object) => void)({ stopPropagation() {} });
  await nextTick();
}
const base = {
  projectId: 'p',
  title: 'Paper',
  builds: [],
  sources: [],
  versions: [],
  comments: [],
  people: [],
  meId: 'me',
};
it('Tools opens the four permanent tabs in source order and Close returns to PDF', async () => {
  const root = mount(CowriteRightPane, base);
  expect(textOf(root)).toContain('Nothing to show yet — compile the paper.');
  await click(root, 'Tools');
  expect(
    all(root)
      .filter((n) => n.props.role === 'tab')
      .map(textOf),
  ).toEqual(['Project Info', 'Versions', 'Comments', 'Logs']);
  expect(all(root).some((n) => n.props['aria-label'] === 'Expand panel')).toBe(false);
  expect(
    all(root)
      .filter((n) => String(n.props['aria-label']).startsWith('Close '))
      .map((n) => n.props['aria-label']),
  ).toEqual(['Close panel']);
  await click(root, 'Close panel');
  expect(textOf(root)).toContain('Compile');
});
it('Close brings back the same PDF, not a reload with a lone Tools button', async () => {
  const pdf = '/api/coresearch/projects/p/builds/1.pdf';
  const reads = () => calls.filter((c) => c.url.startsWith(pdf)).length;
  vi.stubGlobal(
    'URL',
    Object.assign(class extends URL {}, { createObjectURL: () => 'blob:1', revokeObjectURL() {} }),
  );
  const root = mount(CowriteRightPane, {
    ...base,
    builds: [{ id: 'b', seq: 1, status: 'ok', has_pdf: true, sources: [] }],
  });
  const paged = () => all(root).some((n) => n.props['aria-label'] === 'Page, of 3');
  await vi.waitFor(() => expect(paged()).toBe(true));
  await click(root, 'Tools');
  await click(root, 'Close panel');
  expect(paged()).toBe(true);
  expect(reads()).toBe(1);
});
it('Cowrite does not offer Compute in its sidebar', () => {
  const root = mount(CowriteSidebar, { name: 'Paper', chats: [], owner: true });
  expect(textOf(root)).not.toContain('Compute');
  expect(textOf(root)).toContain('Members');
});
it('Cowrite does not offer a Compute pane', async () => {
  const root = mount(CowriteRightPane, { ...base, compute: true });
  await nextTick();
  expect(textOf(root)).not.toContain('No live kernels');
  expect(textOf(root)).not.toContain('Compute');
});
it('Stop requests a reason and sends it to the actual kernel operation route', async () => {
  compute = {
    kernels: [
      {
        chat_id: 'mine',
        kernel: 'python3',
        state: 'busy',
        runtime_id: 'r',
        device_name: 'My Mac',
        samples: [{ t: '2026-10-28T10:00:00Z', rss: 1048576, cpu: 150 }],
      },
    ],
    machines: [
      {
        runtime_id: 'r',
        device_name: 'My Mac',
        metrics: {
          mem_used: 1,
          mem_total: 2,
          cpu_used: 150,
          cores: 8,
          disk_free: 10,
          disk_total: 20,
        },
      },
    ],
  };
  const root = mount(ComputePanel, { projectId: 'p', title: 'Paper' });
  await vi.waitFor(() => expect(textOf(root)).toContain('My Mac'));
  expect(textOf(root)).toContain('1.5 of 8 cores');
  await click(root, 'Actions for the Py kernel');
  await click(root, 'Stop', 'onMousedown');
  const input = all(root).find((n) => n.props.placeholder === 'Why? The agent reads this.');
  expect(input).toBeTruthy();
  (input!.props.onInput as (e: object) => void)({ target: { value: 'Need another method' } });
  await nextTick();
  await click(root, 'Stop');
  await vi.waitFor(() =>
    expect(calls).toContainEqual({
      url: '/api/coresearch/projects/p/chats/mine/kernel',
      body: { op: 'stop', reason: 'Need another method' },
    }),
  );
});
it('Project Info counts every supplied TeX file in the eight pinned tiles', () => {
  const root = mount(ProjectInfoPane, {
    sources: ['\\section{First}\nTwo words.', '\\section{Second}\nThree more words.'],
  });
  expect(
    all(root)
      .filter((n) => n.props.class === 'pinfo-label')
      .map(textOf),
  ).toEqual([
    'Words',
    'Words in Text',
    'Words in Headers',
    'Words outside text',
    'Number of headers',
    'Number of figures',
    'Number of math inlines',
    'Number of math displayed',
  ]);
  const values = all(root)
    .filter((n) => n.props.class === 'pinfo-value')
    .map(textOf);
  expect(values[0]).toBe('7');
  expect(values[4]).toBe('2');
});
it('Comments filters resolved and mentions while delete remains author-only', async () => {
  const comments = [
    {
      id: 'a',
      author_user_id: 'other',
      mentions: ['me'],
      body: 'Read this',
      quote: 'Passage',
      path: 'main.tex',
      line: 2,
      created_at: '2026-10-28T10:00:00Z',
      resolved_at: null,
    },
    {
      id: 'b',
      author_user_id: 'me',
      mentions: [],
      body: 'Done',
      quote: 'Text',
      path: 'other.tex',
      line: 1,
      created_at: '2026-10-28T10:00:00Z',
      resolved_at: '2026-10-28T11:00:00Z',
    },
  ];
  const root = mount(CommentsPane, {
    comments,
    people: [
      { id: 'me', name: 'Me' },
      { id: 'other', name: 'Other' },
    ],
    meId: 'me',
  });
  expect(all(root).filter((n) => n.props['aria-label'] === 'Delete comment')).toHaveLength(1);
  await click(root, 'Comments view: All Comments');
  await click(root, 'Only Unresolved');
  expect(
    all(root)
      .filter((n) => n.props.class === 'ms-comment-text md-prose')
      .map((n) => n.props.innerHTML),
  ).toEqual(['<p>Read this</p>\n']);
});
it('the sidebar names how long ago each chat last moved', () => {
  const ago = (mins: number) => new Date(Date.now() - mins * 60_000).toISOString();
  const root = mount(CowriteSidebar, {
    name: 'Paper',
    tab: 'chats',
    chats: [
      { id: 'home', created_at: ago(300) },
      { id: 'side', created_at: ago(90) },
    ],
    chatTimes: { home: ago(21) },
  });
  expect(
    all(root)
      .filter((n) => n.props.class === 'tsb-chat-time')
      .map(textOf),
  ).toEqual(['21m', '1h']);
});

const bug017People = [
  { id: 'me', name: 'Diego Marono (PI)' },
  { id: 'phd', name: 'Maya Lin (PhD)' },
  { id: 'postdoc', name: 'Luca Bianchi (Postdoc)' },
];
const bug017Comment = {
  id: 'c1',
  file_id: 'main',
  from_pos: 40,
  to_pos: 47,
  quote: 'Passage',
  path: 'main.tex',
  line: 4,
  author_user_id: 'phd',
  mentions: ['me', 'postdoc'],
  body: 'QA: @Diego Marono (PI) and @Luca Bianchi (Postdoc), please reply',
  created_at: '2026-12-31T15:00:00Z',
  resolved_by: null,
  resolved_at: null,
};
const buttons = (root: ReturnType<typeof node>, label: string) =>
  all(root).filter((n) => n.tag === 'button' && n.props['aria-label'] === label);
it('Comments show @mentions, offer Resolve to members and open their passage when clicked', async () => {
  const resolved: unknown[] = [],
    opened: unknown[] = [];
  const root = mount(CommentsPane, {
    comments: [bug017Comment],
    people: bug017People,
    meId: 'me',
    onResolve: (id: string, value: boolean) => resolved.push([id, value]),
    onOpen: (c: unknown) => opened.push(c),
  });
  const text = all(root).find((n) => n.props.class === 'ms-comment-text md-prose')!;
  expect(text.props.innerHTML).toContain(
    '<span class="ms-comment-mention">@Diego Marono (PI)</span>',
  );
  expect(text.props.innerHTML).toContain(
    '<span class="ms-comment-mention">@Luca Bianchi (Postdoc)</span>',
  );
  expect(buttons(root, 'Resolve comment')).toHaveLength(1);
  await click(root, 'Resolve comment', 'onClick');
  expect(resolved).toEqual([['c1', true]]);
  const item = all(root).find((n) => n.props['data-testid'] === 'manuscript-comment')!;
  (item.props.onClick as (e: object) => void)({ stopPropagation() {} });
  expect(opened).toEqual([bug017Comment]);
});
it('Comments hide Resolve on an archived project and offer Reopen once resolved', async () => {
  const archived = mount(CommentsPane, {
    comments: [bug017Comment],
    people: bug017People,
    meId: 'me',
    disabled: true,
  });
  expect(buttons(archived, 'Resolve comment')).toHaveLength(0);
  const resolved: unknown[] = [];
  const done = mount(CommentsPane, {
    comments: [{ ...bug017Comment, resolved_at: '2026-12-31T16:00:00Z', resolved_by: 'postdoc' }],
    people: bug017People,
    meId: 'me',
    onResolve: (id: string, value: boolean) => resolved.push([id, value]),
  });
  expect(textOf(done)).toContain('Resolved by Luca Bianchi (Postdoc)');
  await click(done, 'Reopen comment', 'onClick');
  expect(resolved).toEqual([['c1', false]]);
});
it('the Comments tab passes Resolve on and hides it for an archived project', async () => {
  const got: unknown[] = [];
  const root = mount(CowriteRightPane, {
    ...base,
    comments: [bug017Comment],
    people: bug017People,
    onResolveComment: (id: string, value: boolean) => got.push([id, value]),
  });
  await click(root, 'Tools');
  await click(root, 'Comments');
  await click(root, 'Resolve comment', 'onClick');
  expect(got).toEqual([['c1', true]]);
  const archived = mount(CowriteRightPane, {
    ...base,
    comments: [bug017Comment],
    people: bug017People,
    disabled: true,
  });
  await click(archived, 'Tools');
  await click(archived, 'Comments');
  expect(buttons(archived, 'Resolve comment')).toHaveLength(0);
});

it('Comments list a mention written only as part of a longer name', () => {
  const people = [
    { id: 'ada', name: 'Ada' },
    { id: 'adam', name: 'Adam' },
  ];
  const chips = (body: string, mentions: string[]) => {
    const root = mount(CommentsPane, {
      comments: [{ ...bug017Comment, body, mentions }],
      people,
      meId: 'me',
    });
    return all(root)
      .filter((n) => n.props.class === 'ms-comment-mentions')
      .map(textOf)
      .join('');
  };
  expect(chips('Ask @Adam about it', ['ada'])).toContain('@Ada');
  expect(chips('Write to x@ada or mail me at x@Ada', ['ada'])).toContain('@Ada');
  expect(chips('Ask @Ada, please', ['ada'])).toBe('');
  expect(chips('Ask @Adam about it', ['ada', 'adam'])).not.toContain('@Adam');
  expect(chips('@Adam and @Ada', ['ada', 'adam'])).toBe('');
});

const draftOf = (input: ReturnType<typeof node>) => (input as unknown as { value?: string }).value;
const reply = (
  id: string,
  parent: string | null,
  body: string,
  author = 'postdoc',
  created = '2026-12-31T15:10:00Z',
) => ({
  ...bug017Comment,
  id,
  parent_id: parent,
  body,
  author_user_id: author,
  mentions: [],
  created_at: created,
});
const threads = (root: ReturnType<typeof node>) =>
  all(root).filter((n) => n.props['data-testid'] === 'manuscript-comment');
const repliesIn = (n: ReturnType<typeof node>) =>
  all(n).filter((c) => c.props['data-testid'] === 'manuscript-reply');
it('Comments group replies under the comment they answer', () => {
  const root = mount(CommentsPane, {
    comments: [
      { ...bug017Comment, parent_id: null },
      reply('r2', 'c1', 'Second answer', 'me', '2026-12-31T15:20:00Z'),
      reply('r1', 'c1', 'First answer', 'postdoc', '2026-12-31T15:10:00Z'),
    ],
    people: bug017People,
    meId: 'me',
  });
  expect(threads(root)).toHaveLength(1);
  expect(
    repliesIn(threads(root)[0]!).map((r) =>
      all(r).some((n) => String(n.props.innerHTML ?? '').includes('First answer')),
    ),
  ).toEqual([true, false]);
  expect(
    all(repliesIn(threads(root)[0]!)[1]!).some((n) =>
      String(n.props.innerHTML ?? '').includes('Second answer'),
    ),
  ).toBe(true);
  // Replies cannot be resolved or replied to on their own.
  for (const r of repliesIn(threads(root)[0]!)) {
    expect(all(r).some((n) => n.props['aria-label'] === 'Resolve comment')).toBe(false);
    expect(all(r).some((n) => n.props['aria-label'] === 'Reply to comment')).toBe(false);
  }
});
it('a reply whose comment was deleted stays as a comment of its own', () => {
  const root = mount(CommentsPane, {
    comments: [reply('r1', null, 'Still here'), reply('r2', 'gone', 'Also still here')],
    people: bug017People,
    meId: 'me',
  });
  expect(threads(root)).toHaveLength(2);
  expect(all(root).filter((n) => n.props['data-testid'] === 'manuscript-reply')).toHaveLength(0);
  const bodies = all(root).map((n) => String(n.props.innerHTML ?? ''));
  expect(bodies.some((h) => h.includes('Still here'))).toBe(true);
  expect(bodies.some((h) => h.includes('Also still here'))).toBe(true);
  expect(buttons(root, 'Resolve comment')).toHaveLength(2);
});
it('a resolved comment collapses its replies until they are shown', async () => {
  const root = mount(CommentsPane, {
    comments: [
      { ...bug017Comment, resolved_at: '2026-12-31T16:00:00Z', resolved_by: 'me' },
      reply('r1', 'c1', 'Answered'),
    ],
    people: bug017People,
    meId: 'me',
  });
  expect(repliesIn(root)).toHaveLength(0);
  await click(root, 'Show 1 reply');
  expect(repliesIn(root)).toHaveLength(1);
  await click(root, 'Hide 1 reply');
  expect(repliesIn(root)).toHaveLength(0);
});
it('Reply opens a composer that mentions members and sends the reply', async () => {
  const sentReplies: unknown[] = [];
  const root = mount(CommentsPane, {
    comments: [bug017Comment],
    people: bug017People,
    meId: 'me',
    onReply: (...args: unknown[]) => sentReplies.push(args),
  });
  await click(root, 'Reply to comment', 'onClick');
  const input = all(root).find(
    (n) => n.tag === 'input' && n.props['aria-label'] === "Reply to Maya Lin (PhD)'s comment",
  )!;
  expect(input).toBeTruthy();
  const type = async (value: string) => {
    (input.props['onUpdate:modelValue'] as ((v: string) => void) | undefined)?.(value);
    input.props.value = value;
    (input.props.onInput as (e: object) => void)({
      target: { value, selectionStart: value.length },
    });
    await nextTick();
  };
  await type('Thanks @Luc');
  const option = all(root).find((n) => n.props.role === 'option')!;
  expect(textOf(option).trim()).toBe('Luca Bianchi (Postdoc)');
  (option.props.onMousedown as (e: object) => void)({ preventDefault() {} });
  await nextTick();
  expect(draftOf(input)).toBe('Thanks @Luca Bianchi (Postdoc) ');
  const form = all(root).find((n) => n.tag === 'form')!;
  (form.props.onSubmit as (e: object) => void)({ preventDefault() {} });
  await nextTick();
  expect(sentReplies).toEqual([[bug017Comment, 'Thanks @Luca Bianchi (Postdoc)', ['postdoc']]]);
  expect(all(root).some((n) => n.tag === 'form')).toBe(false);
});
it('only the author deletes a reply, and Reply is hidden on an archived project', () => {
  const root = mount(CommentsPane, {
    comments: [bug017Comment, reply('r1', 'c1', 'Mine', 'me'), reply('r2', 'c1', 'Theirs')],
    people: bug017People,
    meId: 'me',
  });
  expect(buttons(root, 'Delete reply')).toHaveLength(1);
  expect(buttons(root, 'Reply to comment')).toHaveLength(1);
  const archived = mount(CommentsPane, {
    comments: [bug017Comment],
    people: bug017People,
    meId: 'me',
    disabled: true,
  });
  expect(buttons(archived, 'Reply to comment')).toHaveLength(0);
});
it('the Comments tab passes a reply on', async () => {
  const got: unknown[] = [];
  const root = mount(CowriteRightPane, {
    ...base,
    comments: [bug017Comment],
    people: bug017People,
    meId: 'me',
    onReplyComment: (...args: unknown[]) => got.push(args),
  });
  await click(root, 'Tools');
  await click(root, 'Comments');
  await click(root, 'Reply to comment', 'onClick');
  const input = all(root).find(
    (n) => n.tag === 'input' && String(n.props['aria-label'] ?? '').startsWith('Reply to'),
  )!;
  (input.props['onUpdate:modelValue'] as (v: string) => void)('Agreed');
  await nextTick();
  const form = all(root).find((n) => n.tag === 'form')!;
  (form.props.onSubmit as (e: object) => void)({ preventDefault() {} });
  await nextTick();
  expect(got).toEqual([[bug017Comment, 'Agreed', []]]);
});
