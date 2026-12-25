import { afterEach, describe, expect, it, vi } from 'vitest';
import { createRenderer, createSSRApp, h, nextTick, ref, ssrContextKey, type Component } from 'vue';
import { renderToString } from '@vue/server-renderer';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import AssignPicker from '../../ui/AssignPicker.vue';
import TeamDetail from '../teams/TeamDetail.vue';
import TeamsView from '../teams/TeamsView.vue';
import { timeAgo } from '../../lib/studies';
import AgentsView from '../agents/AgentsView.vue';
import CreateStudy from './CreateStudy.vue';
import StudyDetail from './StudyDetail.vue';
import StudyParticipants from './StudyParticipants.vue';
import { workspaceId } from '../../api/session';
import { keys } from '../../api/keys';
import type { Picked, Range } from '../../lib/studies';

vi.mock('../coresearch/Aristotle.vue', () => ({ default: { render: () => null } }));

vi.mock('../../ui/CompactSelect.vue', () => ({
  default: {
    props: ['modelValue', 'options', 'label'],
    emits: ['update:modelValue'],
    render(this: any) {
      return h(
        'select',
        {
          'aria-label': this.label,
          value: this.modelValue,
          onChange: (event: any) => this.$emit('update:modelValue', event.target.value),
        },
        this.options.map((option: any) =>
          h('option', { value: option.value, disabled: option.disabled }, option.label),
        ),
      );
    },
  },
}));

const member = (name: string) => ({
  name,
  role: `${name} role`,
  agent: { models: { claude: 'sonnet', codex: 'gpt-5' }, instructions: '' },
});
const manifest = (name: string, stage: string) => ({
  name,
  description: `${name} description`,
  domain: '',
  stage,
  leader: member('lead'),
  auditor: member('auditor'),
  members: [member('scout')],
  criteria: [],
  steps: 12,
});
const storeTeam = (id: string, name: string, stage: string, source: string, added = false) => ({
  id,
  created_at: '2026-10-21T10:00:00Z',
  name,
  source,
  domain: '',
  stage,
  manifest: manifest(name, stage),
  added,
});

function client() {
  workspaceId.value = 'w';
  const c = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity, gcTime: Infinity } },
  });
  c.setQueryData(keys.me, { id: 'u1' });
  c.setQueryData(keys.agents('w'), [
    {
      id: 'a1',
      name: 'Solo agent',
      visibility: 'workspace',
      owner_id: 'u1',
      stage: 'hypotheses',
      archived_at: null,
    },
    {
      id: 'a2',
      name: 'Aristotle',
      visibility: 'workspace',
      owner_id: 'u1',
      stage: 'grounding',
      archived_at: null,
      built_in_key: 'aristotle',
    },
    {
      id: 'a3',
      name: 'Team copy',
      visibility: 'workspace',
      owner_id: 'u1',
      stage: 'grounding',
      archived_at: null,
      team_member: true,
    },
    {
      id: 'a4',
      name: 'Colleague private',
      visibility: 'private',
      owner_id: 'u2',
      stage: 'grounding',
      archived_at: null,
    },
    {
      id: 'a5',
      name: 'Retired agent',
      visibility: 'workspace',
      owner_id: 'u1',
      stage: 'grounding',
      archived_at: '2026-10-20T10:00:00Z',
    },
  ]);
  c.setQueryData(keys.members('w'), [{ user_id: 'u2', name: 'Colleague', email: 'c@lab.test' }]);
  c.setQueryData(keys.teams('w', '', ''), [
    storeTeam('t1', 'Hypotheses Team', 'hypotheses', 'shipped'),
    storeTeam('t2', 'My Team', 'grounding', 'uploaded', true),
  ]);
  c.setQueryData(keys.team('w', 't1'), {
    id: 't1',
    uploaded_by: null,
    visibility: 'workspace',
    manifest: manifest('Hypotheses Team', 'hypotheses'),
  });
  c.setQueryData(keys.team('w', 't2'), {
    id: 't2',
    uploaded_by: 'u1',
    visibility: 'private',
    manifest: manifest('My Team', 'grounding'),
  });
  return c;
}

afterEach(() => {
  workspaceId.value = '';
  vi.unstubAllGlobals();
});

async function ssr(component: Component, props: Record<string, unknown>, path: string) {
  const queryClient = client();
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/teams', component: TeamsView },
      { path: '/teams/:id', component: TeamDetail },
      { path: '/agents', component: TeamsView },
    ],
  });
  await router.push(path);
  await router.isReady();
  const app = createSSRApp({ render: () => h(component, props) });
  app.use(VueQueryPlugin, { queryClient });
  app.use(router);
  try {
    return await renderToString(app);
  } finally {
    queryClient.clear();
  }
}

