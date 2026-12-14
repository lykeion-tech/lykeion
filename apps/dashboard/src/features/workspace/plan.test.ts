import { afterEach, expect, it, vi } from 'vitest';
import { h, nextTick, ref, ssrContextKey, type Component } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import SettingsView from './SettingsView.vue';
import PlanPanel from './settings/PlanPanel.vue';
import PlanBanner from './PlanBanner.vue';
import ColleaguesView from './ColleaguesView.vue';
import { workspaceId } from '../../api/session';
import { api } from '../../api/client';
import { keys } from '../../api/keys';
import { invalidationsFor } from '../../api/realtime';
import type { LykEvent, Plan } from '../../api/types';

vi.mock('../machines/MachinesView.vue', () => ({ default: { render: () => h('div') } }));
vi.mock('./settings/StoragePanel.vue', () => ({ default: { render: () => h('div') } }));
vi.mock('./settings/library/SkillPanel.vue', () => ({ default: { render: () => h('div') } }));
vi.mock('./settings/library/ConnectorPanel.vue', () => ({ default: { render: () => h('div') } }));
vi.mock('./settings/CommunicationPanel.vue', () => ({ default: { render: () => h('div') } }));
vi.mock('./settings/AnalyticsPanel.vue', () => ({ default: { render: () => h('div') } }));
vi.mock('../../ui/Modal.vue', () => ({
  default: {
    setup:
      (_: unknown, { slots }: { slots: { default(): unknown } }) =>
      () =>
        slots.default(),
  },
}));

type Call = { method: string; path: string; body: Record<string, string> | undefined };
let calls: Call[] = [];
let respond: (call: Call) => Response | Promise<Response> | undefined;
let visited: string[] = [];
const cleanups: (() => void)[] = [];
afterEach(() => {
  cleanups.splice(0).forEach((fn) => fn());
  workspaceId.value = '';
  vi.unstubAllGlobals();
});

const base: Plan = {
  on: true,
  plan: 'researcher',
  seats: 1,
  members: 1,
  pending: 0,
  read_only_at: null,
  read_only: false,
  jev: { available: false, on: false },
};
const lab: Plan = {
  ...base,
  plan: 'lab',
  seats: 10,
  members: 8,
  status: 'active',
  period: 'month',
  period_end: '2027-01-10T12:00:00Z',
};

async function mount(
  component: Component,
  plan: Plan | { on: false } | undefined,
  {
    respond: first = (() => undefined) as typeof respond,
    role = 'owner',
    at = '/settings?tab=plan',
    props = {} as Record<string, unknown>,
    desktop = false,
  } = {},
) {
  calls = [];
  visited = [];
  respond = first;
  vi.stubGlobal('document', {
    baseURI: 'http://localhost/',
    addEventListener() {},
    removeEventListener() {},
  });
  vi.stubGlobal('Document', class {});
  vi.stubGlobal('ShadowRoot', class {});
  vi.stubGlobal('window', {
    innerWidth: 1000,
    addEventListener() {},
    removeEventListener() {},
    location: { assign: (url: string) => visited.push(url) },
    lykeionDesktop: desktop ? {} : undefined,
  });
  vi.stubGlobal(
    'fetch',
    vi.fn(async (path: string, init: RequestInit) => {
      const call = {
        method: init.method!,
        path,
        body: init.body ? JSON.parse(String(init.body)) : undefined,
      };
      calls.push(call);
      return (
        (await respond(call)) ??
        Response.json(
          path.endsWith('/plan') && plan ? plan : path === '/api/workspaces' ? workspaces : [],
        )
      );
    }),
  );
  const workspaces = [
    { id: 'w', name: 'Lab A', role },
    { id: 'w2', name: 'Lab B', role: 'owner' },
  ];
  workspaceId.value = 'w';
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  client.setQueryData(keys.me, { id: 'u', name: 'Ana', email: 'a@lab.test' });
  client.setQueryData(keys.workspaces, workspaces);
  client.setQueryData(keys.workspace('w'), { id: 'w', name: 'Lab A', description: '' });
  if (plan) client.setQueryData(keys.plan('w'), plan);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:path(.*)*', component: { render: () => null } }],
  });
  await router.push(at);
  const shown = ref(props);
  const app = createTreeApp({ render: () => h(component, shown.value) });
  app.use(VueQueryPlugin, { queryClient: client });
  app.use(router);
  app.provide(ssrContextKey, {});
  const root = node('root');
  app.mount(root);
  cleanups.push(() => {
    app.unmount();
    client.clear();
  });
  await nextTick();
  return { root, client, router };
}
type Root = ReturnType<typeof node>;
const nameOf = (n: Root) => String(n.props['aria-label'] ?? textOf(n).trim());
const buttons = (root: Root) =>
  all(root)
    .filter((n) => n.tag === 'button')
    .map(nameOf);
