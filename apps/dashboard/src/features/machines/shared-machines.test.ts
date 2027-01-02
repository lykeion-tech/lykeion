import { afterEach, describe, expect, it, vi } from 'vitest';
import { createRenderer, h, nextTick, ref, ssrContextKey, type Component } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import MachinesView from './MachinesView.vue';
import SettingsView from '../workspace/SettingsView.vue';
import CreateStudy from '../studies/CreateStudy.vue';
import StudyDetail from '../studies/StudyDetail.vue';
import AgentRunCard from '../runs/AgentRunCard.vue';
import { workspaceId } from '../../api/session';
import { keys } from '../../api/keys';
import type { AgentRun, Runtime } from '../../api/types';
const runtime = (extra: Record<string, unknown> = {}) => ({
  id: 'r1',
  daemon_id: 'd1',
  device_name: 'Bench',
  owner_id: 'u1',
  harness: 'claude',
  has_api_key: true,
  status: 'offline',
  last_seen_at: '2026-10-25T10:00:00Z',
  active_runs: 0,
  bases: {},
  os: 'linux',
  visibility: 'private',
  shared_with: [],
  ...extra,
});
function seedClient() {
  workspaceId.value = 'w';
  const c = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity, gcTime: Infinity } },
  });
  c.setQueryData(keys.me, { id: 'u1', email: 'owner@lab.test' });
  c.setQueryData(keys.runtimes('w'), [runtime()]);
  c.setQueryData(keys.members('w'), [
    { user_id: 'u1', name: 'Owner' },
    { user_id: 'u2', name: 'Ada', email: 'ada@lab.test' },
  ]);
  c.setQueryData(keys.workspace('w'), { name: 'Lab' });
  for (const key of [keys.cards, keys.agents, keys.researches]) c.setQueryData(key('w'), []);
  c.setQueryData(keys.teams('w', '', ''), []);
  for (const key of [keys.comments, keys.events, keys.runs]) c.setQueryData(key('w', 'c'), []);
  c.setQueryData(keys.records('w', 'c', 'grounding'), []);
  c.setQueryData(keys.card('w', 'c'), {
    id: 'c',
    number: 1,
    title: 'Study',
    question: 'Question',
    owner_id: 'u1',
    board_column: 'grounding',
    state: 'working',
    flag: '',
    ending: '',
    block_kind: '',
    hold_text: '',
    scope_from: 'grounding',
    scope_to: 'validation',
    round: 1,
    redos: 0,
    teams: {},
    off_label: [],
    attachments: [],
    services: [],
    created_at: '2026-10-25T10:00:00Z',
    updated_at: '2026-10-25T10:00:00Z',
    machine: 'd1',
    machine_label: 'Bench',
    machine_notice: "This study's machine is no longer shared with you; choose another.",
  });
  return c;
}
afterEach(() => {
  workspaceId.value = '';
  vi.unstubAllGlobals();
});
// A DOM-free renderer: enough of a tree to mount a component, find a button by
// its text and call its click handler.
type Node = {
  tag: string;
  text: string;
  props: Record<string, unknown>;
  children: Node[];
  parent: Node | null;
  addEventListener(): void;
  removeEventListener(): void;
  querySelector(): null;
  contains(): boolean;
  focus(): void;
  showModal(): void;
  getRootNode(): null;
  getBoundingClientRect(): { right: number };
  value?: unknown;
  readonly options: Node[];
  readonly tagName: string;
};
function node(tag: string, text = ''): Node {
  return {
    tag,
    text,
    get options() {
      return this.children.filter((n) => n.tag === 'option');
    },
    get tagName() {
      return tag.toUpperCase();
    },
    props: {},
    children: [],
    parent: null,
    addEventListener() {},
    removeEventListener() {},
    querySelector: () => null,
    contains: () => true,
    focus() {},
    showModal() {},
    getRootNode: () => null,
    getBoundingClientRect: () => ({ right: 0 }),
  };
}
const textOf = (n: Node): string => n.text + n.children.map(textOf).join('');
const all = (n: Node): Node[] => [n, ...n.children.flatMap(all)];
const { createApp: createTreeApp } = createRenderer<Node, Node>({
  createElement: (tag) => node(tag),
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
    const i = anchor ? parent.children.indexOf(anchor) : -1;
    if (i < 0) parent.children.push(child);
    else parent.children.splice(i, 0, child);
  },
  remove(child) {
    child.parent?.children.splice(child.parent.children.indexOf(child), 1);
    child.parent = null;
  },
  parentNode: (n) => n.parent,
  nextSibling: (n) =>
    n.parent ? (n.parent.children[n.parent.children.indexOf(n) + 1] ?? null) : null,
  patchProp: (n, key, _prev, next) => (n.props[key] = next),
});