// A DOM-free renderer: enough of a tree to mount a component, find a button by
// its text and call its click handler.
type Node = {
  tag: string;
  style: Record<string, unknown>;
  text: string;
  props: Record<string, unknown>;
  children: Node[];
  parent: Node | null;
  addEventListener(): void;
  removeEventListener(): void;
  querySelector(): null;
  querySelectorAll(): Node[];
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
    style: {},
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
    querySelectorAll: () => [],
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
) {
  const g = globalThis as { document?: unknown };
  g.document ??= { addEventListener() {}, removeEventListener() {} };
  vi.stubGlobal('window', { innerWidth: 1512, addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal('Document', class {});
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal('ShadowRoot', class {});
  const queryClient = client();
  seed?.(queryClient);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:p(.*)*', component: TeamsView }],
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
    all(root).find((n) => n.tag === 'button' && label.test(textOf(n).trim()));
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
  const change = async (label: string, value: string) => {
    const field = all(root).find((n) => n.props['aria-label'] === label);
    expect(field, label).toBeTruthy();
    (field!.props.onChange as (event: unknown) => void)({ target: { value } });
    await nextTick();
  };
  const alert = (label: string) => {
    const group = all(root).find((n) => n.props['aria-label'] === label);
    const shown = group && all(group).find((n) => n.props.role === 'alert');
    return shown ? textOf(shown).trim() : undefined;
  };
  const submit = async () => {
    const form = all(root).find((n) => n.tag === 'form');
    await (form!.props.onSubmit as (event: unknown) => Promise<void>)({ preventDefault() {} });
    await nextTick();
  };
  return {
    queryClient,
    text: () => textOf(root),
    nodes: () => all(root),
    button,
    click,
    input,
    fill,
    change,
    alert,
    submit,
    unmount: () => {
      app.unmount();
      queryClient.clear();
    },
  };
}

async function openStudySurface(t: Awaited<ReturnType<typeof mount>>, label: RegExp) {
  const toggle = t.nodes().find((n) => n.props['aria-label'] === 'Toggle details');
  if (toggle?.props['aria-pressed'] === false) {
    (toggle.props.onClick as () => void)();
    await nextTick();
  }
  await t.click(label);
}

async function mountPicker(agents = false, lastSet: Picked | null = null, oneAgent = false) {
  const assignee = ref<Picked | null>(null);
  const range = ref<Range>({ from: 'grounding', to: 'validation' });
  const mounted = await mount(AssignPicker, () => ({
    modelValue: assignee.value,
    'onUpdate:modelValue': (v: Picked | null) => (assignee.value = v),
    range: range.value,
    'onUpdate:range': (v: Range) => (range.value = v),
    agents,
    lastSet,
    oneAgent,
  }));
  return { ...mounted, assignee, range };
}

describe('AssignPicker', () => {
  it('returns to the Stages pill once one stage is chosen', async () => {
    const focused: string[] = [];
    const range = ref<Range>({ from: 'grounding', to: 'grounding' });
    const p = await mount(AssignPicker, () => ({
      modelValue: null,
      range: range.value,
      'onUpdate:range': (value: Range) => (range.value = value),
      oneAgent: true,
      singleStage: true,
    }));
    try {
      const root = p.nodes().find((n) => n.props.class?.toString().includes('assign'))!;
      expect(root).toBeTruthy();
      root.querySelector = ((selector: string) => ({
        focus: () => focused.push(selector),
      })) as never;
      const pill = p.nodes().find((n) => n.props.class?.toString().includes('stages-pill'))!;
      (pill.props.onClick as () => void)();
      await nextTick();
      focused.length = 0;
      await p.click(/^Hypotheses/);
      expect(range.value).toEqual({ from: 'hypotheses', to: 'hypotheses' });
      expect(focused).toEqual(['.stages-pill']);
    } finally {
      p.unmount();
    }
  });

  it('shows saved Agent and Team icons in the picker', async () => {
    const assignee = ref<Picked | null>(null);
    const range = ref<Range>({ from: 'grounding', to: 'validation' });
    const p = await mount(
      AssignPicker,
      () => ({
        modelValue: assignee.value,
        'onUpdate:modelValue': (value: Picked | null) => (assignee.value = value),
        range: range.value,
        'onUpdate:range': (value: Range) => (range.value = value),
        oneAgent: true,
      }),
      '/',
      (client) => {
        client.setQueryData(keys.agents('w'), [
          {
            id: 'a',
            name: 'Scientist',
            harness: 'claude',
            avatar_url: 'emoji:🧬',
            visibility: 'workspace',
            owner_id: 'u1',
            stage: 'grounding',
            archived_at: null,
          },
        ]);
        client.setQueryData(keys.teams('w', '', ''), [
          {
            ...storeTeam('t', 'Grounding Team', 'grounding', 'shipped'),
            avatar_url: 'emoji:🔬',
            agent_clis: ['claude', 'codex'],
            leader_cli: 'codex',
          },
        ]);
        client.setQueryData(keys.runtimes('w'), [
          { owner_id: 'u1', harness: 'claude', status: 'online', unhealthy_reason: null },
          { owner_id: 'u1', harness: 'codex', status: 'online', unhealthy_reason: null },
        ]);
      },
    );
    try {
      await p.click(/Built-in Teams/);
      expect(p.text()).toContain('🧬');
      expect(p.text()).toContain('🔬');
      expect(p.nodes().some((n) => n.props['aria-label'] === 'Claude Code')).toBe(true);
      expect(p.nodes().some((n) => n.props['aria-label'] === 'Codex')).toBe(true);
      expect(
        all(p.button(/Grounding Team/)!).filter((n) => n.props.class === 'picker-cli'),
      ).toHaveLength(1);
      expect(
        all(p.button(/Grounding Team/)!).some((n) => n.props.title === 'Team leader: Codex'),
      ).toBe(true);
      expect(all(p.button(/Scientist/)!).some((n) => n.props['aria-label'] === 'CLI online')).toBe(
        true,
      );
      expect(
        all(p.button(/Grounding Team/)!).some((n) => n.props['aria-label'] === 'Team CLIs online'),
      ).toBe(true);
      await p.click(/Scientist/);
      expect(all(p.button(/Scientist/)!).some((n) => n.props['aria-label'] === 'CLI online')).toBe(
        true,
      );
    } finally {
      p.unmount();
    }
  });

  it('does not show online status for unhealthy or another member’s runtimes', async () => {
    const assignee = ref<Picked | null>(null);
    const range = ref<Range>({ from: 'grounding', to: 'validation' });
    const p = await mount(
      AssignPicker,
      () => ({
        modelValue: assignee.value,
        'onUpdate:modelValue': (value: Picked | null) => (assignee.value = value),
        range: range.value,
        'onUpdate:range': (value: Range) => (range.value = value),
        oneAgent: true,
      }),
      '/',
      (client) => {
        client.setQueryData(keys.agents('w'), [
          {
            id: 'a',
            name: 'Scientist',
            harness: 'claude',
            visibility: 'workspace',
            owner_id: 'u1',
            stage: 'grounding',
            archived_at: null,
          },
        ]);
        client.setQueryData(keys.teams('w', '', ''), [
          { ...storeTeam('t', 'Grounding Team', 'grounding', 'shipped'), agent_clis: ['codex'] },
        ]);
        client.setQueryData(keys.runtimes('w'), [
          { owner_id: 'u1', harness: 'claude', status: 'online', unhealthy_reason: 'sign_in' },
          { owner_id: 'u2', harness: 'codex', status: 'online', unhealthy_reason: null },
        ]);
      },
    );
    try {
      await p.click(/Built-in Teams/);
      expect(p.nodes().some((n) => n.props['aria-label'] === 'CLI online')).toBe(false);
      expect(p.nodes().some((n) => n.props['aria-label'] === 'Team CLIs online')).toBe(false);
    } finally {
      p.unmount();
    }
  });

  it('offers only Teams and Team sets', async () => {
    const p = await mountPicker();
    try {
      await p.click(/Built-in Teams/);
      const menu = p.text();
      expect(menu).toContain('Teams');
      expect(menu).toContain('Hypotheses Team');
      expect(menu).toContain('My Team');
      expect(menu).toContain('Team sets');
      expect(menu).not.toContain('Unassigned');
      expect(menu).not.toContain('Members');
      expect(menu).not.toContain('Colleague');
      expect(menu).not.toContain('Agents');
      expect(menu).not.toContain('Solo agent');
    } finally {
      p.unmount();
    }
  });

  it('still offers agents to an Autoresearch', async () => {
    const p = await mountPicker(true);
    try {
      await p.click(/Unassigned/);
      expect(p.text()).toContain('Solo agent');
    } finally {
      p.unmount();
    }
  });

  it('keeps a Team set with one Team end to end', async () => {
    const p = await mountPicker(false, { type: 'team', teams: { hypotheses: 't1' } });
    try {
      await p.click(/Built-in Teams/);
      await p.click(/Your last set/);
      expect(p.assignee.value).toEqual({ type: 'team', teams: { hypotheses: 't1' } });
      expect(p.range.value).toEqual({ from: 'grounding', to: 'validation' });
      expect(p.text()).toContain('Your Team set');
    } finally {
      p.unmount();
    }
  });

  it('offers a study one agent the researcher may use', async () => {
    const p = await mountPicker(false, null, true);
    try {
      await p.click(/Built-in Teams/);
      const groups = p
        .nodes()
        .filter((n) => n.props.class === 'menu-group')
        .map((n) => textOf(n));
      expect(groups).toEqual(['Built-in Teams', 'Custom Teams', 'Team sets', 'Agents']);
      const menu = p.text();
      expect(menu.slice(menu.indexOf('Agents'))).toContain('Solo agent');
      for (const visible of ['Team copy']) expect(menu).toContain(visible);
      for (const hidden of ['Aristotle', 'Colleague private', 'Retired agent'])
        expect(menu).not.toContain(hidden);
      expect(menu).not.toContain('Manage agents');
      await p.click(/^SSolo agent$/);
      expect(p.assignee.value).toEqual({ type: 'agent', id: 'a1' });
      expect(p.range.value).toEqual({ from: 'hypotheses', to: 'hypotheses' });
      expect(p.button(/^Hypotheses$/)?.props.disabled).toBe(true);
    } finally {
      p.unmount();
    }
  });

  it('opens the new study picker with no checked stage until the first choice', async () => {
    const p = await mountPicker(false, null, true);
    try {
      await p.click(/^Stages$/);
      expect(p.button(/^Stages$/)).toBeTruthy();
      expect(p.range.value).toEqual({ from: 'grounding', to: 'validation' });
      expect(
        p
          .nodes()
          .filter((n) => n.props.role === 'menuitemcheckbox' && n.props['aria-checked'] === false),
      ).toHaveLength(4);
      await p.click(/^Validation$/);
      expect(p.button(/^Validation$/)).toBeTruthy();
      expect(p.range.value).toEqual({ from: 'validation', to: 'validation' });
      await p.click(/^Grounding$/);
      expect(p.button(/^Grounding → Validation$/)).toBeTruthy();
    } finally {
      p.unmount();
    }
  });

  it('shows the first selected stage icon for both a range and a single stage', async () => {
    const p = await mountPicker();
    try {
      for (const range of [
        { from: 'hypotheses', to: 'validation' },
        { from: 'experimentation', to: 'experimentation' },
        { from: 'validation', to: 'validation' },
      ]) {
        p.range.value = range;
        await nextTick();
        const pill = p.nodes().find((n) => String(n.props.class).includes('stages-pill'))!;
        expect(
          all(pill).some((n) => String(n.props.class).includes(`stage-picker-icon--${range.from}`)),
        ).toBe(true);
      }
    } finally {
      p.unmount();
    }
  });

  it('selects a continuous range of stages from the stage menu', async () => {
    const p = await mountPicker();
    try {
      await p.click(/Grounding → Validation/);
      expect(
        p
          .nodes()
          .filter((n) => n.props.role === 'menuitemcheckbox' && n.props['aria-checked'] === true),
      ).toHaveLength(4);
      await p.click(/^Validation$/);
      expect(p.range.value).toEqual({ from: 'grounding', to: 'experimentation' });
      await p.click(/^Grounding$/);
      expect(p.range.value).toEqual({ from: 'hypotheses', to: 'experimentation' });
      await p.click(/^Validation$/);
      expect(p.range.value).toEqual({ from: 'hypotheses', to: 'validation' });
    } finally {
      p.unmount();
    }
  });
});

describe('new agent model picker', () => {
  it('shows availability only for a healthy online runtime of the current researcher', async () => {
    const t = await mount(
      AgentsView,
      () => ({}),
      '/agents',
      (c) => {
        c.setQueryData(keys.agents('w'), [
          {
            id: 'a',
            name: 'Claude agent',
            harness: 'claude',
            owner_id: 'u1',
            stage: 'grounding',
            archived_at: null,
            updated_at: '2026-01-01',
            description: '',
          },
          {
            id: 'b',
            name: 'Codex agent',
            harness: 'codex',
            owner_id: 'u1',
            stage: 'grounding',
            archived_at: null,
            updated_at: '2026-01-01',
            description: '',
          },
        ]);
        c.setQueryData(keys.runtimes('w'), [
          { owner_id: 'u1', harness: 'claude', status: 'online', unhealthy_reason: 'sign_in' },
          { owner_id: 'u1', harness: 'codex', status: 'online', unhealthy_reason: null },
        ]);
      },
    );
    try {
      expect(t.nodes().filter((n) => n.props['aria-label'] === 'Active')).toHaveLength(1);
      expect(t.nodes().filter((n) => n.props['aria-label'] === 'Inactive')).toHaveLength(1);
      expect(t.text()).not.toContain('Status');
    } finally {
      t.unmount();
    }
  });
  it('uses the selected harness models and resets the model when the harness changes', async () => {
    const t = await mount(
      AgentsView,
      () => ({ create: true }),
      '/agents/new',
      (c) => {
        c.setQueryData(keys.agents('w'), []);
        c.setQueryData(keys.runtimes('w'), [
          {
            owner_id: 'u1',
            status: 'online',
            harness: 'claude',
            models: [
              { value: 'default', label: 'Default (recommended)' },
              { value: 'opus', label: 'Opus' },
            ],
          },
          {
            owner_id: 'u1',
            status: 'online',
            harness: 'codex',
            models: [{ value: 'gpt', label: 'GPT' }],
          },
        ]);
      },
    );
    try {
      expect(t.text()).toContain('Create Agent');
      expect(t.text()).not.toContain('Start blank');
      expect(t.text()).not.toContain('Build with AI');
      const picker = () =>
        t.nodes().find((n) => String(n.props['aria-label']).startsWith('Model:'))!;
      expect(picker().props['aria-label']).toBe('Model: Default (Recommended)');
      await (picker().props.onClick as () => Promise<void>)();
      await nextTick();
      expect(
        t.nodes().find((n) => n.props['aria-label'] === 'Model options')?.props.style,
      ).toMatchObject({ bottom: 'calc(100% + 8px)' });
      expect(
        t.nodes().filter((n) => n.props.role === 'option' && /default/i.test(textOf(n))),
      ).toHaveLength(1);
      await t.click(/^Opus$/);
      expect(picker().props['aria-label']).toBe('Model: Opus');
      const harness = t.nodes().find((n) => n.props['aria-label'] === 'Harness: Claude Code')!;
      expect(harness).toBeDefined();
      await (harness.props.onClick as () => Promise<void>)();
      await nextTick();
      expect(
        t.nodes().find((n) => n.props['aria-label'] === 'Harness options')?.props.style,
      ).toMatchObject({ bottom: 'calc(100% + 8px)' });
      await t.click(/^Codex$/);
      expect(picker().props['aria-label']).toBe('Model: Default');
      await (picker().props.onClick as () => Promise<void>)();
      await nextTick();
      expect(t.text()).toContain('GPT');
      expect(t.text()).not.toContain('Opus');
    } finally {
      t.unmount();
    }
  });
});

describe('Teams table', () => {
  it('lists Name, Agents, Stage, Source and Last updated, with no Domain column', async () => {
    const t = await mount(
      TeamsView,
      () => ({}),
      '/teams',
      (c) => {
        c.setQueryData(keys.teams('w', '', ''), [
          storeTeam('t1', 'Grounding Team', 'grounding', 'shipped'),
        ]);
      },
    );
    try {
      const headers = t
        .nodes()
        .filter((n) => n.tag === 'th')
        .map(textOf);
      expect(headers.map((h) => h.trim())).toEqual([
        'Name',
        'Agents',
        'Stage',
        'Source',
        'Last updated',
      ]);
      const cells = t
        .nodes()
        .filter((n) => n.tag === 'td')
        .map(textOf);
      expect(cells.at(-1)).toBe(timeAgo('2026-10-21T10:00:00Z'));
      expect(cells.join(' ')).not.toContain('General-purpose');
    } finally {
      t.unmount();
    }
  });
});

describe('a Team of the proof stage', () => {
  const proofManifest = {
    ...manifest('Proof Team', 'proof'),
    auditor: { name: '', role: '', agent: { instructions: '' } },
  };
  const seed = (c: QueryClient) => {
    const teams = [
      { ...storeTeam('p', 'Proof Team', 'proof', 'shipped'), manifest: proofManifest },
      storeTeam('g', 'Grounding Team', 'grounding', 'shipped'),
    ];
    c.setQueryData(keys.teams('w', '', ''), teams);
    c.setQueryData(keys.team('w', 'p'), {
      id: 'p',
      uploaded_by: null,
      visibility: 'workspace',
      manifest: proofManifest,
    });
  };

  it('shows its members, no auditor and no New study', async () => {
    const t = await mount(TeamDetail, () => ({ id: 'p' }), '/teams/p', seed);
    try {
      const cards = t.nodes().filter((n) => n.props.class === 'canvas-agent');
      expect(cards).toHaveLength(2);
      expect(t.text()).toContain('2 agents');
      expect(t.text()).not.toContain('Auditor');
      expect(t.button(/^New study$/)).toBeUndefined();
      expect(t.button(/^Add Team$/)).toBeUndefined();
    } finally {
      t.unmount();
    }
  });

  it('is not offered to a study', async () => {
    const t = await mount(
      AssignPicker,
      () => ({ modelValue: null, range: { from: 'grounding', to: 'validation' } }),
      '/',
      seed,
    );
    try {
      (t.nodes().find((n) => /assignee-pill/.test(String(n.props.class)))!.props.onClick as () => void)();
      await nextTick();
      expect(t.text()).toContain('Grounding Team');
      expect(t.text()).not.toContain('Proof Team');
    } finally {
      t.unmount();
    }
  });

  it('has agents that never draft a study', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response('[]', { status: 200 })),
    );
    for (const [stage, name] of [
      ['proof', 'Agent'],
      ['grounding', 'Algebra agent'],
    ]) {
      const t = await mount(
        CreateStudy,
        () => ({ assignee: { type: 'agent', id: 'x' } }),
        '/',
        (c) => {
          seedStudy(c);
          c.setQueryData(keys.agents('w'), [
            {
              id: 'x',
              name: 'Algebra agent',
              visibility: 'workspace',
              owner_id: 'u1',
              stage,
              archived_at: null,
            },
          ]);
        },
      );
      try {
        await t.click(/^Switch to Agent$/);
        expect(t.nodes().some((n) => n.props['aria-label'] === `Created by agent: ${name}`)).toBe(
          true,
        );
      } finally {
        t.unmount();
      }
    }
  });
});

