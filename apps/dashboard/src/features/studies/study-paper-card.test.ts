import { afterEach, describe, expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import StudyPaperCard from './StudyPaperCard.vue';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';

const cleanups: (() => void)[] = [];
afterEach(() => {
  cleanups.splice(0).forEach((f) => f());
  vi.unstubAllGlobals();
});
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const report = (extras: string) => ({
  extras,
  nodes: [
    { kind: 'output', content_type: 'image/png' },
    { kind: 'output', content_type: 'image/svg+xml' },
    { kind: 'output', content_type: 'text/csv' },
    { kind: 'paper' },
    { kind: 'paper' },
  ],
});
const settle = async () => {
  for (let i = 0; i < 8; i++) await new Promise((r) => setTimeout(r, 0));
  await nextTick();
};

const projects = [
  {
    id: 'p2',
    name: 'My paper',
    mode: 'cowrite',
    archived_at: null,
    updated_at: '2026-03-05T10:00:00Z',
  },
  {
    id: 'p5',
    name: 'Twin',
    mode: 'cowrite',
    archived_at: null,
    updated_at: '2026-04-01T08:00:00Z',
  },
  {
    id: 'p6',
    name: 'Twin',
    mode: 'cowrite',
    archived_at: null,
    updated_at: '2026-02-01T08:00:00Z',
  },
  {
    id: 'p7',
    name: 'Same day',
    mode: 'cowrite',
    archived_at: null,
    updated_at: '2026-05-01T08:00:00Z',
  },
  {
    id: 'p8',
    name: 'Same day',
    mode: 'cowrite',
    archived_at: null,
    updated_at: '2026-05-01T09:00:00Z',
  },
  { id: 'p3', name: 'Old paper', mode: 'cowrite', archived_at: '2026-01-01' },
  { id: 'p4', name: 'An experiment', mode: 'experiment', archived_at: null },
];
async function mount(extras: string, post: (url: string) => Response | Promise<Response>) {
  vi.stubGlobal('document', {
    activeElement: null,
    addEventListener() {},
    removeEventListener() {},
  });
  vi.stubGlobal('window', { addEventListener() {}, removeEventListener() {} });
  workspaceId.value = 'lab';
  const fetch = vi.fn((url: string, init?: RequestInit) => {
    if (init?.method === 'POST') return Promise.resolve(post(String(url)));
    if (String(url).endsWith('/api/coresearch/templates'))
      return Promise.resolve(
        json([
          { id: 'arxiv', label: 'arXiv preprint' },
          { id: 'thesis', label: 'Thesis' },
        ]),
      );
    if (String(url).endsWith('/api/coresearch/projects')) return Promise.resolve(json(projects));
    return Promise.resolve(json(String(url).endsWith('/report') ? report(extras) : {}));
  });
  vi.stubGlobal('fetch', fetch);
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity, gcTime: Infinity } },
  });
  client.setQueryData(keys.studyReport('lab', 's1'), report(extras));
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:pathMatch(.*)*', component: { render: () => null } }],
  });
  await router.push('/');
  const app = createTreeApp({
    render: () => h(StudyPaperCard, { cardId: 's1', studyNumber: 42 }),
  });
  app.use(VueQueryPlugin, { queryClient: client });
  app.use(router);
  const root = node('root');
  app.mount(root);
  cleanups.push(() => {
    app.unmount();
    client.clear();
  });
  await settle();
  return { root, fetch, router };
}
const button = (root: ReturnType<typeof node>, text: string) =>
  all(root).find((n) => n.tag === 'button' && textOf(n).trim() === text)!;