const links = (root: Root) =>
  all(root)
    .filter((n) => n.tag === 'a')
    .map((n) => [textOf(n).trim(), n.props.href]);
async function click(root: Root, name: string) {
  const button = all(root).find((n) => n.tag === 'button' && nameOf(n) === name);
  if (!button) throw new Error(`no ${name} in ${buttons(root)}`);
  await (button.props.onClick as () => unknown)();
  await nextTick();
}
async function choose(root: Root, period: string) {
  const radio = all(root).find((n) => n.tag === 'input' && n.props.value === period)!;
  (radio.props.onChange as () => void)();
  await nextTick();
}
const posts = () => calls.filter((c) => c.method === 'POST');

it('offers Group and Lab to an owner on Researcher', async () => {
  const { root } = await mount(PlanPanel, base);
  expect(buttons(root)).toEqual(['Get Group, billed monthly', 'Get Lab, billed monthly']);
  const text = textOf(root);
  for (const t of [
    'Researcher',
    '$39 a month',
    'or $390 a year',
    '$79 a month',
    'or $790 a year',
    '2 months free',
    'Excluding tax',
  ])
    expect(text).toContain(t);
});

it('changes both prices and what is bought with the period', async () => {
  const { root } = await mount(PlanPanel, base);
  respond = (c) =>
    c.method === 'POST' ? Response.json({ url: 'https://checkout.stripe.com/c/1' }) : undefined;
  await choose(root, 'year');
  const text = textOf(root);
  for (const t of [
    '$390 a year',
    '$78 less than paying monthly',
    '$790 a year',
    '$158 less than paying monthly',
  ])
    expect(text).toContain(t);
  expect(buttons(root)).toEqual(['Get Group, billed yearly', 'Get Lab, billed yearly']);
  await click(root, 'Get Lab, billed yearly');
  expect(posts()[0]).toMatchObject({
    path: '/api/workspaces/w/plan/checkout',
    body: { plan: 'lab', period: 'year' },
  });
  expect(posts()[0]!.body!.request_key).toMatch(/^[0-9a-f-]{36}$/);
  expect(visited).toEqual(['https://checkout.stripe.com/c/1']);
});

it('sends the same request again only while its answer is unknown', async () => {
  const { root } = await mount(PlanPanel, base);
  const statuses = [503, 409, 200];
  respond = (c) => {
    if (c.method !== 'POST') return;
    const status = statuses.shift()!;
    return Response.json(
      status === 200 ? { url: 'https://checkout.stripe.com/c/1' } : { error: 'No.' },
      { status },
    );
  };
  await click(root, 'Get Lab, billed monthly');
  expect(textOf(root)).toContain('No.');
  await click(root, 'Get Lab, billed monthly');
  await click(root, 'Get Lab, billed monthly');
  const sent = posts().map((c) => c.body!.request_key);
  expect(sent[1]).toBe(sent[0]);
  expect(sent[2]).not.toBe(sent[1]);
  expect(visited).toHaveLength(1);
});

it('never follows an address that is not a secure one', async () => {
  const { root } = await mount(PlanPanel, base);
  respond = (c) =>
    c.method === 'POST' ? Response.json({ url: 'javascript:alert(1)' }) : undefined;
  await click(root, 'Get Group, billed monthly');
  expect(visited).toEqual([]);
  expect(all(root).some((n) => n.props.role === 'alert')).toBe(true);
});

it('gives the desktop app a link to open in the browser', async () => {
  const { root } = await mount(PlanPanel, base, { desktop: true });
  respond = (c) =>
    c.method === 'POST' ? Response.json({ url: 'https://checkout.stripe.com/c/1' }) : undefined;
  await click(root, 'Get Group, billed monthly');
  expect(visited).toEqual([]);
  expect(links(root)).toContainEqual(['Continue to Stripe', 'https://checkout.stripe.com/c/1']);
});

