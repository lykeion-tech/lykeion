import { afterEach, expect, it, vi } from 'vitest';
import { h, nextTick, ref } from 'vue';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import StudyOutputs from './StudyOutputs.vue';
vi.mock('./StudyFileThumbnail.vue', () => ({ default: { template: '<span />' } }));
vi.mock('../coresearch/viewers/lazy-artifact-viewer', () => ({ ArtifactViewer: { template: '<div />' } }));
vi.mock('../proofs/NewProof.vue', () => ({
  default: {
    props: ['lean', 'sourceStudyId', 'projectId'],
    render: (c: { $props: object }) => h('new-proof', { ...c.$props }),
  },
}));
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});
const output = {
  id: 'id',
  key: 'o1',
  board_column: 'grounding',
  round: 1,
  role: 'agent',
  agent_run_id: 'run-1',
  created_at: '2026-10-30T10:00:00Z',
  body: { name: 'results/a.csv', size_bytes: 4 },
};
function setup(
  attachments: { id: string; name: string; size_bytes: number; content_type: string }[] = [],
  runs: InstanceType<typeof StudyOutputs>['$props']['runs'] = [],
) {
  workspaceId.value = 'w';
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  client.setQueryData([...keys.recordsAll('w', 'c'), 'kind', 'output'], [output]);
  const id = ref('c'),
    root = node('root');
  const app = createTreeApp({ render: () => h(StudyOutputs, { cardId: id.value, projectId: 'r', attachments, runs }) });
  app.use(VueQueryPlugin, { queryClient: client });
  app.mount(root);
  return {
    client,
    id,
    root,
    dispose: () => {
      app.unmount();
      client.clear();
    },
  };
}
it('shows the producing agent name without exposing the run ID', async () => {
  const t = setup([], [{ id: 'run-1', agent_name: 'leader · Codex Same Model Test', role: 'leader', harness: 'codex' } as NonNullable<InstanceType<typeof StudyOutputs>['$props']['runs']>[number]]);
  await nextTick();
  expect(textOf(t.root)).toContain('Leader · Codex Same Model Test');
  expect(textOf(t.root)).not.toContain('run-1');
  t.dispose();
});
it('downloads the exact saved output using the scoped endpoint', async () => {
  const clicked = vi.fn(),
    fetch = vi.fn(async (_url: string) => new Response(new Blob(['data']), { status: 200 }));
  vi.stubGlobal('fetch', fetch);
  vi.stubGlobal('document', { createElement: () => ({ click: clicked }) });
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:test');
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
  const t = setup();
  await nextTick();
  const button = all(t.root).find(
    (n) => n.tag === 'button' && textOf(n).includes('results/a.csv'),
  )!;
  await (button.props.onClick as () => Promise<void>)();
  expect(fetch.mock.calls[0]?.[0]).toBe('/api/cards/c/outputs/o1');
  await nextTick();
  const download = all(t.root).find((n) => n.tag === 'button' && textOf(n).trim() === 'Download')!;
  (download.props.onClick as () => void)();
  expect(clicked).toHaveBeenCalledOnce();
  t.dispose();
});
it('does not download a stale response after the study changes', async () => {
  let resolve!: (response: Response) => void;
  vi.stubGlobal(
    'fetch',
    vi.fn((url: string) =>
      url.includes('/outputs/')
        ? new Promise<Response>((r) => {
            resolve = r;
          })
        : Promise.resolve(new Response('[]', { status: 200 })),
    ),
  );
  const clicked = vi.fn();
  vi.stubGlobal('document', { createElement: () => ({ click: clicked }) });
  const t = setup();
  await nextTick();
  const button = all(t.root).find(
    (n) => n.tag === 'button' && textOf(n).includes('results/a.csv'),
  )!;
  const pending = (button.props.onClick as () => Promise<void>)();
  t.id.value = 'other';
  await nextTick();
  resolve(new Response(new Blob(['data']), { status: 200 }));
  await pending;
  expect(clicked).not.toHaveBeenCalled();
  expect(textOf(t.root)).not.toContain('Download');
  t.dispose();
});

