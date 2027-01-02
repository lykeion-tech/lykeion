import { afterEach, describe, expect, it, vi } from 'vitest';
import { createRenderer, h, nextTick, ref, ssrContextKey, type Component } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import AgentsView from './AgentsView.vue';
import AgentDetail from './AgentDetail.vue';
import AssignPicker from '../../ui/AssignPicker.vue';
import { workspaceId } from '../../api/session';
import { keys } from '../../api/keys';
import type { AgentDefinition, AgentStudyWork, Card } from '../../api/types';

const request = vi.hoisted(() => vi.fn());
vi.mock('../coresearch/Aristotle.vue', () => ({ default: { render: () => null } }));
vi.mock('../../api/client', () => ({
  api: request,
  ApiError: class extends Error {},
}));

// A flat stand-in for the select: its options are always rendered as buttons.
vi.mock('../../ui/CompactSelect.vue', async () => {
  const { h } = await import('vue');
  return {
    default: {
      props: ['modelValue', 'options', 'label', 'width', 'disabled'],
      emits: ['update:modelValue'],
      setup:
        (
          props: { label: string; disabled: boolean; options: { value: string; label: string }[] },
          { emit }: { emit: (e: 'update:modelValue', v: string) => void },
        ) =>
        () =>
          h(
            'div',
            { 'aria-label': props.label, role: 'combobox', disabled: props.disabled },
            props.options.map((o) =>
              h(
                'button',
                {
                  role: 'option',
                  'aria-label': props.label,
                  onClick: () => emit('update:modelValue', o.value),
                },
                o.label,
              ),
            ),
          ),
    },
  };
});

type TNode = {
  tag: string;
  text: string;
  props: Record<string, unknown>;
  children: TNode[];
  parent: TNode | null;
};
const body = { tag: 'body', text: '', props: {}, children: [], parent: null, focus() {} } as TNode;
function node(tag: string, text = ''): TNode & Record<string, unknown> {
  return {
    tag,
    text,
    props: {},
    children: [],
    parent: null,
    get options() {
      return this.children.filter((n: TNode) => n.tag === 'option');
    },
    addEventListener() {},
    removeEventListener() {},
    querySelector: () => body,
    querySelectorAll: () => [],
    contains: () => true,
    focus() {},
    showModal() {},
    getRootNode: () => null,
    getBoundingClientRect: () => ({ left: 0, top: 0, right: 0 }),
    closest: () => null,
  };
}
const textOf = (n: TNode): string => n.text + n.children.map(textOf).join('');
const all = (n: TNode): TNode[] => [n, ...n.children.flatMap(all)];
const { createApp: createTreeApp } = createRenderer<TNode, TNode>({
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
  querySelector: () => body,
});

const agent = (extra: Partial<AgentDefinition>): AgentDefinition =>
  ({
    id: 'a',
    name: 'Agent',
    description: '',
    instructions: '',
    harness: 'claude',
    model: '',
    visibility: 'workspace',
    owner_id: 'u1',
    source: 'custom',
    built_in_key: '',
    avatar_url: '',
    archived_at: null,
    updated_at: '2026-11-01T10:00:00Z',
    stage: 'hypotheses',
    laboratory: '',
    runtime_id: null,
    ...extra,
  }) as unknown as AgentDefinition;
const runtime = (id: string, name: string, extra: Record<string, unknown> = {}) => ({
  id,
  owner_id: 'u1',
  harness: 'claude',
  device_name: name,
  custom_name: null,
  status: 'online',
  visibility: 'private',
  shared_with: [],
  models: [],
  os: 'linux',
  ...extra,
});
let runtimeRows = [runtime('r1', 'Bench'), runtime('r2', 'Bay')];
let memberRows = [{ user_id: 'u1', name: 'Owner', email: 'o@lab.test' }];

const apps: { unmount(): void }[] = [];
afterEach(() => {
  apps.splice(0).forEach((a) => a.unmount());
  workspaceId.value = '';
  body.children = [];
  vi.unstubAllGlobals();
  request.mockReset();
  runtimeRows = [runtime('r1', 'Bench'), runtime('r2', 'Bay')];
  memberRows = [{ user_id: 'u1', name: 'Owner', email: 'o@lab.test' }];
});

