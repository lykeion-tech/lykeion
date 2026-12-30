import { createApp, h, nextTick, type App, type Component } from 'vue';
import { VueQueryPlugin } from '@tanstack/vue-query';
import { vi } from 'vitest';
import type {
  AgentDefinition,
  Card,
  Me,
  Member,
  Research,
  Runtime,
  StoreTeam,
  TeamManifest,
  Workspace,
} from '../apps/dashboard/src/api/types';

// Mounts dashboard screens in happy-dom with their own router, query cache and
// API client. Only the server is played: a test says what each request answers,
// then clicks and types as a person would. Files using it start with
// `// @vitest-environment happy-dom`.

export interface LabRequest {
  method: string;
  path: string; // without the query
  query: URLSearchParams;
  // Each test knows the shape it expects to be sent.
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  body: any;
  workspace: string | null;
}
type Answer = unknown | ((request: LabRequest) => unknown);
/** Keys are `METHOD /path`; `*` stands for one path segment. */
export type Answers = Record<string, Answer>;

/** An answer the server refuses with, or any reply that isn't plain JSON. */
export const refuse = (status: number, error: string, more: Record<string, unknown> = {}) =>
  new Response(JSON.stringify({ error, ...more }), { status });

// happy-dom leaves an option without a label attribute unlabelled; browsers read its text.
if (typeof HTMLOptionElement !== 'undefined')
  Object.defineProperty(HTMLOptionElement.prototype, 'label', {
    get(this: HTMLOptionElement) {
      return this.getAttribute('label') ?? this.text;
    },
    configurable: true,
  });

const at = '2026-12-01T09:00:00Z';
export const me: Me = {
  avatar_url: '',
  id: 'u1',
  email: 'ada@lab.test',
  name: 'Ada',
  google_sub: null,
  timezone: 'Europe/Rome',
  created_at: at,
  career_stage: 'postdoc',
  onboarded_at: at,
  typesafe_key_set: false,
  openrouter_key_set: false,
};
export const workspace: Workspace = {
  id: 'w1',
  slug: 'lab',
  name: 'Test Lab',
  created_at: at,
  description: '',
  research_context: '',
  card_prefix: 'LAB',
  logo_blob: '',
  display_prefix: 'LAB',
  event_cursor: 1,
  role: 'owner',
  settings: {},
};
export const members: Member[] = [
  {
    avatar_url: '',
    user_id: 'u1',
    role: 'owner',
    created_at: at,
    email: 'ada@lab.test',
    name: 'Ada',
  },
  {
    avatar_url: '',
    user_id: 'u2',
    role: 'member',
    created_at: at,
    email: 'ben@lab.test',
    name: 'Ben',
  },
];
export const agent = (over: Partial<AgentDefinition> = {}): AgentDefinition => ({
  avatar_url: '',
  id: 'a1',
  workspace_id: 'w1',
  name: 'Reader',
  description: 'Reads papers',
  instructions: 'Read carefully.',
  harness: 'claude',
  model: '',
  stage: 'grounding',
  laboratory: '',
  runtime_id: 'r1',
  visibility: 'workspace',
  owner_id: 'u1',
  archived_at: null,
  source: 'custom',
  created_at: at,
  updated_at: at,
  ...over,
});
export const runtime = (over: Partial<Runtime> = {}): Runtime => ({
  id: 'r1',
  workspace_id: 'w1',
  owner_id: 'u1',
  daemon_id: 'd1',
  harness: 'claude',
  device_name: 'Lab Mac',
  custom_name: null,
  status: 'online',
  last_seen_at: at,
  max_concurrent: null,
  created_at: at,
  active_runs: 0,
  cli_version: '2.1.69',
  os: 'darwin',
  arch: 'arm64',
  kernel: '',
  language: '',
  bases: {},
  ...over,
});
export const card = (over: Partial<Card> = {}): Card => ({
  id: 'c1',
  workspace_id: 'w1',
  number: 1,
  title: 'Sleep and memory',
  question: 'Does sleep consolidate memory?',
  research_id: null,
  assignee_type: null,
  assignee_id: null,
  owner_id: 'u1',
  deadline: null,
  spent_usd: 0,
  board_column: 'grounding',
  kind: 'study',
  state: 'working',
  flag: '',
  ending: '',
  end_reason: '',
  rounds: 1,
  version: 1,
  created_at: at,
  round: 1,
  handoff_note: '',
  gating_until: null,
  updated_at: at,
  position: 1,
  queued: false,
  role: '',
  pack_id: null,
  block_kind: '',
  scope_from: 'grounding',
  scope_to: 'validation',
  teams: {},
  redos: 0,
  off_label: [],
  attachments: [],
  services: [],
  ...over,
});
export const project = (over: Partial<Research> = {}): Research => ({
  id: 'p1',
  workspace_id: 'w1',
  name: 'Memory',
  description: 'How memories settle.',
  status: 'planned',
  priority: 'none',
  start_date: null,
  due_date: null,
  lead_type: null,
  lead_id: null,
  created_by: 'u1',
  created_at: at,
  updated_at: at,
  ...over,
});
export const manifest = (over: Partial<TeamManifest> = {}): TeamManifest => ({
  name: 'Readers',
  description: 'Reads the literature.',
  domain: 'general',
  stage: 'grounding',
  leader: { name: 'Lead', role: 'leader', agent: { harness: 'claude', instructions: 'Lead.' } },
  auditor: { name: 'Audit', role: 'auditor', agent: { harness: 'claude', instructions: 'Audit.' } },
  members: [
    { name: 'Scout', role: 'member', agent: { harness: 'claude', instructions: 'Scout.' } },
  ],
  criteria: ['Every claim has a source'],
  steps: 3,
  ...over,
});
export const team = (over: Partial<StoreTeam> = {}): StoreTeam => ({
  avatar_url: '',
  id: 't1',
  created_at: at,
  name: 'Readers',
  source: 'uploaded',
  domain: 'general',
  stage: 'grounding',
  manifest: manifest(),
  added: true,
  ...over,
});