it('shows a list error and retries to an empty state', async () => {
  let finish!: (response: Response) => void;
  const fetch = vi
    .fn()
    .mockImplementationOnce(
      () =>
        new Promise<Response>((r) => {
          finish = r;
        }),
    )
    .mockResolvedValue(new Response('[]', { status: 200 }));
  vi.stubGlobal('fetch', fetch);
  workspaceId.value = 'w';
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const root = node('root');
  const app = createTreeApp({ render: () => h(StudyOutputs, { cardId: 'c' }) });
  app.use(VueQueryPlugin, { queryClient: client });
  app.mount(root);
  await nextTick();
  expect(textOf(root)).toContain('Loading files');
  finish(new Response(JSON.stringify({ error: 'Output list failed' }), { status: 500 }));
  await vi.waitFor(() => expect(textOf(root)).toContain('Output list failed'));
  const retry = all(root).find((n) => n.tag === 'button' && textOf(n) === 'Retry')!;
  (retry.props.onClick as () => void)();
  await vi.waitFor(() => expect(textOf(root)).toContain('No files yet'));
  expect(all(root).some((n) => n.tag === 'h2' && textOf(n).trim() === 'No files yet')).toBe(true);
  app.unmount();
  client.clear();
});

it('reports a failed output download', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => new Response(JSON.stringify({ error: 'Download denied' }), { status: 403 })),
  );
  const t = setup();
  await nextTick();
  const button = all(t.root).find(
    (n) => n.tag === 'button' && textOf(n).includes('results/a.csv'),
  )!;
  await (button.props.onClick as () => Promise<void>)();
  await nextTick();
  expect(textOf(t.root)).toContain('Download denied');
  t.dispose();
});

it('refreshes the output list when its record cache is invalidated', async () => {
  const t = setup();
  await nextTick();
  vi.stubGlobal(
    'fetch',
    vi.fn(
      async () =>
        new Response(
          JSON.stringify([
            output,
            { ...output, id: 'new', key: 'o2', body: { name: 'later.csv' } },
          ]),
          { status: 200 },
        ),
    ),
  );
  await t.client.invalidateQueries({ queryKey: keys.recordsAll('w', 'c') });
  await vi.waitFor(() => expect(textOf(t.root)).toContain('later.csv'));
  t.dispose();
});

it('opens a saved output as a preview and offers an explicit download', async () => {
  const fetch = vi.fn(
    async (_url: string) => new Response(new Blob(['name,value\na,1']), { status: 200 }),
  );
  vi.stubGlobal('fetch', fetch);
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:test');
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
  const t = setup();
  await nextTick();
  const button = all(t.root).find(
    (n) => n.tag === 'button' && textOf(n).includes('results/a.csv'),
  )!;
  await (button.props.onClick as () => Promise<void>)();
  await vi.waitFor(() => expect(textOf(t.root)).toContain('Download'));
  expect(fetch.mock.calls[0]?.[0]).toBe('/api/cards/c/outputs/o1');
  expect(textOf(t.root)).toContain('a.csv');
  expect(all(t.root).some((n) => n.tag === 'button' && textOf(n).includes('← Files'))).toBe(false);
  t.dispose();
});

it('previews an attachment with the study-scoped attachment endpoint', async () => {
  const fetch = vi.fn(
    async (_url: string) => new Response(new Blob(['synthetic']), { status: 200 }),
  );
  vi.stubGlobal('fetch', fetch);
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:test');
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
  const t = setup([
    { id: 'attach-1', name: 'input.txt', size_bytes: 9, content_type: 'text/plain' },
  ]);
  await nextTick();
  expect(textOf(t.root)).toContain('Your uploads');
  const button = all(t.root).find((n) => n.tag === 'button' && textOf(n).includes('input.txt'))!;
  await (button.props.onClick as () => Promise<void>)();
  expect(fetch.mock.calls[0]?.[0]).toBe('/api/cards/c/attachments/attach-1');
  await nextTick();
  expect(textOf(t.root)).toContain('Download');
  t.dispose();
});

