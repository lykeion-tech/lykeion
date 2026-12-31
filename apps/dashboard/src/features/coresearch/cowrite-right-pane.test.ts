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
