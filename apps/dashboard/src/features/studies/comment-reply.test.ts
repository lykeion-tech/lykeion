import { afterEach, describe, expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import CommentReply from './CommentReply.vue';
import { workspaceId } from '../../api/session';
import { useStudyComposer } from '../../state/study-composer';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import type { CommentReply as Reply } from '../../api/types';

// The tree renderer has no DOM for the real Markdown renderer to walk.
vi.mock('../../ui/lazy-recorded-markdown', async () => {
  const { h } = await import('vue');
  return {
    lazyRecordedMarkdown: () => ({
      props: ['content'],
      render(this: { content: string }) {
        return h('p', this.content);
      },
    }),
  };
});
const cleanups: (() => void)[] = [];
afterEach(() => {
  cleanups.splice(0).forEach((f) => f());
  vi.unstubAllGlobals();
});
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status });
const settle = async () => {
  for (let i = 0; i < 8; i++) await new Promise((r) => setTimeout(r, 0));
  await nextTick();
};
async function mount(reply: Reply, isOwner = true, post: () => Response = () => json({})) {
  vi.stubGlobal('document', { activeElement: null, addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal('window', { addEventListener() {}, removeEventListener() {} });
  workspaceId.value = 'lab';
  const fetch = vi.fn(() => Promise.resolve(post()));
  vi.stubGlobal('fetch', fetch);
  const client = new QueryClient();
  const app = createTreeApp({
    render: () =>
      h(CommentReply, { reply, agentName: 'Ada', isOwner, message: 'please dig deeper', cardId: 'c1' }),
  });
  app.use(VueQueryPlugin, { queryClient: client });
  const root = node('root');
  app.mount(root);
  cleanups.push(() => {
    app.unmount();
    client.clear();
  });
  await settle();
  return { root, fetch };
}
const buttons = (root: ReturnType<typeof node>) =>
  all(root)
    .filter((n) => n.tag === 'button')
    .map((n) => textOf(n).trim());
const button = (root: ReturnType<typeof node>, text: string) =>
  all(root).find((n) => n.tag === 'button' && textOf(n).trim() === text)!;
const answered = (needs?: Reply['needs']): Reply => ({
  agent_run_id: 'r1',
  status: 'answered',
  answer: 'The sample size was 12.',
  ...(needs ? { needs } : {}),
});

describe('an agent reply under a comment', () => {
  it('shows the agent and its answer, and only Copy when nothing more is needed', async () => {
    const { root } = await mount(answered());
    expect(textOf(root)).toContain('Ada');
    expect(textOf(root)).toContain('The sample size was 12.');
    expect(buttons(root)).toEqual(['Copy']);
  });
  it('shows nothing while the reply is pending or failed', async () => {
    const { root } = await mount({ agent_run_id: 'r1', status: 'queued' });
    expect(textOf(root)).toBe('');
  });
  it.each([
    ['reopen', 'Reopen study'],
    ['redo', 'Redo this stage'],
    ['new_study', 'Start a follow-up study'],
  ] as const)('offers only %s to the owner', async (needs, label) => {
    const { root } = await mount(answered(needs));
    expect(buttons(root)).toEqual(['Copy', label]);
  });
  it('offers nothing to a non-owner', async () => {
    const { root } = await mount(answered('reopen'), false);
    expect(buttons(root)).toEqual(['Copy']);
  });
  it('posts the comment as guidance to reopen', async () => {
    const { root, fetch } = await mount(answered('reopen'));
    (button(root, 'Reopen study').props.onClick as () => void)();
    await settle();
    const [url, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe('/api/cards/c1/reopen');
    expect(JSON.parse(String(init.body))).toEqual({ guidance: 'please dig deeper' });
  });
  it('posts to redo, and shows an API error inline', async () => {
    const { root, fetch } = await mount(answered('redo'), true, () =>
      json({ error: 'study is not blocked' }, 409),
    );
    (button(root, 'Redo this stage').props.onClick as () => void)();
    await settle();
    expect((fetch.mock.calls[0] as unknown as [string])[0]).toBe('/api/cards/c1/redo');
    expect(all(root).some((n) => n.props.role === 'alert' && textOf(n).includes('not blocked'))).toBe(true);
  });
  it('opens the New study modal seeded with the comment', async () => {
    const { root } = await mount(answered('new_study'));
    (button(root, 'Start a follow-up study').props.onClick as () => void)();
    expect(useStudyComposer().composer.question).toBe('please dig deeper');
  });
});