const everyday: Answers = {
  'GET /api/me': me,
  'GET /api/workspaces': [workspace],
  'GET /api/workspaces/w1': workspace,
  'GET /api/workspaces/w1/plan': { on: false },
  'GET /api/workspaces/w1/members': members,
  'GET /api/workspaces/w1/invitations': [],
  'GET /api/tokens': [],
  'GET /api/decisions': [],
  'GET /api/decisions/count': { open: 0, due_soon: 0 },
  'GET /api/study-proposals': { items: [], next_cursor: null },
  'GET /api/cards': [],
  'GET /api/proofs': [],
  'GET /api/researches': [],
  'GET /api/agents': [agent()],
  'GET /api/teams': [team()],
  'GET /api/runtimes': [runtime()],
  'GET /api/skills': [],
  'GET /api/connectors': [],
  'GET /api/autoresearch': [],
  'GET /api/laboratories': [],
  'GET /api/coresearch/conversations': [],
  'GET /api/coresearch/projects': [],
};

let answers: Answers = {};
/** Every request the screens sent, oldest first. */
export const requests: LabRequest[] = [];
export const sent = (method: string, path: string) =>
  requests.filter((r) => r.method === method && r.path === path);

/** Answers these requests from now on, on top of what is already answered. */
export function answer(more: Answers) {
  answers = { ...answers, ...more };
}

function find(method: string, path: string): Answer {
  const exact = `${method} ${path}`;
  if (exact in answers) return answers[exact];
  const key = Object.keys(answers).find(
    (k) =>
      k.includes('*') &&
      new RegExp(`^${k.replace(/[.+?^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '[^/]+')}$`).test(
        exact,
      ),
  );
  return key === undefined ? refuse(404, `No answer for ${exact}`) : answers[key];
}

async function play(input: RequestInfo | URL, init: RequestInit = {}): Promise<Response> {
  const url = new URL(String(input), 'http://lab.test');
  const request: LabRequest = {
    method: init.method ?? 'GET',
    path: decodeURIComponent(url.pathname),
    query: url.searchParams,
    body: typeof init.body === 'string' ? JSON.parse(init.body) : init.body,
    workspace: (init.headers as Record<string, string> | undefined)?.['X-Workspace-ID'] ?? null,
  };
  requests.push(request);
  const found = find(request.method, request.path);
  const value = await (typeof found === 'function' ? found(request) : found);
  if (value instanceof Response) return value.clone();
  if (value === undefined) return new Response(null, { status: 204 });
  return new Response(JSON.stringify(value), { status: 200 });
}