describe('the study paper draft card', () => {
  it('shows the label and the details from the report', async () => {
    const { root } = await mount('ready', () => json({}));
    expect(textOf(root)).toContain('Paper draft');
    expect(textOf(root)).toContain('Study #42 · 1 figures · 2 sources');
    expect(button(root, 'Create paper').props.disabled).toBeFalsy();
  });
  it('disables creating while the report is processing', async () => {
    const { root } = await mount('pending', () => json({}));
    expect(button(root, 'Create paper').props.disabled).toBe(true);
    expect(all(root).find((n) => n.props['aria-label'] === 'Template')!.props.disabled).toBe(true);
    expect(textOf(root)).toContain('Available when the report finishes processing');
  });
  it('creates an arXiv paper and opens it in Cowrite', async () => {
    const { root, fetch, router } = await mount('ready', () =>
      json({ project_id: 'p1', conversation_id: 'c1' }, 201),
    );
    (button(root, 'Create paper').props.onClick as () => void)();
    await nextTick();
    expect(textOf(root)).toContain('Creating…');
    await settle();
    const post = fetch.mock.calls.find(([, i]) => i?.method === 'POST')!;
    expect(post[0]).toBe('/api/cards/s1/paper');
    expect(JSON.parse(String(post[1]!.body))).toEqual({ template: 'arxiv' });
    // The Cowrite editor mounts on the project route; the conversation route shows only the chat.
    expect(router.currentRoute.value.fullPath).toBe('/coresearch/p1');
    expect(textOf(root)).not.toContain('Open paper');
  });
  it('lists the server templates', async () => {
    const { root } = await mount('ready', () => json({}));
    const select = all(root).find((n) => n.props['aria-label'] === 'Template')!;
    expect(
      all(select)
        .filter((n) => n.tag === 'option')
        .map(textOf),
    ).toEqual(['arXiv preprint', 'Thesis']);
  });
  it('shows a failed creation and lets the researcher retry', async () => {
    const { root } = await mount('ready', () => json({ error: 'this study has no report' }, 409));
    (button(root, 'Create paper').props.onClick as () => void)();
    await settle();
    const alert = all(root).find((n) => n.props.role === 'alert')!;
    expect(textOf(alert)).toContain('this study has no report');
    expect(button(root, 'Create paper').props.disabled).toBeFalsy();
  });
  const posts = (fetch: ReturnType<typeof vi.fn>) =>
    fetch.mock.calls
      .filter(([, i]) => i?.method === 'POST')
      .map(([u, i]) => [u, JSON.parse(String(i.body ?? 'null'))]);
  const paper = (url: string) =>
    url.endsWith('/turns') ? json({}) : json({ project_id: 'p1', conversation_id: 'conv1' }, 201);
  const choose = async (root: ReturnType<typeof node>, id: string) => {
    const select = all(root).find((n) => n.props['aria-label'] === 'Paper')!;
    (select.props.onChange as (e: unknown) => void)({ target: { value: id } });
    await nextTick();
  };
  it('drafts with the agent', async () => {
    const { root, fetch, router } = await mount('ready', paper);
    (button(root, 'Draft with agent').props.onClick as () => void)();
    await settle();
    const [create, turn] = posts(fetch);
    expect(create).toEqual(['/api/cards/s1/paper', { template: 'arxiv', report_file: true }]);
    expect(turn[0]).toBe('/api/coresearch/conversations/conv1/turns');
    expect(turn[1].body).toBe(
      'Turn reports/study-42.md into a full draft in main.tex. Expand every section from the report, use the figures in the project and cite with the keys in references.bib.',
    );
    expect(turn[1].queue).toBe(true);
    expect(router.currentRoute.value.fullPath).toBe('/coresearch/p1');
  });
  it('lists only open cowrite papers', async () => {
    const { root } = await mount('ready', paper);
    const select = all(root).find((n) => n.props['aria-label'] === 'Paper')!;
    expect(
      all(select)
        .filter((n) => n.tag === 'option')
        .map(textOf),
    ).toEqual([
      'Choose a paper',
      'My paper',
      `Twin · edited ${new Date('2026-04-01T08:00:00Z').toLocaleDateString()}`,
      `Twin · edited ${new Date('2026-02-01T08:00:00Z').toLocaleDateString()}`,
      `Same day · edited ${new Date('2026-05-01T08:00:00Z').toLocaleString()}`,
      `Same day · edited ${new Date('2026-05-01T09:00:00Z').toLocaleString()}`,
    ]);
    expect(button(root, 'Add').props.disabled).toBe(true);
  });
  it('says which action is running and words a draft failure for a created paper', async () => {
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    const { root } = await mount('ready', async (u) => {
      if (u.endsWith('/turns')) return json({ error: 'no machine' }, 409);
      await gate;
      return json({ project_id: 'p1', conversation_id: 'conv1' }, 201);
    });
    (button(root, 'Draft with agent').props.onClick as () => void)();
    await nextTick();
    expect(button(root, 'Drafting…').props.disabled).toBe(true);
    expect(button(root, 'Create paper').props.disabled).toBe(true);
    expect(textOf(root)).not.toContain('Creating…');
    release();
    await settle();
    expect(textOf(root)).toContain("Created the paper, but the agent couldn't start: no machine");
  });
  it('adds the report to a paper', async () => {
    const { root, fetch, router } = await mount('ready', (u) =>
      u.endsWith('/turns') ? json({}) : json({ project_id: 'p2', conversation_id: 'conv2' }),
    );
    await choose(root, 'p2');
    (button(root, 'Add').props.onClick as () => void)();
    await settle();
    const [add, turn] = posts(fetch);
    expect(add[0]).toBe('/api/cards/s1/paper/p2');
    expect(turn[0]).toBe('/api/coresearch/conversations/conv2/turns');
    expect(turn[1].body).toBe(
      'Work reports/study-42.md into the paper. Add its methods, results and figures to the right sections, cite with the keys in references.bib, and keep what is already written unless the new study changes it.',
    );
    expect(router.currentRoute.value.fullPath).toBe('/coresearch/p2');
  });
  it('keeps the files when the agent cannot start', async () => {
    const { root, router } = await mount('ready', (u) =>
      u.endsWith('/turns')
        ? json({ error: 'no machine' }, 409)
        : json({ project_id: 'p2', conversation_id: 'conv2' }),
    );
    await choose(root, 'p2');
    (button(root, 'Add').props.onClick as () => void)();
    await settle();
    expect(textOf(root)).toContain("Added to the paper, but the agent couldn't start: no machine");
    expect(textOf(root)).toContain('Open paper');
    expect(
      all(root).find((n) => n.tag === 'a' && textOf(n).trim() === 'Open paper')!.props.href,
    ).toBe('/coresearch/p2');
    expect(router.currentRoute.value.fullPath).toBe('/');
  });
});