it('marks the plan in the address without buying it', async () => {
  const { root } = await mount(PlanPanel, base, { at: '/settings?tab=plan&plan=lab&period=year' });
  expect(buttons(root)).toEqual(['Get Group, billed yearly', 'Get Lab, billed yearly']);
  const chosen = all(root).filter((n) => String(n.props.class).split(' ').includes('chosen'));
  expect(chosen.map((n) => textOf(n))).toEqual([expect.stringContaining('$790')]);
  expect(posts()).toEqual([]);
});

it('ignores an unknown plan or period in the address', async () => {
  const { root } = await mount(PlanPanel, base, { at: '/settings?tab=plan&plan=gold&period=week' });
  expect(buttons(root)).toEqual(['Get Group, billed monthly', 'Get Lab, billed monthly']);
  expect(all(root).some((n) => String(n.props.class).split(' ').includes('chosen'))).toBe(false);
});

it.each([
  [
    'Lab by month',
    lab,
    ['$79 a month', '8 of 10 people', 'renews 10 January 2027'],
    ['less', 'a year'],
  ],
  [
    'Group by year',
    { ...lab, plan: 'group', seats: 5, members: 3, period: 'year' },
    ['$390 a year', '3 of 5 people'],
    ['less'],
  ],
  [
    'cancelled',
    { ...lab, cancel_at: '2027-01-10T12:00:00Z' },
    ['ends 10 January 2027'],
    ['renews'],
  ],
  ['with invitations', { ...lab, pending: 2 }, ['8 of 10 people, 2 invited'], []],
] as [string, Plan, string[], string[]][])(
  'shows an owner their plan: %s',
  async (_name, plan, shown, hidden) => {
    const { root } = await mount(PlanPanel, plan);
    expect(buttons(root)).toEqual(
      plan.cancel_at
        ? ['Adjust plan', 'Update', 'View invoices']
        : ['Adjust plan', 'Update', 'View invoices', 'Cancel plan'],
    );
    for (const t of shown) expect(textOf(root)).toContain(t);
    for (const t of [...hidden, 'Only owners can change the plan'])
      expect(textOf(root)).not.toContain(t);
  },
);

it.each([
  ['Adjust plan', { flow: 'plan' }],
  ['Update', { flow: 'payment' }],
  ['View invoices', undefined],
  ['Cancel plan', { flow: 'cancel' }],
])('opens Stripe billing for an owner: %s', async (label, body) => {
  const { root } = await mount(PlanPanel, lab);
  respond = (c) =>
    c.method === 'POST' ? Response.json({ url: 'https://billing.stripe.com/p/1' }) : undefined;
  await click(root, label);
  expect(posts()).toEqual([{ method: 'POST', path: '/api/workspaces/w/plan/portal', body }]);
  expect(visited).toEqual(['https://billing.stripe.com/p/1']);
});

it('tells an owner how long the plan lasts after cancelling', async () => {
  const { root } = await mount(PlanPanel, lab);
  expect(textOf(root)).toContain('keeps Lab until 10 January 2027, then moves to Researcher');
});

it('shows Enterprise people and a way to reach us', async () => {
  const { root } = await mount(PlanPanel, { ...base, plan: 'enterprise', seats: 25, members: 12 });
  expect(textOf(root)).toContain('Enterprise');
  expect(textOf(root)).toContain('12 of 25 people');
  expect(textOf(root)).toContain('Contact us');
  expect(textOf(root)).not.toContain('$');
  expect(buttons(root)).toEqual([]);
});

it.each(['admin', 'member'])('shows an %s the plan without prices or buttons', async (role) => {
  for (const plan of [
    base,
    { ...lab, status: undefined, period: undefined, period_end: undefined },
  ]) {
    const { root } = await mount(PlanPanel, plan, {
      role,
      respond: (c) =>
        c.path.endsWith('/members')
          ? Response.json([
              { user_id: 'o', name: 'Ada Lovelace', email: 'ada@lab.test', role: 'owner' },
              { user_id: 'm', name: 'Bo', email: 'bo@lab.test', role: 'member' },
            ])
          : undefined,
    });
    await vi.waitFor(() =>
      expect(textOf(root)).toContain('Only owners can change the plan: Ada Lovelace.'),
    );
    expect(textOf(root)).not.toContain('Bo');
    expect(textOf(root)).not.toContain('renews');
    expect(textOf(root)).not.toContain('$');
    expect(buttons(root)).toEqual([]);
  }
});