describe('Team availability', () => {
  it('shows a Team as inactive without all of its healthy runtimes', async () => {
    const t = await mount(
      TeamsView,
      () => ({}),
      '/teams',
      (c) => {
        c.setQueryData(keys.teams('w', '', ''), [
          {
            ...storeTeam('t1', 'Grounding Team', 'grounding', 'shipped'),
            agent_clis: ['codex', 'claude'],
          },
        ]);
        c.setQueryData(keys.runtimes('w'), [
          { owner_id: 'u1', harness: 'codex', status: 'online' },
        ]);
      },
    );
    try {
      expect(t.nodes().some((n) => n.props['aria-label'] === 'Inactive')).toBe(true);
      expect(t.nodes().some((n) => n.props['aria-label'] === 'Active')).toBe(false);
    } finally {
      t.unmount();
    }
  });
  it('shows a Team as active when all of its runtimes are healthy', async () => {
    const t = await mount(
      TeamsView,
      () => ({}),
      '/teams',
      (c) => {
        c.setQueryData(keys.teams('w', '', ''), [
          { ...storeTeam('t1', 'Grounding Team', 'grounding', 'shipped'), agent_clis: ['codex'] },
        ]);
        c.setQueryData(keys.runtimes('w'), [
          { owner_id: 'u1', harness: 'codex', status: 'online' },
        ]);
      },
    );
    try {
      expect(t.nodes().some((n) => n.props['aria-label'] === 'Active')).toBe(true);
    } finally {
      t.unmount();
    }
  });
});

describe('TeamDetail', () => {
  it('does not show the built-in label in the Team header', async () => {
    const t = await mount(TeamDetail, () => ({ id: 't1' }), '/teams/t1');
    try {
      expect(
        t.nodes().some((n) => n.props.class === 'agent-status' && textOf(n).includes('Built in')),
      ).toBe(false);
    } finally {
      t.unmount();
    }
  });
  it('links a built-in Team member to its agent page instead of a CLI picker', async () => {
    const payload = {
      id: 't1',
      uploaded_by: null,
      visibility: 'workspace',
      manifest: manifest('Hypotheses Team', 'hypotheses'),
      my_agents: { lead: { id: 'my-leader', name: 'lead', harness: 'claude', model: 'sonnet' } },
    };
    const fetch = vi.fn(async (path: RequestInfo | URL) => {
      const result = String(path).startsWith('/api/teams?')
        ? [storeTeam('t1', 'Hypotheses Team', 'hypotheses', 'shipped')]
        : String(path).startsWith('/api/agents')
          ? []
          : payload;
      return new Response(JSON.stringify(result), { status: 200 });
    });
    vi.stubGlobal('fetch', fetch);
    const t = await mount(
      TeamDetail,
      () => ({ id: 't1' }),
      '/teams/t1',
      (client) => {
        client.setQueryData(keys.team('w', 't1'), payload);
      },
    );
    try {
      const breadcrumb = t.nodes().find((n) => n.props['aria-label'] === 'Team navigation')!;
      expect(textOf(breadcrumb)).toContain('Hypotheses Team');
      expect(all(breadcrumb).find((n) => n.tag === 'a')?.props.href).toBe('/teams');
      await vi.waitFor(() => expect(t.text()).toContain('Details →'));
      const header = t.nodes().find((n) => n.props.class === 'agent-meta')!;
      expect(textOf(header)).toContain('Claude Code');
      expect(textOf(header)).not.toContain('General-purpose');
      const inspector = t.nodes().find((n) => n.props['aria-label'] === 'Agent details')!;
      const details = all(inspector).find((n) => n.tag === 'a');
      expect(details?.props.href).toBe('/agents/my-leader');
      expect(textOf(details!)).toContain('Details');
      expect(textOf(inspector)).not.toContain('CLI');
      expect(t.nodes().some((n) => String(n.props['aria-label']).startsWith('CLI:'))).toBe(false);
    } finally {
      t.unmount();
    }
  });

  it('lets the Team owner edit the profile and choose workspace access', async () => {
    const fetch = vi.fn(
      async (path: RequestInfo | URL, init?: RequestInit) =>
        new Response(
          init?.method === 'PATCH'
            ? '{"id":"t2"}'
            : String(path).startsWith('/api/teams?')
              ? JSON.stringify([storeTeam('t2', 'My Team', 'grounding', 'uploaded', true)])
              : JSON.stringify({
                  id: 't2',
                  uploaded_by: 'u1',
                  visibility: 'private',
                  manifest: manifest('My Team', 'grounding'),
                }),
          { status: 200 },
        ),
    );
    vi.stubGlobal('fetch', fetch);
    const t = await mount(TeamDetail, () => ({ id: 't2' }), '/teams/t2');
    try {
      await t.click(/^Settings$/);
      await t.fill('Team name', 'Updated Team');
      await t.fill('Team description', 'Updated description');
      await t.submit();
      expect(fetch).toHaveBeenCalledWith(
        '/api/teams/t2',
        expect.objectContaining({
          method: 'PATCH',
          body: JSON.stringify({ name: 'Updated Team', description: 'Updated description' }),
        }),
      );
      await t.click(/^Access$/);
      const workspace = t.nodes().find((n) => n.tag === 'input' && n.props.value === 'workspace')!;
      (workspace.props['onUpdate:modelValue'] as (value: string) => void)('workspace');
      await nextTick();
      await t.submit();
      expect(fetch).toHaveBeenCalledWith(
        '/api/teams/t2',
        expect.objectContaining({
          method: 'PATCH',
          body: JSON.stringify({ visibility: 'workspace' }),
        }),
      );
    } finally {
      t.unmount();
    }
  });
  it('keeps a colleague’s shared Team read-only', async () => {
    const t = await mount(
      TeamDetail,
      () => ({ id: 't2' }),
      '/teams/t2',
      (c) => {
        c.setQueryData(keys.team('w', 't2'), {
          id: 't2',
          uploaded_by: 'u2',
          visibility: 'workspace',
          manifest: manifest('My Team', 'grounding'),
        });
      },
    );
    try {
      expect(t.button(/^Delete Team$/)).toBeUndefined();
      await t.click(/^Settings$/);
      expect(t.nodes().find((n) => n.props['aria-label'] === 'Team name')?.props.readonly).toBe(
        true,
      );
      expect(t.button(/^Save changes$/)).toBeUndefined();
      await t.click(/^Access$/);
      expect(
        t
          .nodes()
          .filter((n) => n.tag === 'input')
          .every((n) => n.props.disabled === true),
      ).toBe(true);
    } finally {
      t.unmount();
    }
  });
  it('keeps scientific settings under General and provides Access settings', async () => {
    const t = await mount(TeamDetail, () => ({ id: 't2' }), '/teams/t2');
    try {
      await t.click(/^Settings$/);
      expect(t.text()).toContain('Details');
      expect(t.text()).toContain('Review criteria');
      expect(t.button(/^General$/)).toBeTruthy();
      expect(t.button(/^Access$/)).toBeTruthy();
      await t.click(/^Access$/);
      expect(t.text()).toContain('Who can use this Team');
    } finally {
      t.unmount();
    }
  });
  it('shows only this Team’s studies in searchable, collapsible work groups', async () => {
    const card = (id: string, title: string, team: string, board_column = 'grounding') => ({
      id,
      title,
      number: id === 'c1' ? 1 : 2,
      question: '',
      board_column,
      state: 'working',
      flag: '',
      ending: '',
      updated_at: '2026-10-25T10:00:00Z',
      teams: { grounding: { pack_id: team } },
    });
    const t = await mount(
      TeamDetail,
      () => ({ id: 't2' }),
      '/teams/t2',
      (c) => {
        c.setQueryData(keys.cards('w'), [
          card('c1', 'Selected study', 't2'),
          card('c2', 'Other study', 't1'),
        ]);
        c.setQueryData(keys.workspace('w'), { display_prefix: 'LAB' });
      },
    );
    try {
      await t.click(/^Work$/);
      expect(t.text()).toContain('Selected study');
      expect(t.text()).toContain('LAB-1');
      expect(t.text()).not.toContain('Other study');
      await t.fill('Search studies', 'missing');
      expect(t.text()).not.toContain('Selected study');
      await t.fill('Search studies', 'LAB-1');
      expect(t.text()).toContain('Selected study');
      await t.click(/^Grounding/);
      expect(t.text()).not.toContain('Selected study');
    } finally {
      t.unmount();
    }
  });
  it('inspects the selected agent in the team canvas', async () => {
    const t = await mount(TeamDetail, () => ({ id: 't2' }), '/teams/t2');
    try {
      expect(
        t.nodes().filter((n) => n.tag === 'button' && n.props['aria-pressed'] !== undefined),
      ).toHaveLength(3);
      expect(
        t
          .nodes()
          .filter((n) => n.props.role === 'tab')
          .map((n) => n.text),
      ).not.toContain('Agents');
      const inspector = () => t.nodes().find((n) => n.props['aria-label'] === 'Agent details')!;
      const textOf = (n: Node): string => n.text + n.children.map(textOf).join('');
      expect(textOf(inspector())).toContain('lead role');
      await t.click(/scout/);
      expect(textOf(inspector())).toContain('scout role');
      expect(textOf(inspector())).toContain('Edit skills');
    } finally {
      t.unmount();
    }
  });
  it('allows only an editable Team to choose an icon and saves it', async () => {
    const fetch = vi.fn(
      async (_path: RequestInfo | URL, init?: RequestInit) =>
        new Response(init?.method === 'PATCH' ? '{"id":"t2","avatar_url":"emoji:🦉"}' : '{}', {
          status: 200,
        }),
    );
    vi.stubGlobal('fetch', fetch);
    const builtIn = await mount(TeamDetail, () => ({ id: 't1' }), '/teams/t1');
    expect(builtIn.nodes().some((n) => n.props['aria-label'] === 'Change avatar')).toBe(false);
    builtIn.unmount();
    const own = await mount(TeamDetail, () => ({ id: 't2' }), '/teams/t2');
    try {
      const edit = own.nodes().find((n) => n.props['aria-label'] === 'Change avatar');
      expect(edit).toBeDefined();
      (edit!.props.onClick as () => void)();
      await nextTick();
      const emoji = own.nodes().find((n) => n.props['aria-label'] === '🦉');
      expect(emoji).toBeDefined();
      (emoji!.props.onClick as () => void)();
      await nextTick();
      expect(fetch).toHaveBeenCalledWith(
        '/api/teams/t2',
        expect.objectContaining({ method: 'PATCH', body: '{"avatar_url":"emoji:🦉"}' }),
      );
    } finally {
      own.unmount();
    }
  });
  it('shows the server refusal when a Team icon cannot be saved', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response('{"error":"Team is in use"}', { status: 409 })),
    );
    const own = await mount(TeamDetail, () => ({ id: 't2' }), '/teams/t2');
    try {
      (
        own.nodes().find((n) => n.props['aria-label'] === 'Change avatar')!.props
          .onClick as () => void
      )();
      await nextTick();
      (own.nodes().find((n) => n.props['aria-label'] === '🦉')!.props.onClick as () => void)();
      await new Promise((resolve) => setTimeout(resolve, 0));
      await nextTick();
      expect(own.text()).toContain('Team is in use');
    } finally {
      own.unmount();
    }
  });
  it('shows no Duplicate and no edit for a built-in Team', async () => {
    const t = await mount(TeamDetail, () => ({ id: 't1' }), '/teams/t1');
    try {
      expect(t.text()).toContain('Hypotheses Team');
      expect(t.button(/^Duplicate$/)).toBeFalsy();
      expect(t.text()).not.toContain('Add Team');
      expect(t.text()).not.toMatch(/Delete/);
      expect(t.text()).toContain('scout');
      expect(t.text()).not.toContain('Edit skills');
    } finally {
      t.unmount();
    }
  });

  it('keeps editing for a researcher’s own Team', async () => {
    const t = await mount(TeamDetail, () => ({ id: 't2' }), '/teams/t2');
    try {
      expect(t.button(/^Duplicate$/)).toBeFalsy();
      await t.click(/scout/);
      expect(t.text()).toContain('Edit skills');
    } finally {
      t.unmount();
    }
  });
});