it('streams large attachments directly through the browser download', async () => {
  const fetch = vi.fn(async (_url: string) => new Response(new Blob(['large']), { status: 200 }));
  const clicked = vi.fn();
  const anchor = { href: '', download: '', click: clicked };
  vi.stubGlobal('fetch', fetch);
  vi.stubGlobal('document', { createElement: () => anchor });
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:test');
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
  const t = setup([
    {
      id: 'large',
      name: 'large.bin',
      size_bytes: 1_000_000_000,
      content_type: 'application/octet-stream',
    },
  ]);
  await nextTick();
  const button = all(t.root).find((n) => n.tag === 'button' && textOf(n).includes('large.bin'))!;
  await (button.props.onClick as () => Promise<void>)();
  await nextTick();
  expect(fetch).not.toHaveBeenCalled();
  expect(textOf(t.root)).toContain('too large to preview');
  const download = all(t.root).find((n) => n.tag === 'button' && textOf(n).trim() === 'Download')!;
  await (download.props.onClick as () => Promise<void>)();
  expect(fetch).not.toHaveBeenCalled();
  expect(anchor.href).toBe('/api/cards/c/attachments/large?download=1&workspace=w');
  expect(clicked).toHaveBeenCalledOnce();
  t.dispose();
});

const accepted = 'c6f767de8d8698126664417d4ee957f4fb7284abb673d921be429ac243577762';
const rejected = '3d0933db9aabab679384d52ee37d9d92c41a89e99e4f4a8e10d493646ac3aa19';
const proof = { ...output, id: 'lean', key: 'o2', body: { name: 'outputs/a.lean', size_bytes: 4, sha256: 'bytes' } };
const check = { key: 'x1', body: { tool: 'check_lean', script_sha256: 'bytes', exit_status: 0 } };
const recheck = (exit_status: number, output_sha256: string) => ({
  key: 'x2',
  body: { steps: [{ of: 'x1', exit_status, output_sha256, lean: true }] },
});
const kind = (name: string) => [...keys.recordsAll('w', 'c'), 'kind', name];

it('says what Lean confirmed about a file, in the list and its preview', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(new Blob(['data']), { status: 200 })));
  const t = setup();
  t.client.setQueryData(kind('run'), [check]);
  t.client.setQueryData(kind('rerun'), []);
  t.client.setQueryData(kind('output'), [output, proof]);
  const button = (name: string) =>
    all(t.root).find((n) => n.tag === 'button' && textOf(n).includes(name))!;
  const seen = async (...texts: string[]) => {
    await vi.waitFor(() => texts.forEach((text) => expect(textOf(t.root)).toContain(text)));
    expect(textOf(t.root)).not.toContain('Proved');
  };
  await seen('Builds in Lean, not rechecked yet');
  expect(textOf(button('a.lean'))).toContain('Builds in Lean');
  expect(textOf(button('a.csv'))).not.toContain('Lean');

  t.client.setQueryData(kind('rerun'), [recheck(0, accepted)]);
  await seen('Lean checked this file', 'Nobody has approved what it states.');
  expect(textOf(t.root)).not.toContain('not rechecked yet');

  await (button('a.lean').props.onClick as () => Promise<void>)();
  await nextTick();
  expect(all(t.root).some((n) => n.tag === 'h2')).toBe(false);
  await seen('Lean checked this file', 'Nobody has approved what it states.');

  t.client.setQueryData(kind('rerun'), [recheck(0, accepted), recheck(1, rejected)]);
  await seen("Lean's recheck rejected this file");
  expect(textOf(t.root)).not.toContain('Lean checked this file');
  t.dispose();
});

it('shows a Lean file without a label when its checks fail to load', async () => {
  const fetch = vi.fn(async (url: string) =>
    url.includes('kind=rerun')
      ? new Response(JSON.stringify({ error: 'Records failed' }), { status: 500 })
      : new Response(JSON.stringify([check]), { status: 200 }),
  );
  vi.stubGlobal('fetch', fetch);
  const t = setup();
  t.client.setQueryData(kind('output'), [proof]);
  await vi.waitFor(() => expect(t.client.getQueryState(kind('rerun'))?.status).toBe('error'));
  await vi.waitFor(() => expect(t.client.getQueryState(kind('run'))?.status).toBe('success'));
  await nextTick();
  expect(textOf(t.root)).toContain('a.lean');
  expect(textOf(t.root)).not.toContain('Lean,');
  expect(textOf(t.root)).not.toContain('Records failed');
  t.dispose();
});