it('asks Stripe once after paying, then cleans the address', async () => {
  const { root, router } = await mount(PlanPanel, base, {
    at: '/settings?tab=plan&checkout=done',
    respond: (c) => (c.method === 'POST' ? Response.json(lab) : undefined),
  });
  await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe('/settings?tab=plan'));
  expect(posts()).toEqual([
    { method: 'POST', path: '/api/workspaces/w/plan/refresh', body: undefined },
  ]);
  expect(textOf(root)).toContain('8 of 10 people');
});

it('does not claim a payment Stripe has not confirmed', async () => {
  const { root, router } = await mount(PlanPanel, base, {
    at: '/settings?tab=plan&checkout=done',
    respond: (c) => (c.method === 'POST' ? Response.json(base) : undefined),
  });
  await vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe('/settings?tab=plan'));
  expect(textOf(root)).toContain('Stripe has not confirmed the payment yet.');
});

it('buys for the workspace on the page after switching', async () => {
  const { root, client } = await mount(PlanPanel, base);
  client.setQueryData(keys.workspace('w2'), { id: 'w2', name: 'Lab B' });
  client.setQueryData(keys.plan('w2'), base);
  workspaceId.value = 'w2';
  await nextTick();
  await nextTick();
  respond = (c) =>
    c.method === 'POST' ? Response.json({ url: 'https://checkout.stripe.com/c/1' }) : undefined;
  await click(root, 'Get Group, billed monthly');
  expect(posts().map((c) => c.path)).toEqual(['/api/workspaces/w2/plan/checkout']);
});

it('does not open a page that was asked for another workspace', async () => {
  const { root, client } = await mount(PlanPanel, base);
  let answer!: (r: Response) => void;
  respond = (c) => (c.method === 'POST' ? new Promise((resolve) => (answer = resolve)) : undefined);
  const clicked = click(root, 'Get Group, billed monthly');
  client.setQueryData(keys.plan('w2'), base);
  workspaceId.value = 'w2';
  await nextTick();
  answer(Response.json({ url: 'https://checkout.stripe.com/c/1' }));
  await clicked;
  expect(visited).toEqual([]);
});

it('hides the page while plans are off', async () => {
  const off = await mount(SettingsView, { on: false }, { props: { section: 'plan' } });
  expect(buttons(off.root)).not.toContain('Billing');
  expect(textOf(off.root)).toContain('Personal information');
  const on = await mount(SettingsView, base, { props: { section: 'plan' } });
  expect(buttons(on.root)).toContain('Billing');
  expect(textOf(on.root)).not.toContain('Personal information');
  expect(textOf(on.root)).toContain('Lab A workspace');
  expect(all(on.root).some((n) => n.tag === 'h2' && textOf(n) === 'Billing')).toBe(true);
});

it('treats a server without plans as off', async () => {
  const { root } = await mount(SettingsView, undefined, { props: { section: 'plan' } });
  respond = (c) =>
    c.path.endsWith('/plan') ? Response.json({ error: 'not found' }, { status: 404 }) : undefined;
  await vi.waitFor(() => expect(textOf(root)).toContain('Personal information'));
});

it.each([
  ['delete', lab, true],
  ['delete', base, false],
  ['delete', { ...lab, plan: 'researcher', status: 'canceled' }, false],
] as [string, Plan, boolean][])(
  'says whether deleting cancels the plan',
  async (_kind, plan, cancels) => {
    const { root } = await mount(SettingsView, plan, { props: { section: 'general' } });
    const confirm = vi.fn((_text: string) => false);
    vi.stubGlobal('confirm', confirm);
    await click(root, 'Delete workspace');
    expect(
      confirm.mock.calls[0]![0].includes(
        'This cancels the plan at once, and the time left is not refunded.',
      ),
    ).toBe(cancels);
  },
);

const apple: Plan = { ...lab, seller: 'apple' };
const appleSentence =
  "Apple bills this plan and keeps charging until you cancel it in your Apple Account's subscriptions.";