describe('no versions', () => {
  it('no "Version" text renders in TeamsView or TeamDetail', async () => {
    for (const html of [
      await ssr(TeamsView, {}, '/teams'),
      await ssr(TeamDetail, { id: 't1' }, '/teams/t1'),
      await ssr(TeamDetail, { id: 't2' }, '/teams/t2'),
    ]) {
      expect(html).toContain('Team');
      expect(html).not.toMatch(/version/i);
    }
  });
});

function seedStudy(client: QueryClient, extra: Record<string, unknown> = {}) {
  client.setQueryData(keys.workspace('w'), { name: 'Lab' });
  client.setQueryData(keys.cards('w'), []);
  client.setQueryData(keys.runtimes('w'), []);
  client.setQueryData(keys.researches('w'), []);
  for (const key of [keys.comments, keys.events, keys.runs])
    client.setQueryData(key('w', 'c'), []);
  client.setQueryData(keys.records('w', 'c', 'grounding'), []);
  client.setQueryData(keys.card('w', 'c'), {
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
    ...extra,
  });
}

it('places study activity in a collapsed count toggle', async () => {
  const t = await mount(
    StudyDetail,
    () => ({ id: 'c' }),
    '/',
    (client) => {
      seedStudy(client);
      client.setQueryData(keys.events('w', 'c'), [
        {
          id: 1,
          workspace_id: 'w',
          card_id: 'c',
          type: 'card.created',
          actor_type: 'system',
          actor_id: null,
          payload: {},
          created_at: '2026-10-25T10:00:00Z',
        },
      ]);
    },
  );
  try {
    const group = t.nodes().find((n) => n.tag === 'details' && n.props.class === 'activity-group');
    expect(group).toBeTruthy();
    expect(group?.props.open).toBeFalsy();
    expect(t.text()).toContain('1 activity');
    expect(t.text()).toContain('Study created');
  } finally {
    t.unmount();
  }
});

it.each([
  ['its owner', 'u1', true],
  ['another member', 'u2', false],
])('offers the share menu to %s', async (_who, user, shown) => {
  const t = await mount(StudyDetail, () => ({ id: 'c' }), '/', (client) => {
    seedStudy(client);
    client.setQueryData(keys.me, { id: user });
  });
  try {
    expect(t.nodes().some((n) => n.props['aria-label'] === 'Share')).toBe(shown);
  } finally {
    t.unmount();
  }
});

it('does not put validation status lines above study activity', async () => {
  const t = await mount(
    StudyDetail,
    () => ({ id: 'c' }),
    '/',
    (client) => {
      seedStudy(client, { state: 'done', board_column: 'validation' });
      client.setQueryData(
        [...keys.recordsAll('w', 'c'), 'kind', 'validation_status'],
        [
          {
            id: 'v1',
            kind: 'validation_status',
            round: 1,
            superseded_at: null,
            body: {
              final: true,
              hypothesis: 'A testable hypothesis',
              status: 'inconclusive',
              reasons: ['no test reported'],
            },
          },
        ],
      );
    },
  );
  try {
    expect(t.nodes().some((n) => n.tag === 'ul' && n.props['aria-label'] === 'Validation')).toBe(
      false,
    );
    await openStudySurface(t, /^Review$/);
  } finally {
    t.unmount();
  }
});

it('only sends messages from the composer while a run is active', async () => {
  const fetch = vi.fn(
    async (path: RequestInfo | URL, init?: RequestInit) =>
      new Response(
        init?.method === 'POST'
          ? '{}'
          : String(path) === '/api/cards/c'
            ? JSON.stringify({
                id: 'c',
                title: 'Study',
                question: 'Question',
                state: 'working',
                ending: '',
                board_column: 'grounding',
                round: 1,
                teams: {},
                attachments: [],
                services: [],
              })
            : '[]',
        { status: 200 },
      ),
  );
  vi.stubGlobal('fetch', fetch);
  const t = await mount(
    StudyDetail,
    () => ({ id: 'c' }),
    '/',
    (client) => {
      seedStudy(client);
      client.setQueryData(keys.runs('w', 'c'), [
        {
          id: 'r',
          card_id: 'c',
          board_column: 'grounding',
          round: 1,
          role: 'leader',
          status: 'running',
          harness: 'claude',
          assignment: '',
          answer: '',
          latest_text: '',
          error: '',
          created_at: '2026-11-03T10:00:00Z',
        },
      ]);
      client.setQueryData(['ws', 'w', 'run-reactions', 'c', 'r'], []);
    },
  );
  try {
    expect(t.nodes().find((n) => n.props['aria-label'] === 'Stop')).toBeFalsy();
    const form = t.nodes().find((n) => n.tag === 'form' && n.props.class === 'study-comment')!;
    await (form.props.onSubmit as (event: unknown) => Promise<void>)({ preventDefault() {} });
    expect(fetch.mock.calls.some(([path]) => String(path).endsWith('/stop'))).toBe(false);
    await t.fill('Comment', 'Keep going');
    expect(t.nodes().find((n) => n.props['aria-label'] === 'Send')).toBeTruthy();
    await (form.props.onSubmit as (event: unknown) => Promise<void>)({ preventDefault() {} });
    expect(
      fetch.mock.calls.some(
        ([path, init]) => String(path).endsWith('/comments') && init?.method === 'POST',
      ),
    ).toBe(true);
  } finally {
    t.unmount();
  }
});

describe('no Follows from', () => {
  it('has no Follows from in the new-study window', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response('[]', { status: 200 })),
    );
    const t = await mount(CreateStudy, () => ({}), '/', seedStudy);
    try {
      expect(t.text()).not.toContain('Follows from');
    } finally {
      t.unmount();
    }
  });

  it('shows a duplicate without a follow button', async () => {
    const fetch = vi.fn(
      async (_path: RequestInfo | URL, init?: RequestInit) =>
        new Response(
          init?.method === 'POST'
            ? '{"error":"an active study already asks this: #4","card_id":"c4","number":4}'
            : '[]',
          { status: init?.method === 'POST' ? 409 : 200 },
        ),
    );
    vi.stubGlobal('fetch', fetch);
    const t = await mount(CreateStudy, () => ({}), '/', seedStudy);
    try {
      await t.fill('Describe your study', 'Question');
      await t.click(/^Assignees$/);
      await t.click(/^SSolo agent$/);
      await t.submit();
      expect(t.text()).toMatch(/An active study already asks this: \S*4/);
      expect(t.text()).not.toContain('Follows from');
      expect(t.button(/follow/i)).toBeUndefined();
    } finally {
      t.unmount();
    }
  });

  it('renders a study page without follows_from', async () => {
    const t = await mount(
      StudyDetail,
      () => ({ id: 'c' }),
      '/',
      (c) => seedStudy(c),
    );
    try {
      expect(t.text()).not.toContain('Follows from');
    } finally {
      t.unmount();
    }
  });
});