/** A socket that opens and stays quiet until the test speaks for the server. */
export class LabSocket extends EventTarget {
  static readonly CONNECTING = 0;
  static readonly OPEN = 1;
  static readonly CLOSING = 2;
  static readonly CLOSED = 3;
  static all: LabSocket[] = [];
  readyState = 1;
  binaryType = 'blob';
  sent: unknown[] = [];
  onopen: ((e: Event) => void) | null = null;
  onmessage: ((e: MessageEvent) => void) | null = null;
  onclose: ((e: Event) => void) | null = null;
  onerror: ((e: Event) => void) | null = null;
  constructor(readonly url: string) {
    super();
    LabSocket.all.push(this);
    queueMicrotask(() => this.fire(new Event('open')));
  }
  private fire(event: Event) {
    (this as unknown as Record<string, ((e: Event) => void) | null>)[`on${event.type}`]?.(event);
    this.dispatchEvent(event);
  }
  send(data: unknown) {
    this.sent.push(data);
  }
  say(message: unknown) {
    this.fire(new MessageEvent('message', { data: JSON.stringify(message) }));
  }
  close() {
    this.readyState = 3;
  }
}

// Node's own localStorage shadows happy-dom's and does nothing without a file.
function memoryStorage(): Storage {
  const items = new Map<string, string>();
  return {
    get length() {
      return items.size;
    },
    key: (i) => [...items.keys()][i] ?? null,
    getItem: (k) => items.get(k) ?? null,
    setItem: (k, v) => void items.set(k, String(v)),
    removeItem: (k) => void items.delete(k),
    clear: () => items.clear(),
  };
}
for (const name of ['localStorage', 'sessionStorage'])
  Object.defineProperty(globalThis, name, { value: memoryStorage(), configurable: true });

// happy-dom has no canvas: drawing goes nowhere.
const pen: unknown = new Proxy(() => {}, {
  get: (_, name) =>
    name === 'measureText' ? () => ({ width: 10 }) : name === Symbol.toPrimitive ? () => 0 : pen,
  set: () => true,
  apply: () => pen,
});
if (typeof HTMLCanvasElement !== 'undefined')
  HTMLCanvasElement.prototype.getContext = (() => pen) as never;

// Uploads go through XMLHttpRequest. Asset requests, such as an animation's,
// stay unanswered: nothing listens on a port during a unit test.
class LabUpload {
  status = 0;
  statusText = '';
  responseText = '';
  upload: { onprogress?: (e: unknown) => void } = {};
  onload?: () => void;
  onerror?: () => void;
  onabort?: () => void;
  private method = '';
  private url = '';
  private headers: Record<string, string> = {};
  open(method: string, url: string) {
    this.method = method;
    this.url = url;
  }
  setRequestHeader(name: string, value: string) {
    this.headers[name] = value;
  }
  addEventListener() {}
  abort() {
    this.onabort?.();
  }
  async send(body: BodyInit) {
    if (!this.url.startsWith('/api/')) return;
    this.upload.onprogress?.({ lengthComputable: true, loaded: 1, total: 2 });
    const res = await play(this.url, { method: this.method, headers: this.headers, body });
    this.status = res.status;
    this.responseText = await res.text();
    this.onload?.();
  }
}

// Loading the whole dashboard takes seconds on a busy machine: not on the first test's time.
const { default: Root } = await import('../apps/dashboard/src/App.vue');
const { router } = await import('../apps/dashboard/src/router');

let app: App | undefined;
let client: { clear(): void } | undefined;

function start(more: Answers) {
  answers = { ...everyday, ...more };
  requests.length = 0;
  LabSocket.all = [];
  vi.stubGlobal('fetch', vi.fn(play));
  vi.stubGlobal('WebSocket', LabSocket);
  vi.stubGlobal('XMLHttpRequest', LabUpload);
  // happy-dom lays nothing out: these exist in every browser we support.
  Element.prototype.scrollIntoView ??= () => {};
  HTMLElement.prototype.showPopover ??= () => {};
  HTMLElement.prototype.hidePopover ??= () => {};
  document.body.innerHTML = '<div id="app"></div>';
}

