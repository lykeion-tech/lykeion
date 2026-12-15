import { afterEach, describe, expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import { workspaceId } from '../../api/session';
import { ApiError } from '../../api/client';
import ShareMenu from './ShareMenu.vue';
import { sharedDate } from './api';

const api = vi.hoisted(() => vi.fn());
vi.mock('../../api/client', async (original) => ({
  ...(await original<typeof import('../../api/client')>()),
  api,
}));

const link = { url: 'https://lab.example/app/#/shared/lyks_abc', taken_at: '2026-12-15T09:30:00Z' };
const cleanups: (() => void)[] = [];
afterEach(() => {
  cleanups.splice(0).forEach((f) => f());
  vi.unstubAllGlobals();
  api.mockReset();
});

// Answers each request from routes: 'GET', 'PUT' or 'DELETE' to a result or an error.
function serve(routes: Record<string, unknown>) {
  api.mockImplementation(async (method: string) => {
    const answer = routes[method];
    if (answer instanceof Error) throw answer;
    return answer;
  });
}
const calls = () => api.mock.calls.map(([method]) => method as string);

async function mount() {
  vi.stubGlobal('document', {
    activeElement: null,
    addEventListener() {},
    removeEventListener() {},
  });
  vi.stubGlobal('Document', class {});
  vi.stubGlobal('ShadowRoot', class {});
  const writeText = vi.fn(async () => {});
  vi.stubGlobal('navigator', { clipboard: { writeText } });
  workspaceId.value = 'lab';
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const app = createTreeApp({
    render: () => h(ShareMenu, { kind: 'study', sourceId: 'card-1', title: 'Sleep and memory' }),
  });
  app.use(VueQueryPlugin, { queryClient: client });
  const root = node('root');
  app.mount(root);
  cleanups.push(() => {
    app.unmount();
    client.clear();
  });
  const settle = async () => {
    for (let i = 0; i < 5; i++) {
      await new Promise((r) => setTimeout(r, 0));
      await nextTick();
    }
  };
  const find = (test: (n: ReturnType<typeof node>) => boolean) => all(root).find(test);
  const button = (text: string) => find((n) => n.tag === 'button' && textOf(n).trim() === text)!;
  const press = async (text: string) => {
    await (button(text).props.onClick as () => unknown)();
    await settle();
  };
  const open = async () => {
    const trigger = find((n) => n.props['aria-label'] === 'Share')!;
    (trigger.props.onClick as (e: unknown) => void)({ stopPropagation() {} });
    await settle();
  };
  const role = (name: string) => find((n) => n.props.role === name);
  return { root, writeText, settle, find, button, press, open, role };
}

describe('the share menu', () => {
  it('opens a menu from the Share button', async () => {
    serve({ GET: null });
    const t = await mount();
    const trigger = t.find((n) => n.props['aria-label'] === 'Share')!;
    expect(trigger.props['aria-haspopup']).toBe('menu');
    expect(trigger.props['aria-expanded']).toBe(false);
    await t.open();
    expect(t.find((n) => n.props.role === 'menu')?.props['aria-label']).toBe(
      'Share Sleep and memory',
    );
    expect(
      all(t.root)
        .filter((n) => n.props.role === 'menuitem')
        .map((n) => textOf(n).trim()),
    ).toEqual(['Copy link', 'Share link…']);
  });

  it('shares an unshared study on Copy link and copies its link', async () => {
    serve({ GET: new ApiError(404, 'not found'), PUT: link });
    const t = await mount();
    await t.open();
    await t.press('Copy link');
    expect(calls()).toContain('PUT');
    expect(api.mock.calls.find(([m]) => m === 'PUT')?.slice(1, 3)).toEqual([
      '/api/shares',
      { source_kind: 'study', source_id: 'card-1' },
    ]);
    expect(t.writeText).toHaveBeenCalledWith(link.url);
    expect(textOf(t.role('status')!)).toBe('Link copied');
    expect(t.role('menu')).toBeUndefined();
  });

  it('copies an existing share’s link without sharing again', async () => {
    serve({ GET: link });
    const t = await mount();
    await t.open();
    await t.press('Copy link');
    expect(new Set(calls())).toEqual(new Set(['GET']));
    expect(api.mock.calls[0][1]).toBe('/api/shares?source_kind=study&source_id=card-1');
    expect(t.writeText).toHaveBeenCalledWith(link.url);
    expect(textOf(t.role('status')!)).toBe('Link copied');
  });

  it('shows the share panel, updates it to now and stops sharing', async () => {
    serve({ GET: link, PUT: { ...link, taken_at: '2026-12-15T11:00:00Z' }, DELETE: undefined });
    const t = await mount();
    await t.open();
    await t.press('Share link…');
    expect(t.role('dialog')?.props['aria-label']).toBe('Share link');
    expect(textOf(t.role('dialog')!).replace(/\s+/g, ' ')).toContain(
      `Anyone signed in to Lykeion with this link can read this chat as of ${sharedDate(link.taken_at)}. Files and attachments are not included.`,
    );
    const url = t.find((n) => n.tag === 'input' && n.props['aria-label'] === 'Share link')!;
    expect(url.props.readonly).toBe('');
    expect(url.props.value).toBe(link.url);
    expect(t.find((n) => n.props['aria-label'] === 'Copy share link')).toBeTruthy();
    // Native buttons, so Enter presses them as a click does.
    for (const text of ['Update to now', 'Stop sharing'])
      expect(t.button(text).props.type).toBe('button');

    await t.press('Update to now');
    expect(calls().filter((m) => m === 'PUT')).toHaveLength(1);

    const confirm = vi.fn(() => false);
    vi.stubGlobal('confirm', confirm);
    await t.press('Stop sharing');
    expect(confirm).toHaveBeenCalledWith('Stop sharing this chat? The link will stop working.');
    expect(calls()).not.toContain('DELETE');

    confirm.mockReturnValue(true);
    await t.press('Stop sharing');
    expect(api.mock.calls.find(([m]) => m === 'DELETE')?.[1]).toBe(
      '/api/shares?source_kind=study&source_id=card-1',
    );
    expect(t.role('dialog')).toBeUndefined();
  });

  it('closes on Escape', async () => {
    serve({ GET: null });
    const t = await mount();
    await t.open();
    (t.role('menu')!.props.onKeydown as (e: unknown) => void)({
      key: 'Escape',
      preventDefault() {},
      stopPropagation() {},
    });
    await t.settle();
    expect(t.role('menu')).toBeUndefined();
  });

  it('shows why a request failed', async () => {
    serve({
      GET: new ApiError(404, 'not found'),
      PUT: new ApiError(403, 'only the study’s owner can share it'),
    });
    const t = await mount();
    await t.open();
    await t.press('Copy link');
    expect(textOf(t.role('alert')!)).toBe('only the study’s owner can share it');
    expect(t.writeText).not.toHaveBeenCalled();
    expect(textOf(t.role('status')!)).toBe('');
  });
});