describe('redo from a blocked study', () => {
  const blockedStudy = (extra: Record<string, unknown> = {}) => (c: QueryClient) =>
    seedStudy(c, { state: 'blocked', block_kind: 'low_score', ...extra });
  // What a refetch of the study returns: the same blocked study.
  const refetched = (() => {
    const c = new QueryClient();
    blockedStudy()(c);
    return c.getQueryData(keys.card('w', 'c'));
  })();
  const fetchStub = (redo: () => Response) => {
    const fetch = vi.fn(async (path: RequestInfo | URL, init?: RequestInit) =>
      init?.method === 'POST'
        ? redo()
        : new Response(
            String(path).endsWith('/api/cards/c') ? JSON.stringify(refetched) : '[]',
          ),
    );
    vi.stubGlobal('fetch', fetch);
    return fetch;
  };
  const redoButton = (t: Awaited<ReturnType<typeof mount>>) => t.button(/^Redo this stage$/);

  it('offers Redo only to the owner of a redoable blocked study', async () => {
    fetchStub(() => new Response('{}'));
    for (const [extra, shown] of [
      [{}, true],
      [{ block_kind: 'parked' }, true],
      [{ owner_id: 'u2' }, false],
      [{ block_kind: 'decision' }, false],
    ] as const) {
      const t = await mount(StudyDetail, () => ({ id: 'c' }), '/', blockedStudy(extra));
      try {
        expect(!!redoButton(t), JSON.stringify(extra)).toBe(shown);
      } finally {
        t.unmount();
      }
    }
  });

  it('is disabled until there is guidance, then posts it and clears the draft', async () => {
    const fetch = fetchStub(() => new Response('{}'));
    const t = await mount(StudyDetail, () => ({ id: 'c' }), '/', blockedStudy());
    try {
      expect(redoButton(t)!.props.disabled).toBe(true);
      expect(redoButton(t)!.props['aria-describedby']).toBe('study-redo-hint');
      expect(t.text()).toContain('Write guidance in the comment box first');
      await t.fill('Comment', '  try a larger sample  ');
      expect(redoButton(t)!.props.disabled).toBe(false);
      expect(redoButton(t)!.props['aria-describedby']).toBeUndefined();
      await t.click(/^Redo this stage$/);
      for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0));
      const posted = fetch.mock.calls.find((call) => call[0] === '/api/cards/c/redo');
      expect(JSON.parse(String(posted![1]?.body))).toEqual({ guidance: 'try a larger sample' });
      expect(redoButton(t)!.props.disabled).toBe(true); // draft cleared
    } finally {
      t.unmount();
    }
  });

  it('shows the API error and keeps the draft', async () => {
    fetchStub(() => new Response(JSON.stringify({ error: 'study is not blocked' }), { status: 409 }));
    const t = await mount(StudyDetail, () => ({ id: 'c' }), '/', blockedStudy());
    try {
      await t.fill('Comment', 'again');
      await t.click(/^Redo this stage$/);
      for (let i = 0; i < 5; i++) await new Promise((r) => setTimeout(r, 0));
      expect(t.text()).toContain('study is not blocked');
      expect(redoButton(t)!.props.disabled).toBe(false);
    } finally {
      t.unmount();
    }
  });
});

describe('hidden services, no study variables', () => {
  it('has no Study variables in the new-study window and posts none', async () => {
    const fetch = vi.fn(
      async (_path: RequestInfo | URL, init?: RequestInit) =>
        new Response(init?.method === 'POST' ? '{}' : '[]', {
          status: init?.method === 'POST' ? 201 : 200,
        }),
    );
    vi.stubGlobal('fetch', fetch);
    const t = await mount(CreateStudy, () => ({}), '/', seedStudy);
    try {
      expect(t.text()).toContain(
        'Up to 100 files, 5 GB each, 10 GB in all; archives are unpacked for the agents',
      );
      expect(t.text()).not.toContain('Study variables');
      expect(t.button(/^Add variable$/)).toBeUndefined();
      await t.fill('Describe your study', 'Question');
      await t.click(/^Assignees$/);
      await t.click(/^SSolo agent$/);
      await t.submit();
      const posted = fetch.mock.calls.find((call) => call[0] === '/api/cards');
      expect(JSON.parse(String(posted![1]?.body))).not.toHaveProperty('env');
      expect(JSON.parse(String(posted![1]?.body))).not.toHaveProperty('report');
    } finally {
      t.unmount();
    }
  });

  it('asks for a report by default and sends report false when turned off', async () => {
    const fetch = vi.fn(
      async (_path: RequestInfo | URL, init?: RequestInit) =>
        new Response(init?.method === 'POST' ? '{}' : '[]', {
          status: init?.method === 'POST' ? 201 : 200,
        }),
    );
    vi.stubGlobal('fetch', fetch);
    const t = await mount(CreateStudy, () => ({}), '/', seedStudy);
    try {
      expect(t.button(/^Draft paper$/)).toBeTruthy();
      await t.click(/^Draft paper$/);
      await t.click(/^No paper/);
      expect(t.button(/^No paper$/)).toBeTruthy();
      await t.fill('Describe your study', 'Question');
      await t.click(/^Assignees$/);
      await t.click(/^SSolo agent$/);
      await t.submit();
      const posted = fetch.mock.calls.find((call) => call[0] === '/api/cards');
      expect(JSON.parse(String(posted![1]?.body))).toMatchObject({ report: false });
    } finally {
      t.unmount();
    }
  });

  it('has no Study variables on the study page', async () => {
    const t = await mount(
      StudyDetail,
      () => ({ id: 'c' }),
      '/',
      (c) =>
        seedStudy(c, {
          env: { DATASET: 'study.csv' },
          attachments: [{ id: 'a', name: 'data.csv', size_bytes: 3 }],
        }),
    );
    try {
      await openStudySurface(t, /^Properties$/);
      expect(t.text()).toContain('Attached files');
      expect(t.text()).not.toContain('Study variables');
      expect(t.text()).not.toContain('DATASET');
    } finally {
      t.unmount();
    }
  });

  it.each([undefined, []])('omits the services note when services are %s', async (services) => {
    const t = await mount(
      StudyDetail,
      () => ({ id: 'c' }),
      '/',
      (c) => seedStudy(c, { services }),
    );
    try {
      await openStudySurface(t, /^Properties$/);
      expect(t.text()).not.toContain('This study has hidden services:');
    } finally {
      t.unmount();
    }
  });

  it('names the hidden services and shows the isolation note', async () => {
    const t = await mount(
      StudyDetail,
      () => ({ id: 'c' }),
      '/',
      (c) =>
        seedStudy(c, {
          services: [{ name: 'grader' }, { name: 'database' }],
        }),
    );
    try {
      await openStudySurface(t, /^Properties$/);
      expect(t.text()).toContain(
        "This study has hidden services: grader, database. Hidden services can't be fully isolated on every machine; don't use them to keep secrets.",
      );
    } finally {
      t.unmount();
    }
  });
});