async function mount(root: Component, props: Record<string, unknown>, path: string) {
  const { createDashboardQueryClient } = await import('../apps/dashboard/src/api/query-client');
  const { workspaceId } = await import('../apps/dashboard/src/api/session');
  const { finishVerification } = await import('../apps/dashboard/src/api/auth-loss');
  finishVerification(null);
  const { useWorkspaceTabs } = await import('../apps/dashboard/src/state/workspace-tabs');
  useWorkspaceTabs().clearAccount();
  workspaceId.value = 'w1';
  const queryClient = createDashboardQueryClient(router);
  queryClient.setDefaultOptions({ queries: { retry: false, staleTime: 0 } });
  client = queryClient;
  await router.push(path);
  app = createApp({ render: () => h(root, props) });
  app.use(router).use(VueQueryPlugin, { queryClient });
  app.mount('#app');
  await settle();
  return { router, queryClient };
}

/** Opens the whole dashboard at a path, as a signed-in member of Test Lab. */
export async function openLab(path: string, more: Answers = {}) {
  start({ ...more });
  const { markReleaseSeen } =
    await import('../apps/dashboard/src/features/workspace/release-highlights');
  markReleaseSeen(me.id);
  return mount(Root, {}, path);
}

/** Mounts one component on its own, for what the pages rarely reach. */
export async function show(
  component: Component,
  props: Record<string, unknown> = {},
  more: Answers = {},
  path = '/signin',
) {
  start(more);
  return mount(component, props, path);
}

export function closeLab() {
  app?.unmount();
  client?.clear();
  app = undefined;
  document.body.innerHTML = '';
  localStorage.clear();
  sessionStorage.clear();
  vi.unstubAllGlobals();
}

/** Lets requests answer and the page redraw. */
export async function settle(turns = 12) {
  for (let i = 0; i < turns; i++) {
    await new Promise((resolve) => setTimeout(resolve, 0));
    await nextTick();
  }
}

const tidy = (text: string | null | undefined) => (text ?? '').replace(/\s+/g, ' ').trim();
/** The name assistive technology would read. */
export function nameOf(el: Element): string {
  const labels = (el as HTMLInputElement).labels;
  return tidy(
    el.getAttribute('aria-label') ||
      (el.getAttribute('aria-labelledby') ?? '')
        .split(' ')
        .map((id) => (id ? document.getElementById(id)?.textContent : ''))
        .join(' ')
        .trim() ||
      (labels?.length ? labels[0]!.textContent : '') ||
      el.textContent ||
      el.getAttribute('placeholder') ||
      el.getAttribute('title'),
  );
}
const matches = (el: Element, name: string | RegExp) =>
  typeof name === 'string' ? nameOf(el) === name : name.test(nameOf(el));

export const page = () => tidy(document.body.textContent);
export const allOf = (selector: string, name: string | RegExp = /^/) =>
  [...document.querySelectorAll<HTMLElement>(selector)].filter((el) => matches(el, name));
export function one<T extends HTMLElement = HTMLElement>(
  selector: string,
  name: string | RegExp = /^/,
): T {
  const found = allOf(selector, name);
  if (!found.length)
    throw new Error(
      `No ${selector} named ${name}. There is: ${allOf(selector).map(nameOf).join(' | ')}\n${page().slice(0, 1500)}`,
    );
  return found[0] as T;
}
const pressable = 'button, a, [role="button"], [role="tab"], [role="option"], summary';
export const button = (name: string | RegExp) => one<HTMLButtonElement>(pressable, name);
export const hasButton = (name: string | RegExp) => allOf(pressable, name).length > 0;
export const field = (name: string | RegExp) =>
  one<HTMLInputElement>('input, textarea, select, [contenteditable]', name);

export async function press(target: string | RegExp | HTMLElement) {
  const el = target instanceof HTMLElement ? target : button(target);
  if ((el as HTMLButtonElement).disabled) throw new Error(`${nameOf(el)} is disabled`);
  el.focus(); // as pressing it does
  el.click();
  await settle();
}
export async function fill(target: string | RegExp | HTMLElement, value: string) {
  const el = (target instanceof HTMLElement ? target : field(target)) as HTMLInputElement;
  el.value = value;
  el.dispatchEvent(new Event('input', { bubbles: true }));
  el.dispatchEvent(new Event('change', { bubbles: true }));
  await settle();
}
export async function key(target: HTMLElement, name: string, more: KeyboardEventInit = {}) {
  const event = new KeyboardEvent('keydown', {
    key: name,
    bubbles: true,
    cancelable: true,
    ...more,
  });
  target.dispatchEvent(event);
  await settle();
  return event;
}
