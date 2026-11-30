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

async function mount(
  extras: string,
  post: () => Response | Promise<Response>,
  conversation: string | null = 'c1',
) {
  vi.stubGlobal('document', {
    activeElement: null,
    addEventListener() {},
    removeEventListener() {},
  });
  vi.stubGlobal('window', { addEventListener() {}, removeEventListener() {} });
  workspaceId.value = 'lab';
  let papers: unknown[] = [];
  const fetch = vi.fn((url: string, init?: RequestInit) => {
    if (init?.method === 'POST') {
      const res = post();
      papers = [{ project_id: 'p1', conversation_id: conversation, name: 'T', created_at: '' }];
      return Promise.resolve(res);
    }
    if (String(url).endsWith('/api/coresearch/templates'))
      return Promise.resolve(
        json([
          { id: 'arxiv', label: 'arXiv preprint' },
          { id: 'thesis', label: 'Thesis' },
        ]),
      );
    return Promise.resolve(json(String(url).endsWith('/report') ? report(extras) : papers));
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
  return { root, fetch };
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
  it('creates an arXiv paper, then offers to open it', async () => {
    const { root, fetch } = await mount('ready', () =>
      json({ project_id: 'p1', conversation_id: 'c1' }, 201),
    );
    (button(root, 'Create paper').props.onClick as () => void)();
    await nextTick();
    expect(textOf(root)).toContain('Creating…');
    await settle();
    const post = fetch.mock.calls.find(([, i]) => i?.method === 'POST')!;
    expect(post[0]).toBe('/api/cards/s1/paper');
    expect(JSON.parse(String(post[1]!.body))).toEqual({ template: 'arxiv' });
    expect(textOf(root)).toContain('Open paper');
    expect(textOf(root)).not.toContain('Paper draft');
    const link = all(root).find((n) => textOf(n) === 'Open paper')!;
    // The Cowrite editor lives on the project route; the conversation route shows only the chat.
    expect(JSON.stringify(link.props)).toContain('/coresearch/p1');
    expect(JSON.stringify(link.props)).not.toContain('conversations');
  });
  it('links to the project when the paper has no chat', async () => {
    const { root } = await mount(
      'ready',
      () => json({ project_id: 'p1', conversation_id: null }, 201),
      null,
    );
    (button(root, 'Create paper').props.onClick as () => void)();
    await settle();
    const link = all(root).find((n) => textOf(n) === 'Open paper')!;
    expect(JSON.stringify(link.props)).toContain('/coresearch/p1');
    expect(JSON.stringify(link.props)).not.toContain('conversations');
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
});