it('shows a plan billed by Apple with a link to Apple', async () => {
  const { root } = await mount(PlanPanel, apple);
  expect(textOf(root)).toContain('Lab · Billed by Apple');
  expect(textOf(root)).not.toContain('$79');
  expect(buttons(root)).toEqual([]);
  expect(links(root)).toEqual([
    ['Manage with Apple', 'https://apps.apple.com/account/subscriptions'],
  ]);
  const a = all(root).find((n) => n.tag === 'a')!;
  expect(a.props.target).toBe('_blank');
  expect(a.props.rel).toBe('noopener noreferrer');
});

it.each([
  ['an Apple plan that renews', apple, true],
  ['an Apple plan that ends', { ...apple, cancel_at: '2027-01-10T12:00:00Z' }, false],
  ['an Apple plan in billing retry', { ...apple, status: 'past_due' }, true],
] as [string, Plan, boolean][])('warns before deleting %s', async (_n, plan, warns) => {
  const { root } = await mount(SettingsView, plan, { props: { section: 'general' } });
  const confirm = vi.fn((_text: string) => true);
  vi.stubGlobal('confirm', confirm);
  await click(root, 'Delete workspace');
  const text = confirm.mock.calls[0]![0];
  expect(text.includes(appleSentence)).toBe(warns);
  expect(text).not.toContain('This cancels the plan at once');
  const del = calls.find((c) => c.method === 'DELETE')!;
  expect(del.path).toBe(warns ? '/api/workspaces/w?apple=keep' : '/api/workspaces/w');
});

it('does not send the Apple flag for a Stripe plan', async () => {
  const { root } = await mount(SettingsView, lab, { props: { section: 'general' } });
  vi.stubGlobal('confirm', () => true);
  await click(root, 'Delete workspace');
  expect(calls.find((c) => c.method === 'DELETE')!.path).toBe('/api/workspaces/w');
});

const over = {
  ...base,
  plan: 'group',
  seats: 5,
  members: 8,
  read_only_at: '2026-12-24T12:00:00Z',
} as Plan;
it.each([
  [
    'owner',
    over,
    'This workspace has 8 people and its plan allows 5. It becomes read-only on 24 December.',
    'See plans',
  ],
  ['member', over, 'It becomes read-only on 24 December. Ask an owner to fix this.', ''],
  [
    'owner',
    { ...over, read_only: true },
    'This workspace is read-only. It has 8 people and its plan allows 5.',
    'See plans',
  ],
  ['admin', { ...over, read_only: true }, 'Ask an owner to fix this.', ''],
  [
    'owner',
    { ...lab, status: 'past_due' },
    'The last payment failed. Update the card to keep your plan.',
    'Manage billing',
  ],
  [
    'owner',
    { ...apple, status: 'past_due' },
    'The last payment failed. Update your payment method with Apple to keep your plan.',
    'See plan',
  ],
  ['owner', lab, '', ''],
  ['member', base, '', ''],
  ['owner', { on: false }, '', ''],
] as [string, Plan, string, string][])(
  'tells an %s about the plan in the banner',
  async (role, plan, text, link) => {
    const { root } = await mount(PlanBanner, plan, { role, at: '/studies' });
    if (text) expect(textOf(root)).toContain(text);
    else expect(textOf(root)).toBe('');
    expect(links(root)).toEqual(link ? [[link, '/settings?tab=plan']] : []);
  },
);

it('reads the plan again when an action is refused for it', async () => {
  await mount(PlanBanner, lab, { at: '/studies' });
  respond = (c) =>
    c.path === '/api/cards'
      ? Response.json({ error: 'read-only', code: 'plan_read_only' }, { status: 402 })
      : undefined;
  await expect(api('POST', '/api/cards', {})).rejects.toThrow('read-only');
  await vi.waitFor(() =>
    expect(calls.some((c) => c.method === 'GET' && c.path === '/api/workspaces/w/plan')).toBe(true),
  );
});

it.each([
  ['owner', [['See plans', '/settings?tab=plan']], ''],
  ['admin', [], 'Ask an owner to change the plan.'],
] as [string, string[][], string][])(
  'explains a full workspace to an %s who invites',
  async (role, wanted, text) => {
    const { root } = await mount(
      ColleaguesView,
      { ...base, plan: 'group' },
      { role, at: '/colleagues' },
    );
    respond = (c) =>
      c.method === 'POST'
        ? Response.json(
            { error: 'This workspace has as many people as its plan allows.', code: 'plan_full' },
            { status: 402 },
          )
        : undefined;
    await click(root, 'Invite');
    const form = all(root).find((n) => n.tag === 'form')!;
    await (form.props.onSubmit as (e: unknown) => unknown)({ preventDefault() {} });
    await vi.waitFor(() =>
      expect(textOf(root)).toContain('This workspace has as many people as its plan allows.'),
    );
    expect(links(form)).toEqual(wanted);
    if (text) expect(textOf(form)).toContain(text);
  },
);