async function mount(
  component: Component,
  props: () => Record<string, unknown>,
  path = '/',
  seed?: (client: QueryClient) => void,
  openSharing = true,
) {
  const g = globalThis as { document?: unknown };
  g.document ??= { addEventListener() {}, removeEventListener() {} };
  vi.stubGlobal('window', { innerWidth: 1512, addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal('Document', class {});
  vi.stubGlobal('ShadowRoot', class {});
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      disconnect() {}
    },
  );
  const queryClient = seedClient();
  seed?.(queryClient);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:p(.*)*', component: CreateStudy }],
  });
  await router.push(path);
  const app = createTreeApp({ render: () => h(component, props()) });
  app.use(VueQueryPlugin, { queryClient });
  app.use(router);
  // Vitest compiles components for SSR, and they register with an SSR context.
  app.provide(ssrContextKey, {});
  const root = node('root');
  app.mount(root);
  await nextTick();
  const button = (label: RegExp) =>
    all(root).find(
      (n) =>
        n.tag === 'button' &&
        (label.test(textOf(n).trim()) || label.test(String(n.props['aria-label'] ?? ''))),
    );
  const click = async (label: RegExp) => {
    const b = button(label);
    expect(b, textOf(root)).toBeTruthy();
    (b!.props.onClick as () => void)();
    await nextTick();
  };
  const input = (label: string) =>
    all(root).find((n) => n.tag === 'input' && n.props['aria-label'] === label);
  const fill = async (label: string, value: string) => {
    const field = all(root).find((n) => n.props['aria-label'] === label);
    expect(field, label).toBeTruthy();
    (field!.props['onUpdate:modelValue'] as (value: string) => void)(value);
    await nextTick();
  };
  const submit = async () => {
    const form = all(root).find((n) => n.tag === 'form');
    await (form!.props.onSubmit as (event: unknown) => Promise<void>)({ preventDefault() {} });
    await nextTick();
  };
  if (openSharing && component === MachinesView && !button(/^Details$/)?.props.disabled)
    await click(/^Details$/);
  return {
    text: () => textOf(root),
    all: () => all(root),
    queryClient,
    button,
    click,
    input,
    fill,
    submit,
    unmount: () => {
      app.unmount();
      queryClient.clear();
    },
  };
}

const platform = 'Shared runs require Linux. On a Mac, register a Linux VM as a separate machine.';
const signIn =
  "Your API keys pay for colleagues' runs, so set a spending limit with each provider. A run can't see a key, but it can spend on it while it is open. Share only with people you trust. If you shared Claude Code, Codex or Devin before version 0.2.12, sign out of it and sign in again to cut off any copy. If you shared Hermes Agent, give it a new API key and delete the old one.";
const files =
  "This machine's owner can read colleagues' study files stored here. Shared runs are isolated from the owner's private files and other runs' processes.";
const revoke =
  "These colleagues' studies run on this machine. Their waiting and running runs will be cancelled.";
const bodies = (fetch: ReturnType<typeof vi.fn>) =>
  fetch.mock.calls
    .filter((c) => c[1]?.method === 'PUT' || c[1]?.method === 'POST' || c[1]?.method === 'PATCH')
    .map((c) => ({
      path: c[0],
      body: JSON.parse(c[1].body),
      workspace: c[1].headers['X-Workspace-ID'],
    }));
function fetching() {
  const f = vi.fn(async (_p, init) => new Response(init?.method === 'GET' ? '[]' : '{}'));
  vi.stubGlobal('fetch', f);
  return f;
}
async function change(t: Awaited<ReturnType<typeof mount>>, label: string, value: unknown) {
  await t.fill(label, value as string);
}

