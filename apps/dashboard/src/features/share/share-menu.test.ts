import { afterEach, describe, expect, it, vi } from 'vitest';
import { h, nextTick, ref } from 'vue';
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

// clipboardItem: the browser has ClipboardItem, so Copy link writes through
// clipboard.write; writeText records what that write puts on the clipboard.
async function mount({ clipboardItem = false } = {}) {
  vi.stubGlobal('document', {
    activeElement: null,
    addEventListener() {},
    removeEventListener() {},
  });
  vi.stubGlobal('Document', class {});
  vi.stubGlobal('ShadowRoot', class {});
  const writeText = vi.fn(async (_: string) => {});
  const clipboard: Partial<Clipboard> = { writeText };
  if (clipboardItem) {
    vi.stubGlobal(
      'ClipboardItem',
      class {
        constructor(readonly items: Record<string, Promise<Blob>>) {}
      },
    );
    clipboard.write = async (items) => {
      const blob = await (items[0] as unknown as { items: Record<string, Promise<Blob>> }).items[
        'text/plain'
      ];
      await writeText(await blob.text());
    };
  }
  vi.stubGlobal('navigator', { clipboard });
  workspaceId.value = 'lab';
  const sourceId = ref('card-1');
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const app = createTreeApp({
    render: () =>
      h(ShareMenu, { kind: 'study', sourceId: sourceId.value, title: 'Sleep and memory' }),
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
  return { root, writeText, sourceId, settle, find, button, press, open, role };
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

  it.each([false, true])(
    'shares an unshared study on Copy link and copies its link (ClipboardItem %s)',
    async (clipboardItem) => {
      serve({ GET: new ApiError(404, 'not found'), PUT: link });
      const t = await mount({ clipboardItem });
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
    },
  );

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
    expect(t.role('dialog')?.props['aria-modal']).toBe('true');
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

  it.each([false, true])(
    'copies nothing when the source switches mid-request (ClipboardItem %s)',
    async (clipboardItem) => {
      let answer!: (value: unknown) => void;
      serve({ GET: new ApiError(404, 'not found'), PUT: new Promise((r) => (answer = r)) });
      const t = await mount({ clipboardItem });
      await t.open();
      const copying = (t.button('Copy link').props.onClick as () => Promise<void>)();
      await t.settle();
      expect(calls()).toContain('PUT');
      // Still focusable while busy: aria-disabled, not disabled.
      expect(t.button('Copy link').props['aria-disabled']).toBe(true);
      expect(t.button('Copy link').props.disabled).toBeUndefined();
      t.sourceId.value = 'card-2';
      await t.settle();
      answer(link);
      await copying;
      await t.settle();
      expect(t.writeText).not.toHaveBeenCalled();
      expect(textOf(t.role('status')!)).toBe('');
      expect(t.role('alert')).toBeUndefined();
    },
  );

  it.each([false, true])('shows why a request failed (ClipboardItem %s)', async (clipboardItem) => {
    serve({
      GET: new ApiError(404, 'not found'),
      PUT: new ApiError(403, 'only the study’s owner can share it'),
    });
    const t = await mount({ clipboardItem });
    await t.open();
    await t.press('Copy link');
    expect(textOf(t.role('alert')!)).toBe('only the study’s owner can share it');
    expect(t.writeText).not.toHaveBeenCalled();
    expect(textOf(t.role('status')!)).toBe('');
  });
});