describe('the one-row New study window', () => {
  const posting = () =>
    vi.fn(
      async (_path: RequestInfo | URL, init?: RequestInit) =>
        new Response(init?.method === 'POST' ? '{}' : '[]', {
          status: init?.method === 'POST' ? 201 : 200,
        }),
    );
  const soloLine =
    'Solo agent works every stage alone. No auditor checks its work; Jev still scores each stage.';

  it('preserves the manual draft while switching and sends the agent request separately', async () => {
    const fetch = posting();
    vi.stubGlobal('fetch', fetch);
    const t = await mount(CreateStudy, () => ({}), '/', seedStudy);
    try {
      await t.fill('Study title', 'Manual title');
      await t.fill('Describe your study', 'Manual question');
      expect(t.button(/^Switch to Agent$/)?.props.disabled).toBe(true);
      await t.click(/^Assignees$/);
      await t.click(/^SSolo agent$/);
      expect(t.button(/^Switch to Agent$/)?.props.disabled).toBe(false);
      await t.click(/^Switch to Agent$/);
      expect(t.text()).toContain('Create with agent');
      expect(t.text()).not.toContain('Create another');
      expect(
        t.nodes().some((node) => node.props['aria-label'] === 'Created by agent: Solo agent'),
      ).toBe(true);
      expect(t.button(/^Solo agent$/)).toBeUndefined();
      await t.fill('Describe the study for the agent', 'Draft a study about sleep');
      await t.click(/^Switch to Manual$/);
      expect(t.text()).toContain('Switch to Agent');
      expect(t.input('Study title')?.value).toBe('Manual title');
      await t.click(/^Switch to Agent$/);
      await t.click(/^Draft paper$/);
      await t.click(/^No paper/);
      await t.submit();
      const posted = fetch.mock.calls.find((call) => call[0] === '/api/study-drafts');
      expect(posted).toBeTruthy();
      expect(JSON.parse(String(posted![1]?.body))).toMatchObject({
        agent_id: 'a1',
        prompt: 'Draft a study about sleep',
        report: false,
      });
      expect(fetch.mock.calls.some((call) => call[0] === '/api/cards')).toBe(false);
    } finally {
      t.unmount();
    }
  });

  it('refuses Aristotle as the drafting agent before sending anything', async () => {
    const fetch = posting();
    vi.stubGlobal('fetch', fetch);
    const t = await mount(CreateStudy, () => ({ assignee: { type: 'agent', id: 'a2' } }), '/', seedStudy);
    try {
      expect(t.text()).toContain('Aristotle cannot be assigned to a study');
      await t.click(/^Switch to Agent$/);
      await t.fill('Describe the study for the agent', 'Draft a study about sleep');
      expect(t.text()).toContain('Aristotle cannot be assigned to a study');
      await t.submit();
      expect(fetch.mock.calls.some((call) => call[0] === '/api/study-drafts')).toBe(false);
    } finally {
      t.unmount();
    }
  });

  it('does not switch to agent mode when a Team is selected', async () => {
    vi.stubGlobal('fetch', posting());
    const t = await mount(CreateStudy, () => ({}), '/', seedStudy);
    try {
      await t.click(/^Assignees$/);
      await t.click(/^Hypotheses Team/);
      expect(t.button(/^Switch to Agent$/)?.props.disabled).toBe(true);
    } finally {
      t.unmount();
    }
  });

  it('holds every chip on one row, in order', async () => {
    vi.stubGlobal('fetch', posting());
    const t = await mount(CreateStudy, () => ({}), '/', seedStudy);
    try {
      const row = t.nodes().find((n) => n.props['aria-label'] === 'Study properties');
      expect(row).toBeTruthy();
      const text = textOf(row!);
      const order = ['No priority', 'Assignees', 'Stages', 'No project'];
      const at = order.map((label) => text.indexOf(label));
      expect(
        at.every((i) => i >= 0),
        text,
      ).toBe(true);
      expect([...at].sort((a, b) => a - b)).toEqual(at);
      const controls = all(row!).filter((n) => n.tag === 'button');
      expect(controls.at(-1)?.props['aria-label']).toBe('More study properties');
      for (const gone of ['Study variables', 'Follows from', 'Reporting', 'Pre-registered'])
        expect(t.text()).not.toContain(gone);
    } finally {
      t.unmount();
    }
  });

  it('explains the Validation test requirement before a full study starts', async () => {
    vi.stubGlobal('fetch', posting());
    const t = await mount(CreateStudy, () => ({}), '/', seedStudy);
    try {
      expect(t.text()).toContain(
        'Validation needs a recorded statistical test for a directional hypothesis.',
      );
      expect(t.text()).toContain('For deterministic checks, specify a named outcome or numeric range.');
      expect(t.text()).toContain('attach it as a file so Hypotheses can cite it');
      await t.click(/^Assignees$/);
      await t.click(/^Hypotheses Team/);
      expect(t.text()).not.toContain('Validation needs a recorded statistical test');
      expect(t.text()).toContain('attach it as a file so Hypotheses can cite it');
    } finally {
      t.unmount();
    }
  });

  it('posts the selected agent for a solo study', async () => {
    const fetch = posting();
    vi.stubGlobal('fetch', fetch);
    const t = await mount(CreateStudy, () => ({}), '/', seedStudy);
    try {
      expect(t.text()).not.toContain(soloLine);
      // The pills carry an avatar letter before the name; menu items don't.
      await t.click(/^Assignees$/);
      await t.click(/^SSolo agent$/);
      expect(t.button(/^CLIs$/)).toBeUndefined();
      expect(t.text()).not.toContain(soloLine);
      await t.click(/SSolo agent/);
      await t.click(/^Hypotheses Team/);
      expect(t.text()).not.toContain(soloLine);
      await t.click(/Hypotheses Team/);
      await t.click(/^SSolo agent$/);
      await t.fill('Describe your study', 'Question');
      await t.submit();
      const posted = fetch.mock.calls.find((call) => call[0] === '/api/cards');
      const body = JSON.parse(String(posted![1]?.body));
      expect(body.assignee).toEqual({ type: 'agent', id: 'a1' });
      expect(body.scope).toEqual({ from: 'hypotheses', to: 'hypotheses' });
    } finally {
      t.unmount();
    }
  });

  it('creates a Team study without a separate CLI override', async () => {
    const fetch = posting();
    vi.stubGlobal('fetch', fetch);
    const t = await mount(CreateStudy, () => ({}), '/', seedStudy);
    try {
      await t.fill('Describe your study', 'Question');
      await t.click(/^Assignees$/);
      await t.click(/My Team/);
      await t.submit();
      const posted = fetch.mock.calls.find((call) => call[0] === '/api/cards');
      const body = JSON.parse(String(posted![1]?.body));
      expect(body.study_cli).toBeUndefined();
      expect(body.auditor_cli).toBeUndefined();
      expect(body.machine).toBeUndefined();
    } finally {
      t.unmount();
    }
  });

  it('keeps Create study disabled until an assignee is picked', async () => {
    const fetch = posting();
    vi.stubGlobal('fetch', fetch);
    const t = await mount(CreateStudy, () => ({}), '/', seedStudy);
    try {
      await t.fill('Describe your study', 'Question');
      expect(t.button(/^Create study/)?.props.disabled).toBe(true);
      await t.click(/^Assignees$/);
      await t.click(/^SSolo agent$/);
      expect(t.button(/^Create study/)?.props.disabled).toBe(false);
    } finally {
      t.unmount();
    }
  });

  it('creates a study for the built-in Teams once they are chosen', async () => {
    const fetch = posting();
    vi.stubGlobal('fetch', fetch);
    const t = await mount(CreateStudy, () => ({}), '/', seedStudy);
    try {
      await t.fill('Describe your study', 'Question');
      expect(t.button(/^Create study/)?.props.disabled).toBe(true);
      await t.click(/^Assignees$/);
      await t.click(/^All built-in Teams/);
      expect(t.button(/^Create study/)?.props.disabled).toBe(false);
      await t.submit();
      const posted = fetch.mock.calls.find((call) => call[0] === '/api/cards');
      expect(JSON.parse(String(posted![1]?.body))).not.toHaveProperty('assignee');
    } finally {
      t.unmount();
    }
  });

  it('sends the chosen planning priority when creating a study', async () => {
    const fetch = posting();
    vi.stubGlobal('fetch', fetch);
    const t = await mount(CreateStudy, () => ({}), '/', seedStudy);
    try {
      await t.click(/No priority/);
      await t.click(/^High$/);
      await t.fill('Describe your study', 'Priority study');
      await t.click(/^Assignees$/);
      await t.click(/^SSolo agent$/);
      await t.submit();
      const posted = fetch.mock.calls.find((call) => call[0] === '/api/cards');
      expect(JSON.parse(String(posted![1]?.body)).priority).toBe('high');
    } finally {
      t.unmount();
    }
  });
});

describe('a study worked by one agent', () => {
  it('names the agent without an auditor chip', async () => {
    const t = await mount(
      StudyDetail,
      () => ({ id: 'c' }),
      '/',
      (c) => seedStudy(c, { assignee_type: 'agent', assignee_id: 'a1', teams: {} }),
    );
    try {
      await openStudySurface(t, /^Properties$/);
      expect(t.text()).toContain('Solo agent');
      expect(t.text()).not.toContain('No auditor');
    } finally {
      t.unmount();
    }
  });

  it('shows no such note for a Team', async () => {
    const t = await mount(
      StudyDetail,
      () => ({ id: 'c' }),
      '/',
      (c) =>
        seedStudy(c, {
          assignee_type: 'team',
          assignee_id: null,
          teams: { grounding: { pack_id: 't2', name: 'My Team', stage: 'grounding' } },
        }),
    );
    try {
      await openStudySurface(t, /^Properties$/);
      expect(t.text()).toContain('My Team');
      expect(t.text()).not.toContain('No auditor');
    } finally {
      t.unmount();
    }
  });
});

describe('study Properties status', () => {
  for (const [name, running, state, ending, expected] of [
    ['idle working study', false, 'working', '', ''],
    ['active working study', true, 'working', '', 'Working'],
    ['loading board information', undefined, 'working', '', ''],
    ['blocked study', false, 'blocked', '', 'Blocked'],
    ['ending study', true, 'working', 'stopped', 'Stopped'],
  ] as const) {
    it(`shows the truthful state for ${name}`, async () => {
      const t = await mount(
        StudyDetail,
        () => ({ id: 'c' }),
        '/',
        (client) => {
          seedStudy(client, { state, ending });
          if (running !== undefined) {
            client.setQueryData(keys.cards('w'), [{ id: 'c', agent_running: running }]);
          }
        },
      );
      try {
        await openStudySurface(t, /^Properties$/);
        const stage = t
          .nodes()
          .find((n) => n.props.class === 'property-row' && textOf(n).includes('Stage'))!;
        expect(stage).toBeTruthy();
        expect(textOf(stage)).toBe(`StageGrounding${expected}`);
      } finally {
        t.unmount();
      }
    });
  }

  it('updates the label when this study starts or finishes, ignoring other studies', async () => {
    const t = await mount(
      StudyDetail,
      () => ({ id: 'c' }),
      '/',
      (client) => {
        seedStudy(client);
        client.setQueryData(keys.cards('w'), [
          { id: 'c', agent_running: false, queued: true },
          { id: 'other', agent_running: true },
        ]);
      },
    );
    try {
      await openStudySurface(t, /^Properties$/);
      const stage = () =>
        t.nodes().find((n) => n.props.class === 'property-row' && textOf(n).includes('Stage'))!;
      expect(textOf(stage())).toBe('StageGrounding');
      t.queryClient.setQueryData(keys.cards('w'), [{ id: 'c', agent_running: true }]);
      await nextTick();
      expect(textOf(stage())).toBe('StageGroundingWorking');
      t.queryClient.setQueryData(keys.cards('w'), [{ id: 'c', agent_running: false }]);
      await nextTick();
      expect(textOf(stage())).toBe('StageGrounding');
    } finally {
      t.unmount();
    }
  });
});

it('does not display the machine waiting message under the study title', async () => {
  const t = await mount(
    StudyDetail,
    () => ({ id: 'c' }),
    '/',
    (client) => {
      seedStudy(client);
      client.setQueryData(keys.runs('w', 'c'), [
        {
          id: 'r',
          card_id: 'c',
          board_column: 'grounding',
          round: 1,
          role: 'leader',
          status: 'queued',
          waiting: 'Waiting for the machine to recover',
          created_at: '2026-10-25T10:00:00Z',
        },
      ]);
    },
  );
  try {
    expect(t.text()).not.toContain('Waiting for the machine to recover');
  } finally {
    t.unmount();
  }
});