describe('Shared machines', () => {
  it('links machine rows to their details without an actions menu', async () => {
    fetching();
    const t = await mount(MachinesView, () => ({}), '/', undefined, false);
    try {
      const link = t.all().find((n) => n.tag === 'a' && n.props.class === 'machine-link');
      expect(link?.props.href).toBe('/machines/d1');
      expect(textOf(link!)).not.toContain('daemon');
      expect(t.all().find((n) => n.props['aria-label'] === 'Machine actions')).toBeUndefined();
      expect(t.button(/^Add a machine$/)).toBeTruthy();
      await t.click(/^Add a machine$/);
      expect(t.all().find((n) => n.tag === 'dialog')?.props['aria-label']).toBe('Add a machine');
    } finally {
      t.unmount();
    }
  });
  it('ends Personal settings with Storage; Updates lives in the sidebar', async () => {
    fetching();
    const t = await mount(SettingsView, () => ({ section: 'storage' }));
    try {
      const nav = t.all().find((n) => n.tag === 'nav' && n.props['aria-label'] === 'Settings')!;
      const personal = nav.children.find((n) => n.tag === 'section')!;
      expect(
        all(personal)
          .filter((n) => n.tag === 'button')
          .map(textOf),
      ).toEqual(['Profile', 'Preferences', 'Shortcuts', 'API Tokens', 'Storage']);
    } finally {
      t.unmount();
    }
  });
  it('renders a machine detail without row actions or detail idle timestamps', async () => {
    fetching();
    const t = await mount(MachinesView, () => ({ machineId: 'd1' }));
    try {
      expect(t.text()).toContain('Bench');
      expect(t.text()).toContain('Runtimes');
      expect(t.text()).not.toContain('All idle');
      expect(t.all().find((n) => n.tag === 'time')).toBeUndefined();
      expect(t.all().find((n) => n.props['aria-label'] === 'Machine breadcrumb')).toBeUndefined();
      expect(t.all().find((n) => n.props['aria-label'] === 'Machine actions')).toBeUndefined();
    } finally {
      t.unmount();
    }
  });
  it('can retry saving after the runtime refresh fails', async () => {
    const f = vi.fn(async (_path: string, init?: RequestInit) =>
      init?.method === 'GET'
        ? new Response('{"error":"Refresh failed"}', { status: 500 })
        : new Response('{}'),
    );
    vi.stubGlobal('fetch', f);
    const t = await mount(MachinesView, () => ({ machineId: 'd1' }));
    try {
      await change(t, 'Share Claude Code', ['r1']);
      await change(t, 'Share with Ada', ['u2']);
      await t.click(/^Save sharing$/);
      await vi.waitFor(() => expect(t.button(/^Save sharing$/)?.props.disabled).toBe(false));
      await t.click(/^Save sharing$/);
      await vi.waitFor(() => expect(bodies(f)).toHaveLength(2));
    } finally {
      t.unmount();
    }
  });
  it('returns to an unshared draft after saving and stopping sharing', async () => {
    let rows = [runtime()];
    const f = vi.fn(async (path: string, init?: RequestInit) => {
      if (init?.method === 'PUT') rows = [{ ...rows[0]!, ...JSON.parse(String(init.body)) }];
      return new Response(
        init?.method === 'GET' ? JSON.stringify(path === '/api/runtimes' ? rows : []) : '{}',
      );
    });
    vi.stubGlobal('fetch', f);
    const t = await mount(MachinesView, () => ({ machineId: 'd1' }));
    try {
      await change(t, 'Share Claude Code', ['r1']);
      await change(t, 'Share with Ada', ['u2']);
      await t.click(/^Save sharing$/);
      await vi.waitFor(() => expect(t.button(/^Stop sharing$/)?.props.disabled).toBe(false));
      await t.click(/^Stop sharing$/);
      await vi.waitFor(() => expect(t.button(/^Save sharing$/)?.props.disabled).toBe(false));
      const count = bodies(f).length;
      await t.click(/^Save sharing$/);
      expect(bodies(f)).toHaveLength(count);
      expect(rows[0]?.shared_with).toEqual([]);
    } finally {
      t.unmount();
    }
  });
  it.each(['colleagues', 'runtimes'])(
    'stops sharing when all selected %s are cleared',
    async (field) => {
      const f = fetching();
      const t = await mount(
        MachinesView,
        () => ({ machineId: 'd1' }),
        '/',
        (c) => c.setQueryData(keys.runtimes('w'), [runtime({ shared_with: ['u2'] })]),
      );
      try {
        await change(t, 'Share', 'workspace');
        expect(t.button(/^Save sharing$/)).toBeTruthy();
        expect(t.button(/^Stop sharing$/)).toBeUndefined();
        await change(t, 'Share', 'chosen');
        await change(t, field === 'colleagues' ? 'Share with Ada' : 'Share Claude Code', []);
        expect(t.button(/^Stop sharing$/)).toBeTruthy();
        await t.click(/^Stop sharing$/);
        await vi.waitFor(() =>
          expect(bodies(f)[0]?.body).toEqual({ visibility: 'private', shared_with: [] }),
        );
      } finally {
        t.unmount();
      }
    },
  );
  it('offers colleagues the CLIs the machine has an API key for', async () => {
    const f = fetching();
    const t = await mount(
      MachinesView,
      () => ({ machineId: 'd1' }),
      '/',
      (c) =>
        c.setQueryData(keys.runtimes('w'), [
          runtime({ harness: 'claude' }),
          runtime({ id: 'r2', harness: 'codex', has_api_key: false, shared_with: ['u2'] }),
          runtime({ id: 'r3', harness: 'hermes', has_api_key: undefined }),
          runtime({ id: 'r4', harness: 'grok', has_api_key: false }),
          runtime({ id: 'r5', harness: 'kiro', has_api_key: false }),
        ]),
    );
    const box = (cli: string) =>
      t.all().find((n) => n.props['aria-label'] === `Share ${cli}`)!.props;
    const says = () => t.text().replace(/\s+/g, ' ');
    try {
      expect(box('Claude Code').disabled).toBe(false);
      expect(says()).not.toContain('Claude Code needs');
      expect(says()).toContain(
        'Codex needs an OpenAI API key. In a terminal on this machine, run: lyk daemon key add openai',
      );
      expect(says()).not.toContain('key add anthropic');
      // A server that says nothing of keys counts as having none.
      expect(box('Hermes Agent').disabled).toBe(true);
      expect(says()).toContain(
        'Hermes Agent needs an API key for the provider its profile uses: Anthropic, OpenAI, OpenRouter or DeepSeek. For OpenRouter, for example, run: lyk daemon key add openrouter',
      );
      expect(box('Grok Build').disabled).toBe(true);
      expect(says()).toContain(
        'Grok Build and Kiro use your own sign-in, so they run only your studies.',
      );
      // One shared while it had a key can still be taken back.
      expect(box('Codex').disabled).toBe(false);
      await change(t, 'Share Codex', []);
      expect(box('Codex').disabled).toBe(true);
      await change(t, 'Share Claude Code', ['r1']);
      await change(t, 'Share', 'workspace');
      await t.click(/^Save sharing$/);
      await vi.waitFor(() =>
        expect(
          bodies(f)
            .map((b) => [b.path, b.body.visibility])
            .sort(),
        ).toEqual([
          ['/api/runtimes/r1/sharing', 'workspace'],
          ['/api/runtimes/r2/sharing', 'private'],
        ]),
      );
    } finally {
      t.unmount();
    }
  });
  it('offers two audiences and only switches to Stop sharing for saved grants', async () => {
    const f = fetching();
    const t = await mount(MachinesView, () => ({ machineId: 'd1' }));
    try {
      expect(
        t
          .all()
          .filter((n) => n.tag === 'option')
          .map(textOf),
      ).toEqual(['Choose colleagues', 'Everyone in the workspace']);
      expect(t.button(/^Save sharing$/)).toBeTruthy();
      expect(t.button(/^Stop sharing$/)).toBeUndefined();
      await change(t, 'Share Claude Code', ['r1']);
      await change(t, 'Share with Ada', ['u2']);
      expect(t.button(/^Save sharing$/)).toBeTruthy();
      expect(t.button(/^Stop sharing$/)).toBeUndefined();
      t.queryClient.setQueryData(keys.runtimes('w'), [runtime({ shared_with: ['u2'] })]);
      await nextTick();
      expect(t.button(/^Stop sharing$/)).toBeTruthy();
      await t.click(/^Stop sharing$/);
      await vi.waitFor(() =>
        expect(bodies(f)[0]?.body).toEqual({ visibility: 'private', shared_with: [] }),
      );
    } finally {
      t.unmount();
    }
  });
  it('keeps the dialog open until a multi-CLI save completes', async () => {
    let finish!: (response: Response) => void;
    const f = vi.fn((path: string, init?: RequestInit) =>
      path === '/api/runtimes/r1/sharing' && init?.method === 'PUT'
        ? new Promise<Response>((resolve) => {
            finish = resolve;
          })
        : Promise.resolve(
            new Response(
              path === '/api/runtimes'
                ? JSON.stringify([
                    runtime({ harness: 'claude', visibility: 'workspace' }),
                    runtime({ id: 'r2', harness: 'codex', visibility: 'workspace' }),
                  ])
                : init?.method === 'GET'
                  ? '[]'
                  : '{}',
            ),
          ),
    );
    vi.stubGlobal('fetch', f);
    const t = await mount(
      MachinesView,
      () => ({ machineId: 'd1' }),
      '/',
      (c) =>
        c.setQueryData(keys.runtimes('w'), [
          runtime({ harness: 'claude' }),
          runtime({ id: 'r2', harness: 'codex' }),
        ]),
    );
    try {
      await change(t, 'Share', 'workspace');
      await change(t, 'Share Claude Code', ['r1', 'r2']);
      await t.click(/^Save sharing$/);
      await vi.waitFor(() => expect(bodies(f)).toHaveLength(1));
      await t.click(/^Close$/);
      expect(t.button(/^Saving…$/)).toBeTruthy();
      finish(new Response('{}'));
      await vi.waitFor(() => expect(bodies(f)).toHaveLength(2));
      await vi.waitFor(() => expect(t.button(/^Stop sharing$/)?.props.disabled).toBe(false));
      await t.click(/^Close$/);
      expect(t.button(/^Stop sharing$/)).toBeUndefined();
    } finally {
      t.unmount();
    }
  });
  it('opens sharing from Colleagues Details without inline sharing or usage requests', async () => {
    const f = fetching();
    const t = await mount(MachinesView, () => ({ machineId: 'd1' }), '/', undefined, false);
    try {
      expect(
        t
          .all()
          .filter((n) => n.tag === 'th')
          .map(textOf),
      ).toEqual(['Runtime', 'Health', 'Active runs', 'CLI', 'Colleagues']);
      expect(t.text()).not.toContain('Choose who can run agents');
      expect(t.text()).not.toContain('Colleagues’ runs');
      expect(f.mock.calls.some(([path]) => String(path).includes('/colleagues'))).toBe(false);
      await t.click(/^Details$/);
      expect(t.text()).not.toContain('Choose who can run agents on this machine.');
      expect(
        t
          .all()
          .filter((n) => n.tag === 'h2')
          .map(textOf),
      ).not.toContain('Shared machines');
      expect(t.all().find((n) => n.tag === 'dialog')?.props['aria-label']).toBe('Details');
      expect(t.text()).not.toContain('Adapter capabilities');
      expect(t.button(/^Save sharing$/)).toBeTruthy();
      await t.click(/^Close$/);
      expect(t.button(/^Save sharing$/)).toBeUndefined();
      await t.click(/^Details$/);
      expect(t.button(/^Save sharing$/)).toBeTruthy();
      expect(bodies(f)).toHaveLength(0);
    } finally {
      t.unmount();
    }
  });
  it.each([
    [
      runtime({ visibility: 'workspace' }),
      runtime({ id: 'r2', harness: 'codex', shared_with: ['u2'] }),
    ],
    [
      runtime({ shared_with: ['u2'] }),
      runtime({ id: 'r2', harness: 'codex', shared_with: ['u3'] }),
    ],
  ])('preserves mixed grants on open and only clears the unchecked CLI', async (first, second) => {
    const f = fetching();
    const t = await mount(
      MachinesView,
      () => ({ machineId: 'd1' }),
      '/',
      (c) => c.setQueryData(keys.runtimes('w'), [first, second]),
    );
    try {
      expect(t.text()).toContain('Different permissions per CLI');
      expect(t.button(/^Stop sharing$/)).toBeTruthy();
      expect(bodies(f)).toHaveLength(0);
      await change(t, 'Share Claude Code', ['r2']);
      await t.click(/^Save sharing$/);
      await vi.waitFor(() =>
        expect(bodies(f)).toEqual([
          {
            path: '/api/runtimes/r1/sharing',
            body: { visibility: 'private', shared_with: [] },
            workspace: 'w',
          },
        ]),
      );
    } finally {
      t.unmount();
    }
  });
  it('requires deliberate harmonization again after a partial save and refresh', async () => {
    let rows = [
      runtime({ harness: 'claude', shared_with: ['u2'] }),
      runtime({ id: 'r2', harness: 'codex', shared_with: ['u3'] }),
    ];
    let fail = true;
    const f = vi.fn(async (path, init) => {
      if (init?.method === 'GET')
        return new Response(JSON.stringify(path === '/api/runtimes' ? rows : []));
      if (path === '/api/runtimes/r2/sharing' && fail)
        return new Response(JSON.stringify({ error: 'Try again' }), { status: 500 });
      if (init?.method === 'PUT')
        rows = rows.map((r) =>
          path === `/api/runtimes/${r.id}/sharing` ? { ...r, ...JSON.parse(init.body) } : r,
        );
      return new Response('{}');
    });
    vi.stubGlobal('fetch', f);
    const t = await mount(
      MachinesView,
      () => ({ machineId: 'd1' }),
      '/',
      (c) => c.setQueryData(keys.runtimes('w'), rows),
    );
    try {
      await change(t, 'Share', 'workspace');
      await t.click(/^Save sharing$/);
      await vi.waitFor(() => expect(t.text()).toContain('Try again'));
      t.queryClient.setQueryData(keys.runtimes('w'), [...rows]);
      await nextTick();
      await nextTick();
      expect(t.text()).toContain('Different permissions per CLI');
      const before = bodies(f).length;
      expect(t.button(/^Stop sharing$/)).toBeTruthy();
      expect(bodies(f)).toHaveLength(before);
      fail = false;
      await change(t, 'Share', 'workspace');
      await t.click(/^Save sharing$/);
      await vi.waitFor(() => expect(bodies(f).length).toBe(before + 1));
      expect(bodies(f).at(-1)?.path).toBe('/api/runtimes/r2/sharing');
    } finally {
      t.unmount();
    }
  });
  it('shows the study machine label and notice but no editor to nonowners', async () => {
    const f = fetching();
    const t = await mount(
      StudyDetail,
      () => ({ id: 'c' }),
      '/',
      (c) => c.setQueryData(keys.me, { id: 'u2' }),
    );
    try {
      expect(t.text()).not.toContain('Runs on');
      await t.click(/^Toggle details$/);
      await t.click(/^Properties$/);
      expect(t.text()).toMatch(/Runs on\s*Bench/);
      expect(t.text()).toContain('no longer shared');
      expect(t.all().some((n) => n.props['aria-label'] === 'Machine')).toBe(false);
      expect(bodies(f)).toHaveLength(0);
    } finally {
      t.unmount();
    }
  });
  it.each([
    ['u2', 'Ada'],
    ['former', 'Former member'],
    [null, 'Owner'],
  ])('omits run environment for a live runtime (%s)', async (owner, label) => {
    fetching();
    const t = await mount(AgentRunCard, () => ({
      study: 'Study',
      position: 1,
      run: {
        id: 'run',
        assignment: '',
        board_column: 'grounding',
        runtime_id: 'r1',
        machine_name: 'Old bench',
        machine_owner_id: owner,
        role: 'leader',
        harness: 'claude',
        attempt: 1,
        max_attempts: 1,
        status: 'completed',
      } as AgentRun,
      runtime: runtime() as unknown as Runtime,
      studyId: 'c',
    }));
    try {
      expect(t.text()).not.toContain(`Bench (${label})`);
      expect(t.text()).not.toContain('Runs on: Bench');
      expect(t.text()).toContain(
        "This study's machine is no longer shared with you; choose another.",
      );
    } finally {
      t.unmount();
    }
  });
  it('hides owner sharing and usage from colleagues', async () => {
    fetching();
    const t = await mount(
      MachinesView,
      () => ({ machineId: 'd1' }),
      '/',
      (c) => c.setQueryData(keys.me, { id: 'u2' }),
    );
    try {
      expect(t.text()).not.toContain('Share');
      expect(t.text()).not.toContain('Colleagues’ runs');
    } finally {
      t.unmount();
    }
  });
  it('shares checked CLIs with everyone without a colleague list and renders both exact warnings', async () => {
    const f = fetching();
    const t = await mount(MachinesView, () => ({ machineId: 'd1' }));
    try {
      await change(t, 'Share', 'workspace');
      await change(t, 'Share Claude Code', ['r1']);
      expect(t.all().find((n) => n.props['aria-label'] === 'Share with Ada')?.props.disabled).toBe(
        true,
      );
      expect(t.text()).toContain(signIn);
      expect(t.text()).toContain(files);
      await t.click(/^Save sharing$/);
      await vi.waitFor(() =>
        expect(bodies(f)).toContainEqual({
          path: '/api/runtimes/r1/sharing',
          body: { visibility: 'workspace', shared_with: [] },
          workspace: 'w',
        }),
      );
    } finally {
      t.unmount();
    }
  });
  it.each(['darwin', ''])(
    'blocks enabling on %s but lets an existing share be cleared',
    async (os) => {
      const f = fetching();
      const t = await mount(
        MachinesView,
        () => ({ machineId: 'd1' }),
        '/',
        (c) => c.setQueryData(keys.runtimes('w'), [runtime({ os, visibility: 'workspace' })]),
      );
      try {
        expect(t.text()).toContain(platform);
        expect(
          t.all().find((n) => n.tag === 'option' && n.props.value === 'workspace')?.props.disabled,
        ).toBe(true);
        await t.click(/^Stop sharing$/);
        await vi.waitFor(() =>
          expect(bodies(f)[0]?.body).toEqual({ visibility: 'private', shared_with: [] }),
        );
      } finally {
        t.unmount();
      }
    },
  );
  it.each(['darwin', ''])(
    'prevents adding colleagues to an existing private share on %s and confirms clearing',
    async (os) => {
      let puts = 0;
      const f = vi.fn(async (_path, init) => {
        if (init?.method === 'PUT' && ++puts === 1)
          return new Response(
            JSON.stringify({
              affected: [
                {
                  run_id: 'existing',
                  card_id: 'c',
                  study_title: 'Existing study',
                  colleague: 'Ada',
                },
              ],
            }),
            { status: 409 },
          );
        return new Response(init?.method === 'GET' ? '[]' : '{}');
      });
      vi.stubGlobal('fetch', f);
      const t = await mount(
        MachinesView,
        () => ({ machineId: 'd1' }),
        '/',
        (c) => {
          c.setQueryData(keys.runtimes('w'), [
            runtime({ os, visibility: 'private', shared_with: ['u2'] }),
          ]);
          c.setQueryData(keys.members('w'), [
            { user_id: 'u1', name: 'Owner' },
            { user_id: 'u2', name: 'Ada' },
            { user_id: 'u3', name: 'Bea' },
          ]);
        },
      );
      try {
        expect(t.text()).toContain(platform);
        expect(t.text()).toContain(signIn);
        expect(t.text()).toContain(files);
        expect(t.input('Share with Bea')?.props.disabled).toBe(true);
        expect(t.button(/^Stop sharing$/)?.props.disabled).toBe(false);
        expect(bodies(f)).toHaveLength(0);
        await t.click(/^Stop sharing$/);
        await vi.waitFor(() => expect(t.text()).toContain('Existing study'));
        expect(t.text()).toContain(revoke);
        expect(bodies(f)[0]?.body).toEqual({ visibility: 'private', shared_with: [] });
        await t.click(/^Confirm stop sharing$/);
        await vi.waitFor(() =>
          expect(bodies(f)[1]?.body).toEqual({
            visibility: 'private',
            shared_with: [],
            confirm: ['existing'],
          }),
        );
      } finally {
        t.unmount();
      }
    },
  );
  it('replaces a refreshed revoke list and confirms exactly the latest run ids', async () => {
    let put = 0;
    const f = vi.fn(async (_p, init) =>
      init?.method === 'PUT' && ++put < 3
        ? new Response(
            JSON.stringify({
              affected: [
                {
                  run_id: put === 1 ? 'old' : 'fresh',
                  card_id: 'c',
                  study_title: put === 1 ? 'Old study' : 'New study',
                  colleague: 'Ada',
                },
              ],
            }),
            { status: 409 },
          )
        : new Response('{}'),
    );
    vi.stubGlobal('fetch', f);
    const t = await mount(
      MachinesView,
      () => ({ machineId: 'd1' }),
      '/',
      (c) => c.setQueryData(keys.runtimes('w'), [runtime({ visibility: 'workspace' })]),
    );
    try {
      await t.click(/^Stop sharing$/);
      await vi.waitFor(() => expect(t.text()).toContain('Old study'));
      expect(t.text()).toContain(revoke);
      expect(t.text()).toContain('Ada');
      await t.click(/^Confirm stop sharing$/);
      await vi.waitFor(() => expect(t.text()).toContain('New study'));
      expect(t.text()).not.toContain('Old study');
      await t.click(/^Confirm stop sharing$/);
      await vi.waitFor(() => expect(bodies(f).at(-1)?.body.confirm).toEqual(['fresh']));
      expect(bodies(f)[1]?.body.confirm).toEqual(['old']);
    } finally {
      t.unmount();
    }
  });
  it('creates a study without a machine override', async () => {
    const f = fetching();
    const t = await mount(
      CreateStudy,
      () => ({}),
      '/',
      (c) =>
        c.setQueryData(keys.agents('w'), [
          {
            id: 'a1',
            name: 'Solo agent',
            visibility: 'workspace',
            owner_id: 'u1',
            stage: 'grounding',
            archived_at: null,
          },
        ]),
    );
    try {
      expect(t.text()).not.toContain('Machines');
      await t.fill('Describe your study', 'Question');
      await t.click(/^Assignees$/);
      await t.click(/^SSolo agent$/);
      await t.submit();
      const body = bodies(f).find((c) => c.path === '/api/cards')!.body;
      expect(body).not.toHaveProperty('machine');
    } finally {
      t.unmount();
    }
  });
  it('shows the study machine and notice without a machine selector', async () => {
    const f = fetching();
    const t = await mount(StudyDetail, () => ({ id: 'c' }));
    try {
      expect(t.text()).not.toContain('Runs on');
      await t.click(/^Toggle details$/);
      await t.click(/^Properties$/);
      expect(t.text()).toMatch(/Runs on\s*Bench/);
      expect(t.text()).toContain(
        "This study's machine is no longer shared with you; choose another.",
      );
      expect(t.all().some((n) => n.props['aria-label'] === 'Machine')).toBe(false);
      expect(bodies(f)).toHaveLength(0);
    } finally {
      t.unmount();
    }
  });
  it('omits a deleted runtime snapshot from the run card', async () => {
    fetching();
    const t = await mount(AgentRunCard, () => ({
      study: 'Study',
      position: 1,
      run: {
        id: 'run',
        assignment: '',
        board_column: 'grounding',
        runtime_id: null,
        machine_name: 'Old bench',
        machine_owner_id: 'u2',
        role: 'leader',
        harness: 'claude',
        attempt: 0,
        max_attempts: 1,
        status: 'completed',
      } as AgentRun,
      runtime: null,
      studyId: 'c',
    }));
    try {
      expect(t.text()).not.toContain('Old bench (Ada)');
    } finally {
      t.unmount();
    }
  });
  it('saves chosen colleagues per checked CLI and clears an unchecked CLI', async () => {
    const f = fetching();
    const t = await mount(
      MachinesView,
      () => ({ machineId: 'd1' }),
      '/',
      (c) =>
        c.setQueryData(keys.runtimes('w'), [
          runtime({ harness: 'claude' }),
          runtime({ id: 'r2', harness: 'codex', visibility: 'workspace' }),
        ]),
    );
    try {
      await change(t, 'Share', 'chosen');
      await change(t, 'Share Claude Code', ['r1']);
      await change(t, 'Share with Ada', ['u2']);
      await t.click(/^Save sharing$/);
      await vi.waitFor(() => expect(bodies(f)).toHaveLength(2));
      expect(bodies(f).map((c) => c.body)).toEqual([
        { visibility: 'private', shared_with: ['u2'] },
        { visibility: 'private', shared_with: [] },
      ]);
    } finally {
      t.unmount();
    }
  });
  it('does not send a queued CLI update or revive a dialog after switching machines', async () => {
    let finish!: (r: Response) => void;
    const f = vi.fn((_p, init) =>
      init?.method === 'PUT'
        ? new Promise<Response>((resolve) => {
            finish = resolve;
          })
        : Promise.resolve(new Response('[]')),
    );
    vi.stubGlobal('fetch', f);
    const id = ref('d1');
    const t = await mount(
      MachinesView,
      () => ({ machineId: id.value }),
      '/',
      (c) =>
        c.setQueryData(keys.runtimes('w'), [
          runtime(),
          runtime({ id: 'r2', harness: 'codex' }),
          runtime({ id: 'other', daemon_id: 'other', device_name: 'Other' }),
        ]),
    );
    try {
      await change(t, 'Share', 'workspace');
      await change(t, 'Share Claude Code', ['r1', 'r2']);
      await t.click(/^Save sharing$/);
      await vi.waitFor(() => expect(bodies(f)).toHaveLength(1));
      id.value = 'other';
      await nextTick();
      finish(
        new Response(
          JSON.stringify({
            affected: [{ run_id: 'stale', study_title: 'Stale study', colleague: 'Ada' }],
          }),
          { status: 409 },
        ),
      );
      await nextTick();
      await nextTick();
      expect(t.text()).not.toContain('Stale study');
      expect(bodies(f)).toHaveLength(1);
    } finally {
      t.unmount();
    }
  });
  it('fences a queued save across workspace switches even when returning to the same machine', async () => {
    let finish!: (r: Response) => void;
    const f = vi.fn((_p, init) =>
      init?.method === 'PUT'
        ? new Promise<Response>((resolve) => {
            finish = resolve;
          })
        : Promise.resolve(new Response('[]')),
    );
    vi.stubGlobal('fetch', f);
    const t = await mount(
      MachinesView,
      () => ({ machineId: 'd1' }),
      '/',
      (c) =>
        c.setQueryData(keys.runtimes('w'), [runtime(), runtime({ id: 'r2', harness: 'codex' })]),
    );
    try {
      await change(t, 'Share', 'workspace');
      await change(t, 'Share Claude Code', ['r1', 'r2']);
      await t.click(/^Save sharing$/);
      await vi.waitFor(() => expect(bodies(f)).toHaveLength(1));
      workspaceId.value = 'other';
      await nextTick();
      workspaceId.value = 'w';
      await nextTick();
      finish(new Response('{}'));
      await nextTick();
      await nextTick();
      expect(bodies(f)).toHaveLength(1);
    } finally {
      t.unmount();
    }
  });
  it('renders the server count for all active runtime runs', async () => {
    const f = fetching();
    const t = await mount(
      MachinesView,
      () => ({ machineId: 'd1' }),
      '/',
      (c) => c.setQueryData(keys.runtimes('w'), [runtime({ active_runs: 3 })]),
      false,
    );
    try {
      const row = t
        .all()
        .find((n) => n.tag === 'tbody')!
        .children.find((n) => n.tag === 'tr')!;
      expect(textOf(row.children[2]!)).toBe('3');
      expect(t.text()).not.toContain('Colleagues’ runs');
      expect(f.mock.calls.some(([path]) => String(path).includes('/colleagues'))).toBe(false);
    } finally {
      t.unmount();
    }
  });
  it('keeps a sharing draft when machine health refreshes', async () => {
    const f = fetching();
    const t = await mount(MachinesView, () => ({ machineId: 'd1' }));
    try {
      await change(t, 'Share', 'chosen');
      await change(t, 'Share Claude Code', ['r1']);
      await change(t, 'Share with Ada', ['u2']);
      t.queryClient.setQueryData(keys.runtimes('w'), [
        runtime({ status: 'online', last_seen_at: '2026-10-26T10:00:00Z' }),
      ]);
      await nextTick();
      await t.click(/^Save sharing$/);
      await vi.waitFor(() =>
        expect(bodies(f)[0]?.body).toEqual({ visibility: 'private', shared_with: ['u2'] }),
      );
    } finally {
      t.unmount();
    }
  });
});