async function mount(
  component: Component,
  props: Record<string, unknown>,
  agents: AgentDefinition[],
  role = 'owner',
  path = '/',
  studies: Card[] = [],
  studyWork: AgentStudyWork[] | null = [],
) {
  workspaceId.value = 'w';
  vi.stubGlobal('window', {
    innerWidth: 1512,
    innerHeight: 900,
    addEventListener() {},
    removeEventListener() {},
  });
  vi.stubGlobal('Document', class {});
  vi.stubGlobal('ShadowRoot', class {});
  vi.stubGlobal(
    'ResizeObserver',
    class {
      observe() {}
      disconnect() {}
    },
  );
  const g = globalThis as { document?: unknown };
  g.document ??= {
    addEventListener() {},
    removeEventListener() {},
    getElementById: () => null,
  };
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity, gcTime: Infinity } },
  });
  client.setQueryData(keys.me, { id: 'u1', email: 'o@lab.test' });
  client.setQueryData(keys.workspaces, [{ id: 'w', name: 'Lab', role }]);
  client.setQueryData(keys.agents('w'), agents);
  for (const a of agents) client.setQueryData(keys.agent('w', a.id), a);
  if (studyWork) {
    for (const a of agents) client.setQueryData(keys.agentWork('w', a.id), studyWork);
  }
  client.setQueryData(keys.runtimes('w'), runtimeRows);
  client.setQueryData(keys.members('w'), memberRows);
  client.setQueryData(keys.workspace('w'), { name: 'Lab', display_prefix: 'L' });
  client.setQueryData(keys.cards('w'), studies);
  client.setQueryData(keys.teams('w', '', ''), [
    { id: 't1', name: 'Grounders', source: 'shipped', added: true, manifest: {} },
  ]);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:p(.*)*', component: AgentsView }],
  });
  await router.push(path);
  const model = ref<unknown>(null);
  const range = ref({ from: 'hypotheses', to: 'hypotheses' });
  const app = createTreeApp({
    render: () =>
      h(component, {
        ...props,
        ...(component === AssignPicker
          ? {
              modelValue: model.value,
              'onUpdate:modelValue': (v: unknown) => (model.value = v),
              range: range.value,
              'onUpdate:range': (v: { from: string; to: string }) => (range.value = v),
            }
          : {}),
      }),
  });
  app.use(VueQueryPlugin, { queryClient: client });
  app.use(router);
  app.provide(ssrContextKey, {});
  const root: TNode = node('root');
  app.mount(root);
  apps.push(app);
  await new Promise((r) => setTimeout(r, 0));
  await nextTick();
  const find = (tag: string, test: (n: TNode) => boolean) =>
    [...all(root), ...all(body)].find((n) => n.tag === tag && test(n));
  const button = (label: RegExp) =>
    find(
      'button',
      (n) => label.test(textOf(n).trim()) || label.test(String(n.props['aria-label'] ?? '')),
    );
  const click = async (label: RegExp) => {
    const b = button(label);
    expect(b, textOf(root)).toBeTruthy();
    (b!.props.onClick as (e?: unknown) => void)({ preventDefault() {}, stopPropagation() {} });
    await nextTick();
    await nextTick();
  };
  return {
    root,
    text: () => textOf(root) + textOf(body),
    find,
    button,
    click,
    model,
    range,
    options: () =>
      [...all(root), ...all(body)]
        .filter((n) => n.props.role === 'option')
        .map((n) => textOf(n).trim()),
  };
}