it('reads no checks for a study without Lean files', async () => {
  const fetch = vi.fn(async () => new Response('[]', { status: 200 }));
  vi.stubGlobal('fetch', fetch);
  const t = setup();
  await nextTick();
  expect(fetch).not.toHaveBeenCalled();
  t.dispose();
});

const lean = 'import Mathlib\n\ntheorem a : ∀ n : ℕ, n = n := by\n  intro n\n  rfl\n';
async function openLean(
  versions: () => Response,
  {
    text = lean,
    size = 100,
    name = 'a.lean',
  }: { text?: BodyInit; size?: number; name?: string } = {},
) {
  const asked: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      asked.push(url);
      if (url === '/api/proofs/versions') return versions();
      return url.includes('/attachments/') ? new Response(text) : Response.json([]);
    }),
  );
  const t = setup([{ id: 'f', name, size_bytes: size, content_type: 'text/plain' }]);
  const button = (label: RegExp) =>
    all(t.root).find((n) => n.tag === 'button' && label.test(textOf(n).trim()));
  await nextTick();
  await (button(new RegExp(name))!.props.onClick as () => Promise<void>)();
  await vi.waitFor(() => expect(t.client.isFetching()).toBe(0));
  await nextTick();
  return {
    ...{ ...t, asked, turn: () => button(/^Turn into a proof$/) },
    press: async () => {
      await (button(/^Turn into a proof$/)!.props.onClick as () => Promise<void>)();
      await nextTick();
    },
    started: () => all(t.root).find((n) => n.tag === 'new-proof')?.props,
  };
}

it('turns a Lean file into a proof with its whole text, its study and its project', async () => {
  const t = await openLean(() => Response.json([]));
  await t.press();
  expect(t.started()).toMatchObject({ lean, sourceStudyId: 'c', projectId: 'r' });
  t.id.value = 'other';
  await nextTick();
  expect(t.started()).toBeUndefined();
  t.dispose();
});

it('offers no proof from another file, or with a server that has none', async () => {
  const csv = await openLean(() => Response.json([]), { name: 'a.csv' });
  expect(csv.turn()).toBeUndefined();
  expect(csv.asked).not.toContain('/api/proofs/versions');
  csv.dispose();
  const old = await openLean(() => Response.json({ error: 'not found' }, { status: 404 }));
  expect(old.turn()).toBeUndefined();
  old.dispose();
  const down = await openLean(() => Response.json({ error: 'busy' }, { status: 503 }));
  expect(down.turn()).toBeDefined();
  down.dispose();
});

it('says that a file is too long before opening anything', async () => {
  const long = 'This file is too long to turn into a proof.';
  // Quotes and line breaks take two bytes each on their way to the server.
  const t = await openLean(() => Response.json([]), { text: '"\n'.repeat(270_000) });
  await t.press();
  expect(textOf(t.root)).toContain(long);
  expect(textOf(t.root)).not.toContain('1 MB');
  expect(t.started()).toBeUndefined();
  t.dispose();
  const huge = await openLean(() => Response.json([]), { size: 9 * 1024 * 1024 });
  await huge.press();
  expect(textOf(huge.root)).toContain(long);
  expect(huge.asked.some((url) => url.includes('/attachments/'))).toBe(false);
  huge.dispose();
});

it.each([
  ['Latin-1', Uint8Array.of(0x2d, 0x2d, 0x20, 0xe9)],
  ['a NUL', 'theorem a\0 : True'],
])('refuses a file with %s rather than change it', async (_, text) => {
  const t = await openLean(() => Response.json([]), { text });
  await t.press();
  expect(textOf(t.root)).toContain(
    "This file isn't UTF-8 text, so it can't be turned into a proof.",
  );
  expect(t.started()).toBeUndefined();
  t.dispose();
});