describe('study right-pane surfaces', () => {
  it('shows no Jev card when no review has started for a one-agent study', async () => {
    const t = await mount(
      StudyDetail,
      () => ({ id: 'c' }),
      '/',
      (client) => {
        seedStudy(client, { assignee_type: 'agent', gating_until: null });
        client.setQueryData([...keys.recordsAll('w', 'c'), 'review'], []);
      },
    );
    try {
      await vi.waitFor(() => expect(t.text()).toContain('Activity'));
      expect(t.text()).not.toContain('Jev ·');
    } finally {
      t.unmount();
    }
  });
  it('shows a pending Jev line only after a recorded review start', async () => {
    let failReview!: () => void;
    const pending = new Promise<Response>((resolve) => {
      failReview = () => resolve(Response.json({ error: 'Review unavailable' }, { status: 503 }));
    });
    vi.stubGlobal('fetch', (path: string) =>
      path.endsWith('/review') ? pending : Promise.resolve(Response.json([])),
    );
    let client!: QueryClient;
    const t = await mount(
      StudyDetail,
      () => ({ id: 'c' }),
      '/',
      (c) => {
        client = c;
        seedStudy(c);
        c.setQueryData(keys.card('w', 'c'), (old: Record<string, unknown>) => ({
          ...old,
          assignee_type: 'team',
          gating_until: '2999-01-01T00:00:00Z',
        }));
        c.setQueryData(keys.runs('w', 'c'), [
          {
            id: 'lead',
            board_column: 'grounding',
            round: 1,
            role: 'leader',
            harness: 'claude',
            status: 'completed',
            created_at: '2026-11-03T10:00:00Z',
            completed_at: '2026-11-03T10:01:00Z',
          },
        ]);
      },
    );
    try {
      expect(t.text()).not.toContain('· reviewing');
      failReview();
      await vi.waitFor(() => expect(t.text()).toContain('Review unavailable'));
      expect(t.text()).not.toContain('· reviewing');
      client.setQueryData([...keys.recordsAll('w', 'c'), 'review'], []);
      expect(t.text()).not.toContain('· reviewing');
      client.setQueryData(keys.events('w', 'c'), [{ id: 1, type: 'review.started', created_at: '2026-11-03T10:02:00Z', payload: { pass_id: 'pass', column: 'grounding', round: 1, attempt: 1 } }]);
      await vi.waitFor(() => expect(t.text()).toContain('Jev · Grounding · reviewing'));
      const cardKey = keys.card('w', 'c');
      const working = client.getQueryData<Record<string, unknown>>(cardKey)!;
      for (const change of [
        { state: 'blocked' },
        { state: 'done' },
        { ending: 'stopped' },
        { flag: 'escalated' },
        { round: 2 },
      ]) {
        client.setQueryData(cardKey, working);
        await vi.waitFor(() => expect(t.text()).toContain('· reviewing'));
        client.setQueryData(cardKey, { ...working, ...change });
        await vi.waitFor(() =>
          expect(t.text(), JSON.stringify(change)).not.toContain('· reviewing'),
        );
      }
    } finally {
      t.unmount();
    }
  });

  it('does not expose a raw cited source for a legacy citation URL', async () => {
    const citation = ref('');
    const t = await mount(
      StudyDetail,
      () => ({ id: 'c', citation: citation.value }),
      '/',
      seedStudy,
    );
    try {
      await openStudySurface(t, /^Timeline$/);
      const maximize = t.nodes().find((n) => n.props['aria-label'] === 'Maximize pane')!;
      (maximize.props.onClick as () => void)();
      await nextTick();
      const restore = () => t.nodes().find((n) => n.props['aria-label'] === 'Restore pane size');
      expect(restore()?.props['aria-pressed']).toBe(true);
      citation.value = 'comment:source';
      await nextTick();
      await nextTick();
      expect(restore()?.props['aria-pressed']).toBe(true);
      expect(t.nodes().some((n) => n.props['aria-label'] === 'Cited source')).toBe(false);
    } finally {
      t.unmount();
    }
  });

  it('starts with details closed for each study and opens surfaces on request', async () => {
    const id = ref('c');
    const t = await mount(StudyDetail, () => ({ id: id.value }), '/', (client) => {
      seedStudy(client);
      client.setQueryData(keys.card('w', 'next'), {
        ...client.getQueryData<Record<string, unknown>>(keys.card('w', 'c')),
        id: 'next',
        title: 'Next study',
      });
    });
    try {
      const toggle = () => t.nodes().find((n) => n.props['aria-label'] === 'Toggle details');
      expect(toggle()?.props['aria-pressed']).toBe(false);
      expect(t.text()).not.toContain('Open a surface');
      (toggle()!.props.onClick as () => void)();
      await nextTick();
      expect(t.text()).toContain('Open a surface');
      expect(toggle()?.props['aria-pressed']).toBe(true);
      expect(t.text()).not.toContain('Grounding criteria');
      expect(t.text()).not.toContain('Details');
      for (const label of ['Properties', 'Timeline', 'Files']) {
        await t.click(new RegExp(`^${label}$`));
        if (label === 'Properties') {
          const maximize = t.nodes().find((n) => n.props['aria-label'] === 'Maximize pane')!;
          (maximize.props.onClick as () => void)();
          await nextTick();
          const restore = t.nodes().find((n) => n.props['aria-label'] === 'Restore pane size')!;
          expect(restore.props['aria-pressed']).toBe(true);
          (restore.props.onClick as () => void)();
          await nextTick();
          expect(t.nodes().some((n) => n.props['aria-label'] === 'Maximize pane')).toBe(true);
          expect(t.text()).toContain('Owner');
          expect(t.text()).toContain('Due date');
          expect(t.text()).toContain('Created');
          expect(t.text()).toContain('Updated');
          expect(t.text()).not.toContain('Details');
        }
        if (label === 'Timeline') {
          expect(t.nodes().some((n) => n.props['aria-label'] === 'Maximize pane')).toBe(true);
          expect(t.text()).toContain('No runs yet.');
          expect(t.text()).toContain('Spent');
          expect(t.text()).not.toContain('Open timeline');
        }
        expect(t.nodes().some((n) => n.props['aria-label'] === 'Back to surfaces')).toBe(true);
        expect(t.nodes().some((n) => n.props.class === 'surface-title')).toBe(false);
        const back = t.nodes().find((n) => n.props['aria-label'] === 'Back to surfaces')!;
        (back.props.onClick as () => void)();
        await nextTick();
        expect(t.text()).toContain('Open a surface');
      }
      (toggle()!.props.onClick as () => void)();
      await nextTick();
      expect(toggle()?.props['aria-pressed']).toBe(false);
      expect(t.text()).not.toContain('Open a surface');
      (toggle()!.props.onClick as () => void)();
      await nextTick();
      id.value = 'next';
      await vi.waitFor(() => expect(t.text()).toContain('Next study'));
      expect(toggle()?.props['aria-pressed']).toBe(false);
      expect(t.text()).not.toContain('Open a surface');
    } finally {
      t.unmount();
    }
  });
});

it('keeps uploaded and generated files out of the description', async () => {
  const t = await mount(
    StudyDetail,
    () => ({ id: 'c' }),
    '/',
    (client) => {
      seedStudy(client, {
        attachments: [
          {
            id: 'a1',
            name: 'input.txt',
            size_bytes: 4,
            content_type: 'text/plain',
          },
          {
            id: 'a2',
            name: 'generated.csv',
            size_bytes: 4,
            content_type: 'text/csv',
          },
        ],
      });
    },
  );
  try {
    expect(t.nodes().some((n) => n.props['aria-label'] === 'Study attachments')).toBe(false);
    await openStudySurface(t, /^Files$/);
    expect(t.text()).toContain('input.txt');
    expect(t.text()).toContain('generated.csv');
  } finally {
    t.unmount();
  }
});

it('shows generated files at the end of activity and opens the exact output', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string) =>
      path.includes('/outputs/o2')
        ? new Response(new Blob(['result']), { status: 200 })
        : Response.json([]),
    ),
  );
  const t = await mount(
    StudyDetail,
    () => ({ id: 'c' }),
    '/',
    (client) => {
      seedStudy(client, {
        attachments: [{ id: 'a', name: 'upload.txt', size_bytes: 2, content_type: 'text/plain' }],
      });
      client.setQueryData(
        [...keys.recordsAll('w', 'c'), 'kind', 'output'],
        [
          {
            id: 'r1',
            key: 'o1',
            kind: 'output',
            body: { name: 'result.txt', size_bytes: 6 },
            created_at: '2026-01-01',
            board_column: 'experimentation',
            round: 1,
            role: 'agent',
            agent_run_id: null,
          },
          {
            id: 'r2',
            key: 'o2',
            kind: 'output',
            body: { name: 'result.txt', size_bytes: 6 },
            created_at: '2026-01-02',
            board_column: 'experimentation',
            round: 2,
            role: 'agent',
            agent_run_id: null,
          },
        ],
      );
    },
  );
  try {
    expect(t.text()).toContain('FILES GENERATED');
    const gallery = t.nodes().find((n) => n.props['aria-label'] === 'Generated files')!;
    expect(textOf(gallery)).toContain('result.txt');
    expect(textOf(gallery)).toContain('Experimentation · Round 1 · o1');
    expect(textOf(gallery)).toContain('Experimentation · Round 2 · o2');
    expect(textOf(gallery)).not.toContain('upload.txt');
    await t.click(/Experimentation · Round 2 · o2/);
    await vi.waitFor(() => expect(t.text()).toContain('Download'));
  } finally {
    t.unmount();
  }
});

it('opens an attachment in Files and returns to the gallery using the pane back control', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string) =>
      path.includes('/attachments/a1')
        ? new Response(new Blob(['test']), { status: 200 })
        : Response.json([]),
    ),
  );
  vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:test');
  vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => {});
  const t = await mount(
    StudyDetail,
    () => ({ id: 'c' }),
    '/',
    (client) => {
      seedStudy(client, {
        attachments: [
          {
            id: 'a1',
            name: 'input.txt',
            size_bytes: 4,
            content_type: 'text/plain',
            record_key: 'c1',
          },
        ],
      });
      client.setQueryData([...keys.recordsAll('w', 'c'), 'kind', 'output'], []);
    },
  );
  try {
    await openStudySurface(t, /^Files$/);
    await t.click(/input\.txt/);
    await vi.waitFor(() => expect(t.text()).toContain('Download'));
    const back = t.nodes().find((n) => n.props['aria-label'] === 'Back to surfaces')!;
    (back.props.onClick as () => void)();
    await nextTick();
    expect(t.text()).toContain('Your uploads');
    expect(t.text()).not.toContain('Download');
    await t.click(/input\.txt/);
    await vi.waitFor(() => expect(t.text()).toContain('Download'));
    (
      t.nodes().find((n) => n.props['aria-label'] === 'Back to surfaces')!.props
        .onClick as () => void
    )();
    await nextTick();
    (
      t.nodes().find((n) => n.props['aria-label'] === 'Back to surfaces')!.props
        .onClick as () => void
    )();
    await nextTick();
    await openStudySurface(t, /^Properties$/);
    const attached = t.nodes().find((n) => n.props['aria-label'] === 'Attached files')!;
    const propertyFile = all(attached).find(
      (n) => n.tag === 'button' && textOf(n).includes('input.txt'),
    )!;
    (propertyFile.props.onClick as () => void)();
    await vi.waitFor(() => expect(t.text()).toContain('Download'));
  } finally {
    t.unmount();
  }
});

it('does not show an attachment preview after switching studies during the fetch', async () => {
  let finish!: (response: Response) => void;
  vi.stubGlobal(
    'IntersectionObserver',
    class {
      observe() {}
      disconnect() {}
    },
  );
  vi.stubGlobal(
    'fetch',
    vi.fn((path: string) =>
      path.includes('/attachments/a1')
        ? new Promise<Response>((resolve) => {
            finish = resolve;
          })
        : Promise.resolve(Response.json([])),
    ),
  );
  const id = ref('c');
  const t = await mount(
    StudyDetail,
    () => ({ id: id.value }),
    '/',
    (client) => {
      seedStudy(client, {
        attachments: [
          {
            id: 'a1',
            name: 'input.txt',
            size_bytes: 4,
            content_type: 'text/plain',
            record_key: 'c1',
          },
        ],
      });
      client.setQueryData([...keys.recordsAll('w', 'c'), 'kind', 'output'], []);
    },
  );
  try {
    await openStudySurface(t, /^Files$/);
    await t.click(/input\.txt/);
    await vi.waitFor(() => expect(finish).toBeDefined());
    id.value = 'another-study';
    await nextTick();
    finish(new Response(new Blob(['old private contents']), { status: 200 }));
    await nextTick();
    expect(t.text()).not.toContain('old private contents');
    expect(t.text()).not.toContain('Download');
  } finally {
    t.unmount();
  }
});

