import { afterEach, describe, expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import { workspaceId } from '../../api/session';
import SharedChatView from './SharedChatView.vue';
import { sharedDate, type ShareSnapshot } from './api';

const study: ShareSnapshot = {
  version: 1,
  kind: 'study',
  title: 'Sleep and memory',
  workspace: 'Lab',
  shared_by: 'Ada',
  taken_at: '2026-12-15T09:30:00Z',
  runs: [
    {
      stage: 'grounding',
      round: 2,
      role: 'agent',
      agent: 'scout',
      status: 'completed',
      entries: [
        { type: 'text', text: 'I will read the **literature**.' },
        { type: 'steps', titles: ['Search PubMed', 'Run a Python script'] },
        { type: 'text', text: 'Two studies agree.' },
      ],
      finding: 'Sleep consolidates memory.',
      hand_in_status: 'done',
      sources: [
        { kind: 'paper', id: '10.1000/sleep', title: 'Sleep paper', round: 2 },
        { kind: 'file', id: 'table.csv', round: 1 },
      ],
    },
    {
      stage: 'hypotheses',
      round: 1,
      role: 'agent',
      agent: 'thinker',
      status: 'running',
      entries: [],
      finding: null,
      hand_in_status: null,
    },
  ],
};
const conversation: ShareSnapshot = {
  version: 1,
  kind: 'conversation',
  title: 'Batch effects',
  workspace: 'Lab',
  shared_by: 'Ada',
  taken_at: '2026-12-15T09:30:00Z',
  messages: [
    { kind: 'turn', body: 'Is the batch effect real?' },
    { kind: 'reply', body: 'It is, in **two** runs.' },
    { kind: 'turn', body: 'Which ones?' },
    { kind: 'reply', body: 'Runs 3 and 4.' },
  ],
};

// The tree renderer has no DOM for the real Markdown renderer to walk.
vi.mock('../../ui/lazy-recorded-markdown', async () => {
  const { h } = await import('vue');
  return {
    lazyRecordedMarkdown: () => ({
      props: ['content'],
      render(this: { content: string }) {
        return h('recorded-markdown', this.content);
      },
    }),
  };
});
const cleanups: (() => void)[] = [];
afterEach(() => {
  cleanups.splice(0).forEach((f) => f());
  vi.unstubAllGlobals();
  workspaceId.value = '';
});

async function mount(answer: Response) {
  const requests: { url: string; headers: Record<string, string> }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      requests.push({ url, headers: { ...(init?.headers as Record<string, string>) } });
      return answer.clone();
    }),
  );
  // The reader's own workspace, if any, never rides along.
  workspaceId.value = 'own-lab';
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const app = createTreeApp({ render: () => h(SharedChatView, { token: 'lyks_abc' }) });
  app.use(VueQueryPlugin, { queryClient: client });
  const root = node('root');
  app.mount(root);
  cleanups.push(() => {
    app.unmount();
    client.clear();
  });
  for (let i = 0; i < 10; i++) {
    await new Promise((r) => setTimeout(r, 0));
    await nextTick();
  }
  const text = () => textOf(root).replace(/\s+/g, ' ');
  const markdown = () =>
    all(root)
      .filter((n) => n.tag === 'recorded-markdown')
      .map((n) => textOf(n));
  return { root, requests, text, markdown, client };
}

describe('the shared chat reader', () => {
  it('renders a study snapshot as text, steps, finding and numbered sources', async () => {
    const t = await mount(Response.json(study));
    expect(t.requests).toEqual([{ url: '/api/shared/lyks_abc', headers: {} }]);
    expect(t.client.getQueryData(['shared', 'lyks_abc'])).toEqual(study);
    const text = t.text();
    expect(text).toContain('Sleep and memory');
    expect(text).toContain(`Shared by Ada from Lab · ${sharedDate(study.taken_at)}`);
    const runs = all(t.root).filter((n) => n.tag === 'section');
    expect(runs.map((n) => n.props['aria-label'])).toEqual([
      'Grounding · Scout',
      'Hypotheses · Thinker',
    ]);
    const md = t.markdown();
    expect(md).toHaveLength(2);
    expect(md).toEqual(['I will read the **literature**.', 'Two studies agree.']);
    const steps = all(runs[0]!).filter((n) => n.tag === 'li' && n.parent?.tag === 'ul');
    expect(steps.map((n) => textOf(n).trim())).toEqual(['Search PubMed', 'Run a Python script']);
    expect(steps.every((n) => !n.props.onClick && !n.props['aria-expanded'])).toBe(true);
    expect(textOf(runs[0]!)).toContain('Sleep consolidates memory.');
    const sources = all(runs[0]!).filter((n) => n.tag === 'ol');
    expect(sources).toHaveLength(1);
    expect(sources[0]!.children.filter((n) => n.tag === 'li').map((n) => textOf(n).trim())).toEqual(
      ['Sleep papercorrected this round', 'table.csv'],
    );
    expect(text).toContain('Sources · 2');
    expect(all(runs[0]!).find((n) => n.tag === 'a')?.props.href).toBe(
      'https://doi.org/10.1000/sleep',
    );
    // A reader is no member: nothing else is fetched, and only links act.
    expect(all(t.root).some((n) => n.tag === 'button' || n.tag === 'details')).toBe(false);
    expect(all(t.root).some((n) => n.tag !== 'a' && n.props.onClick)).toBe(false);
  });

  it('renders a conversation snapshot as turns and replies in order', async () => {
    const t = await mount(Response.json(conversation));
    expect(t.requests.map((r) => r.url)).toEqual(['/api/shared/lyks_abc']);
    expect(t.text()).toContain('Batch effects');
    const turns = all(t.root).filter((n) => n.props.class === 'type-body shared-turn');
    expect(turns.map((n) => textOf(n))).toEqual(['Is the batch effect real?', 'Which ones?']);
    const order = all(t.root)
      .filter((n) => turns.includes(n) || n.tag === 'recorded-markdown')
      .map((n) => textOf(n));
    expect(order).toEqual(conversation.messages!.map((m) => m.body));
    expect(all(t.root).some((n) => n.tag === 'button')).toBe(false);
  });

  it('says a stopped or unknown link is no longer shared', async () => {
    const t = await mount(Response.json({ error: 'not found' }, { status: 404 }));
    expect(t.text().trim()).toBe('This link is no longer shared.');
  });
});