it('follows changes to the plan and the people', () => {
  const event = (type: string) =>
    ({ id: 1, workspace_id: 'w', type, payload: {}, card_id: null }) as unknown as LykEvent;
  for (const type of ['plan.updated', 'member.joined', 'invitation.created'])
    expect(invalidationsFor('w', event(type))).toContainEqual(keys.plan('w'));
});

const withJev = { ...lab, jev: { available: true, on: false } };
const jevOn = {
  ...lab,
  jev: { available: true, on: true, by: 'Ana', used: 1204, limit: 5000 },
};
const jevSwitch = (root: Root) => all(root).find((n) => n.props.role === 'switch');
const puts = () => calls.filter((c) => c.method === 'PUT');

it('asks before turning included Jev on', async () => {
  const { root } = await mount(PlanPanel, withJev, {
    respond: (c) => (c.method === 'PUT' ? Response.json(jevOn) : undefined),
  });
  expect(jevSwitch(root)!.props['aria-checked']).toBe(false);
  expect(textOf(root)).not.toContain('is sent to TypeSafe');
  expect(textOf(root)).not.toContain('requests used');
  await click(root, 'Jev');
  expect(textOf(root)).toContain('TypeSafe AI, Inc. in the United States');
  await click(root, 'Cancel');
  expect(textOf(root)).not.toContain('TypeSafe AI, Inc.');
  expect(puts()).toEqual([]);

  await click(root, 'Jev');
  expect(puts()).toEqual([]);
  await click(root, 'Turn on');
  expect(puts()).toEqual([
    { method: 'PUT', path: '/api/workspaces/w/plan/jev', body: { on: true } },
  ]);
  expect(jevSwitch(root)!.props['aria-checked']).toBe(true);
  expect(textOf(root)).toContain('1,204 of 5,000 requests used this month');
  expect(textOf(root)).not.toContain('TypeSafe AI, Inc.');
});

it('turns included Jev off at once and keeps it on when that fails', async () => {
  const { root } = await mount(PlanPanel, jevOn, {
    respond: (c) =>
      c.method === 'PUT' ? Response.json({ error: 'Try later.' }, { status: 503 }) : undefined,
  });
  await click(root, 'Jev');
  expect(puts()).toMatchObject([{ body: { on: false } }]);
  expect(textOf(root)).toContain('Try later.');
  expect(jevSwitch(root)!.props['aria-checked']).toBe(true);
  respond = (c) => (c.method === 'PUT' ? Response.json(withJev) : undefined);
  await click(root, 'Jev');
  expect(jevSwitch(root)!.props['aria-checked']).toBe(false);
});

it('shows included Jev only where the plan has it', async () => {
  for (const plan of [base, { ...lab, plan: 'group' as const, seats: 5 }]) {
    const { root } = await mount(PlanPanel, plan);
    expect(textOf(root)).not.toContain('Jev');
  }
});

it('tells a member whether included Jev is on, without a switch', async () => {
  for (const [on, says] of [
    [true, 'On'],
    [false, 'Off'],
  ] as const) {
    const { root } = await mount(
      PlanPanel,
      { ...lab, jev: { available: true, on } },
      { role: 'member' },
    );
    expect(jevSwitch(root)).toBeUndefined();
    expect(textOf(root)).toContain('Jev');
    expect(all(root).some((n) => textOf(n).trim() === says)).toBe(true);
    expect(textOf(root)).not.toContain('requests used');
  }
});

it('hides the TypeSafe key on API Tokens when the plan includes Jev', async () => {
  for (const [plan, shown] of [
    [jevOn, false],
    [withJev, false],
    [{ on: false } as const, true],
  ] as const) {
    const { root } = await mount(SettingsView, plan, { props: { section: 'tokens' } });
    expect(textOf(root).includes('TypeSafe key')).toBe(shown);
  }
});