it('lists each saved study output separately with its stage and run provenance', async () => {
  const t = await mount(
    StudyDetail,
    () => ({ id: 'c' }),
    '/',
    (client) => {
      seedStudy(client);
      client.setQueryData(
        [...keys.recordsAll('w', 'c'), 'kind', 'output'],
        [
          {
            id: 'a',
            key: 'o1',
            board_column: 'grounding',
            round: 1,
            role: 'agent',
            agent_run_id: 'run-a',
            created_at: '2026-10-30T10:00:00Z',
            body: { name: 'result.csv', size_bytes: 4 },
          },
          {
            id: 'b',
            key: 'o2',
            board_column: 'validation',
            round: 2,
            role: 'agent',
            agent_run_id: 'run-b',
            created_at: '2026-10-30T11:00:00Z',
            body: { name: 'result.csv', size_bytes: 8 },
          },
        ],
      );
      client.setQueryData(
        keys.runs('w', 'c'),
        ['a', 'b'].map((id) => ({
          id: `run-${id}`,
          card_id: 'c',
          board_column: id === 'a' ? 'grounding' : 'validation',
          round: id === 'a' ? 1 : 2,
          role: 'leader',
          status: 'done',
          harness: 'claude',
          agent_name: id === 'a' ? 'Ada' : 'Babbage',
          assignment: '',
          answer: '',
          latest_text: '',
          error: '',
          created_at: `2026-10-30T0${id === 'a' ? 9 : 10}:00:00Z`,
        })),
      );
      for (const id of ['a', 'b'])
        client.setQueryData(['ws', 'w', 'run-reactions', 'c', `run-${id}`], []);
    },
  );
  try {
    await openStudySurface(t, /^Files$/);
    expect(
      t
        .nodes()
        .filter(
          (n) =>
            n.tag === 'button' && n.props.class === 'file-card' && textOf(n).includes('result.csv'),
        ),
    ).toHaveLength(2);
    expect(t.text()).toContain('Grounding');
    expect(t.text()).toContain('Validation');
    const cards = t.nodes().filter((n) => n.tag === 'button' && n.props.class === 'file-card');
    expect(textOf(cards[0]!)).toContain('Ada');
    expect(textOf(cards[1]!)).toContain('Babbage');
  } finally {
    t.unmount();
  }
});

it('does not describe a stopped study as a Done Jev review', async () => {
  const t = await mount(
    StudyDetail,
    () => ({ id: 'c' }),
    '/',
    (client) => {
      seedStudy(client, {
        assignee_type: 'agent',
        board_column: 'done',
        state: 'done',
        ending: 'stopped',
      });
      client.setQueryData([...keys.recordsAll('w', 'c'), 'review'], []);
    },
  );
  try {
    await vi.waitFor(() => expect(t.text()).toContain('Activity'));
    expect(t.text()).not.toContain('Jev ·');
  } finally {
    t.unmount();
  }
});

it('omits routine composer guidance while retaining actionable unavailable status', async () => {
  const normal = await mount(StudyDetail, () => ({ id: 'c' }), '/', seedStudy);
  try {
    expect(normal.text()).not.toContain(
      'Messages reach the assigned agent or Team leader in an eligible run.',
    );
    const comment = normal.nodes().find((n) => n.props['aria-label'] === 'Comment')!;
    expect(comment.props['aria-describedby']).toBeFalsy();
  } finally {
    normal.unmount();
  }

  const unavailable = await mount(
    StudyDetail,
    () => ({ id: 'c' }),
    '/',
    (client) => seedStudy(client, { state: 'blocked' }),
  );
  try {
    expect(unavailable.text()).not.toContain(
      'This study needs attention before agent work can continue',
    );
    const comment = unavailable.nodes().find((n) => n.props['aria-label'] === 'Comment')!;
    expect(comment.props['aria-describedby']).toBeFalsy();
  } finally {
    unavailable.unmount();
  }
});

it('hides the closed-study hint and keeps the composer draft after a failed send', async () => {
  const posted: string[] = [];
  vi.stubGlobal('fetch', async (_path: string, init?: RequestInit) => {
    if (init?.method === 'POST') posted.push(String(init.body));
    return init?.method === 'POST'
      ? Response.json({ error: 'Could not save comment' }, { status: 503 })
      : Response.json([]);
  });
  const t = await mount(
    StudyDetail,
    () => ({ id: 'c' }),
    '/',
    (client) => seedStudy(client, { state: 'done' }),
  );
  try {
    expect(t.text()).not.toContain('Comments do not reopen this study.');
    await t.fill('Comment', 'Keep this exact draft');
    const form = t.nodes().find((n) => n.tag === 'form' && n.props.class === 'study-comment')!;
    await (form.props.onSubmit as (event: unknown) => Promise<void>)({ preventDefault() {} });
    await (form.props.onSubmit as (event: unknown) => Promise<void>)({ preventDefault() {} });
    expect(posted).toEqual([
      JSON.stringify({ body: 'Keep this exact draft' }),
      JSON.stringify({ body: 'Keep this exact draft' }),
    ]);
    expect(t.text()).toContain('Could not save comment');
  } finally {
    t.unmount();
  }
});

it('hides the waiting and delivered captions while preserving composer input', async () => {
  let client!: QueryClient;
  const t = await mount(
    StudyDetail,
    () => ({ id: 'c' }),
    '/',
    (c) => {
      client = c;
      seedStudy(c);
      c.setQueryData(keys.comments('w', 'c'), [
        {
          id: 'message',
          author_id: 'u',
          body: 'Exact input',
          created_at: '2026-11-05T10:00:00Z',
          delivery: null,
        },
      ]);
      c.setQueryData(keys.runs('w', 'c'), [
        {
          id: 'queued',
          board_column: 'grounding',
          round: 1,
          role: 'leader',
          status: 'queued',
          runtime_id: null,
          created_at: '2026-11-05T10:01:00Z',
        },
      ]);
    },
  );
  try {
    expect(t.text()).not.toContain('Waiting for an eligible agent run');
    expect(t.text()).not.toContain('Delivered to');
    client.setQueryData(keys.comments('w', 'c'), [
      {
        id: 'message',
        author_id: 'u',
        body: 'Exact input',
        created_at: '2026-11-05T10:00:00Z',
        delivery: { how: 'next_run', role: 'leader' },
      },
    ]);
    await nextTick();
    expect(t.text()).toContain('Exact input');
    expect(t.text()).not.toContain('Delivered to the leader');
    expect(t.text()).not.toContain('Waiting for an eligible agent run');
  } finally {
    t.unmount();
  }
});

it('allows a file-only study comment', async () => {
  class UploadRequest {
    upload = {};
    status = 200;
    responseText = JSON.stringify({ id: 'comment-file', name: 'figure.png', size_bytes: 2 });
    onload?: () => void;
    open() {}
    setRequestHeader() {}
    send() {
      queueMicrotask(() => this.onload?.());
    }
  }
  vi.stubGlobal('XMLHttpRequest', UploadRequest);
  const fetch = vi.fn(
    async (path: RequestInfo | URL, init?: RequestInit) =>
      new Response(
        init?.method === 'POST'
          ? '{}'
          : String(path) === '/api/cards/c'
            ? JSON.stringify({
                id: 'c',
                title: 'Study',
                question: 'Question',
                state: 'working',
                ending: '',
                board_column: 'grounding',
                round: 1,
                teams: {},
                attachments: [],
                services: [],
              })
            : '[]',
        { status: 200 },
      ),
  );
  vi.stubGlobal('fetch', fetch);
  const t = await mount(StudyDetail, () => ({ id: 'c' }), '/', seedStudy);
  try {
    const form = t.nodes().find((n) => n.tag === 'form' && n.props.class === 'study-comment')!;
    const picker = all(form).find((n) => n.tag === 'input' && n.props.type === 'file')!;
    expect(picker).toBeTruthy();
    (picker.props.onChange as (e: unknown) => void)({
      target: { files: [new File(['hi'], 'figure.png')], value: '' },
    });
    await vi.waitFor(() => expect(t.text()).toContain('figure.png'));
    await (form.props.onSubmit as (e: unknown) => Promise<void>)({ preventDefault() {} });
    await vi.waitFor(() =>
      expect(fetch.mock.calls.some(([path]) => String(path).endsWith('/comments'))).toBe(true),
    );
    const [, init] = fetch.mock.calls.find(([path]) => String(path).endsWith('/comments'))!;
    expect(JSON.parse(String(init?.body))).toEqual({ body: '', attachment_ids: ['comment-file'] });
  } finally {
    t.unmount();
  }
});

it('shows each study agent once and opens its recorded runtime and current team skills', async () => {
  const run = {
    agent_id: 'a1',
    agent_name: 'Solo agent',
    role: 'leader',
    board_column: 'grounding',
    harness: 'codex',
    model: 'model-one',
    runtime_id: 'r1',
  };
  const t = await mount(
    StudyParticipants,
    () => ({
      runs: [run, { ...run }, { ...run, agent_id: null, agent_name: 'Former agent' }],
      agents: [
        {
          id: 'a1',
          name: 'Solo agent',
          avatar_url: '',
          owner_id: 'u1',
          description: 'Research assistant',
        },
      ],
      owner: { user_id: 'u1', name: 'Diego', email: 'test@example.com', avatar_url: '' },
      runtimes: [{ id: 'r1', custom_name: 'Lab Mac', device_name: 'Mac' }],
      teams: { grounding: { pack_id: 'team-1' } },
    }),
    '/',
    (c) =>
      c.setQueryData(['ws', 'w', 'agent-capabilities', 'a1'], {
        team_member: true,
        skills: [],
        teams: [
          { id: 'other', skills: ['wrong'] },
          { id: 'team-1', skills: ['statistics'] },
        ],
      }),
  );
  const avatars = t.nodes().filter((n) => n.props['aria-label'] === 'Show Solo agent details');
  expect(avatars).toHaveLength(1);
  expect(t.nodes().some((n) => n.props['aria-label'] === 'Show Former agent details')).toBe(true);
  const owner = t.nodes().find((n) => n.props['aria-label'] === 'Show Diego details');
  expect(owner?.tag).toBe('button');
  (owner!.props.onClick as () => void)();
  await nextTick();
  expect(t.text()).toContain('test@example.com');
  expect(t.text()).toContain('Agents (1)');
  expect(t.nodes().some((n) => n.tag === 'a' && n.props.href === '/colleagues/u1')).toBe(true);
  (avatars[0]!.props.onClick as () => void)();
  await nextTick();
  expect(t.text()).toContain('Codex · Lab Mac');
  expect(t.text()).toContain('model-one');
  expect(t.text()).toContain('statistics');
  expect(t.text()).toContain('Research assistant');
  expect(t.text()).not.toContain('wrong');
  expect(t.nodes().some((n) => n.tag === 'a' && n.props.href === '/agents/a1')).toBe(true);
  t.unmount();
});