describe('agent stage', () => {
  it('lists team studies according to the agent’s own recorded runs', async () => {
    request.mockImplementation(async (_method: string, url: string) =>
      url === '/api/agents/a/work'
        ? [
            { card_id: 'active', active_role: 'leader' },
            { card_id: 'earlier', active_role: '' },
          ]
        : [],
    );
    const study = (id: string, title: string, extra: Partial<Card> = {}): Card =>
      ({
        id,
        title,
        board_column: 'grounding',
        assignee_type: 'team',
        role: 'auditor',
        state: 'working',
        updated_at: '2026-11-01T10:00:00Z',
        ...extra,
      }) as Card;
    const t = await mount(
      AgentDetail,
      { id: 'a' },
      [agent({})],
      'owner',
      '/',
      [
        study('active', 'Leading this study'),
        study('earlier', 'Contributed in a previous stage'),
        study('never', 'Team membership without a run'),
        study('direct', 'Direct assignment', {
          assignee_type: 'agent',
          assignee_id: 'a',
          role: '',
        }),
      ],
      null,
    );
    const now = t.find('div', (n) => n.props.class === 'agent-activity')!;
    expect(textOf(now.children.find((n) => n.tag === 'h2')!).trim()).toBe('In progress1');
    expect(textOf(now).split('Recent work')[0]).toContain('Leading this studyleader');
    expect(textOf(now).split('Recent work')[0]).not.toContain('Contributed in a previous stage');
    await t.click(/^Work$/);
    expect(t.text()).toContain('Leading this study');
    expect(t.text()).toContain('Contributed in a previous stage');
    expect(t.text()).toContain('Direct assignment');
    expect(t.text()).not.toContain('Team membership without a run');
  });

  it('keeps instructions and customization under Capabilities', async () => {
    request.mockImplementation(async (_method: string, url: string) =>
      url === '/api/agents/a/customize'
        ? { skills: [], connectors: [], teams: [], team_member: false }
        : [],
    );
    const t = await mount(AgentDetail, { id: 'a' }, [agent({})], 'owner');
    await t.click(/^Settings$/);
    expect(t.button(/^General$/)).toBeTruthy();
    expect(t.button(/^Access$/)).toBeTruthy();
    expect(Boolean(t.button(/^Instructions$/))).toBe(false);
    expect(Boolean(t.button(/^Skills & connectors$/))).toBe(false);
    await t.click(/^Capabilities$/);
    await t.click(/^Instructions$/);
    expect(t.find('textarea', (n) => n.props['aria-label'] === 'Agent instructions')).toBeTruthy();
    await t.click(/^Customize$/);
    await vi.waitFor(() => expect(t.text()).toContain('Skills'));
  });

  it('shows a failed instruction save without discarding the draft', async () => {
    request.mockRejectedValue(new Error('Save failed'));
    const t = await mount(AgentDetail, { id: 'a' }, [agent({})], 'owner');
    await t.click(/^Capabilities$/);
    await t.click(/^Instructions$/);
    const input = t.find('textarea', (n) => n.props['aria-label'] === 'Agent instructions')!;
    (input.props['onUpdate:modelValue'] as (value: string) => void)('Draft instructions');
    await nextTick();
    const form = t.find('form', () => true)!;
    await (form.props.onSubmit as (event: unknown) => Promise<void>)({ preventDefault() {} });
    await nextTick();
    expect(t.text()).toContain('Save failed');
    expect((input as unknown as { value: string }).value).toBe('Draft instructions');
  });

  it('does not show an old workspace save error after switching', async () => {
    let rejectSave!: (error: Error) => void;
    request.mockImplementation((method: string, url: string) =>
      method === 'PATCH'
        ? new Promise((_resolve, reject) => {
            rejectSave = reject;
          })
        : Promise.resolve(url === '/api/agents/a' ? agent({}) : []),
    );
    const t = await mount(AgentDetail, { id: 'a' }, [agent({})], 'owner');
    await t.click(/^Capabilities$/);
    await t.click(/^Instructions$/);
    const form = t.find('form', () => true)!;
    const saving = (form.props.onSubmit as (event: unknown) => Promise<void>)({
      preventDefault() {},
    });
    workspaceId.value = 'another-workspace';
    await nextTick();
    rejectSave(new Error('Old workspace failure'));
    await saving;
    await nextTick();
    expect(t.text()).not.toContain('Old workspace failure');
  });

  it('keeps another owner’s instructions read-only without saving', async () => {
    const t = await mount(AgentDetail, { id: 'a' }, [agent({ owner_id: 'u2' })], 'member');
    await t.click(/^Capabilities$/);
    await t.click(/^Instructions$/);
    expect(
      t.find('textarea', (n) => n.props['aria-label'] === 'Agent instructions')?.props.readonly,
    ).toBe(true);
    expect(t.button(/^Save$/)).toBeFalsy();
    expect(request.mock.calls.some((call) => call[0] === 'PATCH')).toBe(false);
  });

  it('offers every stage and No stage in the create form and sends the choice', async () => {
    request.mockImplementation(async (method: string) =>
      method === 'GET' ? [] : agent({ id: 'new' }),
    );
    const t = await mount(AgentsView, { create: true }, []);
    await t.click(/^Stage: Grounding$/);
    expect(t.options()).toEqual([
      'Grounding',
      'Hypotheses',
      'Experimentation',
      'Validation',
      'Proof',
      'No stage',
    ]);
    const name = t.find('input', (n) => n.props['aria-label'] === 'Agent name')!;
    (name.props['onUpdate:modelValue'] as (v: string) => void)('Reader');
    await t.click(/^Validation$/);
    await nextTick();
    const form = t.find('form', () => true)!;
    await (form.props.onSubmit as (e: unknown) => Promise<void>)({ preventDefault() {} });
    const post = request.mock.calls.find((c) => c[0] === 'POST');
    expect(post?.[2]).toMatchObject({ name: 'Reader', stage: 'validation' });
  });

  it('creates an agent with No stage', async () => {
    request.mockImplementation(async (method: string) =>
      method === 'GET' ? [] : agent({ id: 'new', stage: '' }),
    );
    const t = await mount(AgentsView, { create: true }, []);
    const name = t.find('input', (n) => n.props['aria-label'] === 'Agent name')!;
    (name.props['onUpdate:modelValue'] as (v: string) => void)('Reader');
    await t.click(/^Stage: Grounding$/);
    await t.click(/^No stage$/);
    await nextTick();
    const form = t.find('form', () => true)!;
    await (form.props.onSubmit as (e: unknown) => Promise<void>)({ preventDefault() {} });
    expect(request.mock.calls.find((c) => c[0] === 'POST')?.[2]).toMatchObject({
      name: 'Reader',
      stage: '',
    });
  });

  it('saves a stage selected from the agent settings menu', async () => {
    request.mockImplementation((method: string, url: string) =>
      Promise.resolve(
        method === 'PATCH' || url === '/api/agents/a' ? agent({ stage: 'validation' }) : [],
      ),
    );
    const t = await mount(
      AgentDetail,
      { id: 'a' },
      [agent({ stage: '' })],
      'owner',
      '/x?tab=settings',
    );
    await t.click(/^Stage: No stage$/);
    const option = t.find(
      'button',
      (n) => n.props.role === 'option' && textOf(n) === 'Validation',
    )!;
    expect(option).toBeTruthy();
    (option.props.onClick as () => void)();
    await nextTick();
    const form = t.find('form', () => true)!;
    await (form.props.onSubmit as (event: unknown) => Promise<void>)({ preventDefault() {} });
    expect(request.mock.calls.find((call) => call[0] === 'PATCH')?.[2]).toMatchObject({
      stage: 'validation',
    });
  });

  it('shows and saves the Study report template and keeps built-ins read-only', async () => {
    request.mockImplementation((method: string, url: string) =>
      Promise.resolve(
        method === 'PATCH' || url === '/api/agents/a'
          ? agent({ report_template: '## Results' })
          : [],
      ),
    );
    const t = await mount(
      AgentDetail,
      { id: 'a' },
      [agent({ default_report_template: '## Findings' })],
      'owner',
      '/x?tab=settings',
    );
    const input = t.find('textarea', (n) => n.props['aria-label'] === 'Study report template')!;
    expect(input).toBeTruthy();
    (input.props['onUpdate:modelValue'] as (v: string) => void)('## Results');
    await nextTick();
    await (t.find('form', () => true)!.props.onSubmit as (e: unknown) => Promise<void>)({
      preventDefault() {},
    });
    expect(request.mock.calls.find((call) => call[0] === 'PATCH')?.[2]).toMatchObject({
      report_template: '## Results',
    });
    const builtin = await mount(
      AgentDetail,
      { id: 'b' },
      [agent({ id: 'b', source: 'built_in' })],
      'owner',
      '/x?tab=settings',
    );
    expect(
      builtin.find('textarea', (n) => n.props['aria-label'] === 'Study report template')?.props
        .readonly,
    ).toBe(true);
  });

  it('flags an agent with no stage and offers Choose a stage', async () => {
    const t = await mount(AgentsView, {}, [
      agent({ id: 'a', name: 'Old', stage: '' }),
      agent({ id: 'b', name: 'Staged', stage: 'grounding' }),
    ]);
    expect(t.text()).toContain('No stage');
    expect(t.text()).toContain('Choose a stage');
    expect(t.text()).toContain('Grounding');
  });

  it('shows Aristotle as No stage with no way to pick one', async () => {
    const ari = agent({ id: 'x', name: 'Aristotle', stage: '', built_in_key: 'aristotle' });
    const list = await mount(AgentsView, {}, [ari]);
    expect(list.text()).toContain('No stage');
    expect(list.text()).not.toContain('Choose a stage');
    const detail = await mount(AgentDetail, { id: 'x' }, [ari], 'owner', '/x?tab=settings');
    expect(detail.find('select', (n) => n.props['aria-label'] === 'Agent stage')).toBeUndefined();
    expect(detail.text()).toContain('No stage');
    await detail.click(/^Start new$/);
    await detail.click(/^New study$/);
    expect(detail.text()).toContain('Aristotle cannot be assigned to a study');
  });

  it("gives Aristotle's list icon the accent background its floating window uses", async () => {
    const list = await mount(AgentsView, {}, [
      agent({ id: 'x', name: 'Aristotle', stage: '', built_in_key: 'aristotle' }),
      agent({ id: 'a', name: 'Reader', stage: 'grounding' }),
    ]);
    const avatars = all(list.root).filter(
      (n) =>
        String(n.props.class ?? '')
          .split(' ')
          .includes('avatar') && n.parent?.props.class === 'agent-cell',
    );
    expect(avatars.map((n) => String(n.props.class).includes('aristotle-avatar'))).toEqual([
      true,
      false,
    ]);
  });

  it('lists agents with Stage after Owner and no Source column', async () => {
    const t = await mount(AgentsView, {}, [agent({ id: 'a', name: 'Reader', stage: 'grounding' })]);
    const heads = all(t.root)
      .filter((n) => n.props.role === 'columnheader')
      .map((n) => textOf(n).trim());
    expect(heads).toEqual(['Name', 'Owner', 'Stage', 'Harness', 'Last updated']);
  });

  it('shows no edit controls for a laboratory agent', async () => {
    const lab = agent({ id: 'l', name: 'Lab agent', laboratory: 'built-in', owner_id: 'u1' });
    const list = await mount(AgentsView, {}, [lab]);
    expect(list.text()).toContain('Lab agent');
    expect(list.text()).not.toContain('Laboratory');
    expect(list.text()).not.toContain('Choose a stage');
    const detail = await mount(AgentDetail, { id: 'l' }, [lab], 'owner', '/x?tab=settings');
    expect(detail.button(/Delete agent/)).toBeUndefined();
    expect(detail.button(/Archive/)).toBeUndefined();
    const stage = detail.find('button', (n) => String(n.props['aria-label']).startsWith('Stage:'));
    expect(stage?.props.disabled).toBe(true);
  });

  it('shows the machine owner and name without a selector', async () => {
    memberRows = [...memberRows, { user_id: 'u2', name: 'Colleague', email: 'c@lab.test' }];
    runtimeRows = [runtime('r1', 'Bench', { owner_id: 'u2', visibility: 'workspace' })];
    const lab = agent({ id: 'l', laboratory: 'built-in', runtime_id: 'r1' });
    const t = await mount(AgentDetail, { id: 'l' }, [lab], 'owner');
    expect(t.find('select', (n) => n.props['aria-label'] === 'Machine')).toBeUndefined();
    expect(t.text()).toContain("Colleague's Bench");
    const unbound = await mount(AgentDetail, { id: 'l' }, [{ ...lab, runtime_id: null }]);
    expect(unbound.text()).toContain('Not bound to a machine');
  });

  it('names the bound machine and its CLI for a member', async () => {
    runtimeRows = [runtime('r9', 'Lab mac', { owner_id: 'u2', harness: 'codex', os: 'darwin' })];
    const lab = agent({
      id: 'l',
      laboratory: 'built-in',
      owner_id: 'u2',
      harness: 'claude',
      runtime_id: 'r9',
    });
    const t = await mount(AgentDetail, { id: 'l' }, [lab], 'member');
    expect(t.text()).toContain('Lab mac');
    expect(t.text()).toContain('Codex');
  });

  it("says when a machine runs its CLI only on its owner's studies", async () => {
    runtimeRows = [
      runtime('r1', 'Bench', { harness: 'claude', os: 'linux', has_api_key: true }),
      runtime('r2', 'Desk mac', { harness: 'hermes', os: 'darwin', has_api_key: true }),
      runtime('r3', 'Rack', { harness: 'claude', os: 'linux' }),
    ];
    const shown = async (rt: string) =>
      (
        await mount(AgentDetail, { id: 'l' }, [
          agent({ id: 'l', laboratory: 'built-in', runtime_id: rt }),
        ])
      )
        .text()
        .replace(/\s+/g, ' ');
    expect(await shown('r3')).not.toContain("only on its owner's studies");
    memberRows = [...memberRows, { user_id: 'u2', name: 'Colleague', email: 'c@lab.test' }];
    expect(await shown('r2')).toContain("Desk mac runs Hermes Agent only on its owner's studies.");
    expect(await shown('r3')).toContain("Rack runs Claude Code only on its owner's studies.");
    expect(await shown('r1')).not.toContain("only on its owner's studies");
  });

  const roster = [
    agent({ id: 'h', name: 'Hypo Agent', stage: 'hypotheses' }),
    agent({ id: 'g', name: 'Ground Agent', stage: 'grounding' }),
    agent({ id: 'n', name: 'Nostage Agent', stage: '' }),
    agent({ id: 'p', name: 'Proof Agent', stage: 'proof' }),
  ];
  it('offers an agent of the proof stage no study', async () => {
    for (const props of [{ oneAgent: true }, { agents: true }]) {
      const t = await mount(AssignPicker, props, roster);
      if ('oneAgent' in props) t.range.value = { from: 'grounding', to: 'validation' };
      await t.click(/^(Assignee|Unassigned)/);
      expect(t.text()).toContain('Hypo Agent');
      expect(t.text()).not.toContain('Proof Agent');
    }
    const detail = await mount(AgentDetail, { id: 'p' }, [roster[3]!]);
    expect(detail.text()).toContain('Proof');
    expect(detail.button(/^New study$/)).toBeUndefined();
  });
  it('offers a one-agent study only the agents of the chosen stage and fixes the scope', async () => {
    const t = await mount(AssignPicker, { oneAgent: true }, roster);
    await t.click(/^Assignee/);
    const labels = t.text();
    expect(labels).toContain('Hypo Agent');
    expect(labels).not.toContain('Ground Agent');
    expect(labels).not.toContain('Nostage Agent');
    await t.click(/Hypo Agent$/);
    expect(t.model.value).toEqual({ type: 'agent', id: 'h' });
    expect(t.range.value).toEqual({ from: 'hypotheses', to: 'hypotheses' });
    expect(t.button(/^Stages:/)?.props.disabled).toBe(true);
  });

  it('starts an Autoresearch agent on its own stage and follows a different agent', async () => {
    const t = await mount(AssignPicker, { agents: true }, roster);
    await t.click(/Unassigned/);
    await t.click(/Hypo Agent$/);
    expect(t.range.value).toEqual({ from: 'hypotheses', to: 'hypotheses' });
    await t.click(/Hypo Agent/);
    await t.click(/Ground Agent$/);
    expect(t.range.value).toEqual({ from: 'grounding', to: 'grounding' });
  });

  it('offers an Autoresearch filler only when one stage is uncovered and it is the agent stage', async () => {
    const t = await mount(AssignPicker, { agents: true }, roster);
    await t.click(/Unassigned/);
    await t.click(/New set/);
    const filler = () =>
      t
        .options()
        .filter((o) => !['No Team', 'Grounders'].includes(o))
        .join(',');
    expect(filler()).toBe('Choose an agent');
    const pick = async (stage: string) => {
      const grounders = [...all(t.root), ...all(body)].filter(
        (n) =>
          n.props.role === 'option' &&
          n.props['aria-label'] === `${stage} Team` &&
          textOf(n) === 'Grounders',
      );
      (grounders[0]!.props.onClick as () => void)();
      await nextTick();
    };
    await pick('Grounding');
    await pick('Experimentation');
    expect(filler()).toBe('Choose an agent');
    await pick('Validation');
    expect(filler()).toBe('Choose an agent,Hypo Agent');
  });
});
