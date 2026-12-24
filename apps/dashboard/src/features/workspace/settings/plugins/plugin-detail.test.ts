import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { all, createTreeApp, node, textOf } from '../../../../../../../tests/daemon-tree';
import PluginDetailSettings from './PluginDetailSettings.vue';
import { workspaceId } from '../../../../api/session';

const call = vi.fn();
const notify = vi.fn();
vi.mock('../../../../api/client', () => {
  class ApiError extends Error {
    constructor(
      readonly status: number,
      message: string,
      readonly body: Record<string, unknown> = {},
    ) {
      super(message);
    }
  }
  return { api: (...a: unknown[]) => call(...a), ApiError };
});
vi.mock('../../../../state/notice', () => ({ notify: (m: string) => notify(m) }));

type Node = ReturnType<typeof node>;
let role = 'owner';
let google = true;
let state: Record<string, unknown>[] = [];
let servers: Record<string, unknown>[] = [];
let refuse: { status: number; code: string; field?: string } | null = null;
let serverDeletes = false;
let authorize = 'https://vendor.example/authorize?x=1';
async function settle() {
  for (let i = 0; i < 6; i++) {
    await nextTick();
    await new Promise((r) => setTimeout(r, 0));
  }
}
const apps: Array<() => void> = [];
const location = { href: '' };
beforeEach(async () => {
  vi.stubGlobal('document', {
    activeElement: null,
    addEventListener() {},
    removeEventListener() {},
  });
  vi.stubGlobal('window', { location, addEventListener() {}, removeEventListener() {} });
  location.href = '';
  notify.mockReset();
  role = 'owner';
  google = true;
  state = [];
  servers = [];
  refuse = null;
  serverDeletes = false;
  authorize = 'https://vendor.example/authorize?x=1';
  const { ApiError } = await import('../../../../api/client');
  call.mockReset().mockImplementation(async (method: string, path: string) => {
    if (method === 'GET' && path === '/api/workspaces') return [{ id: 'w', role }];
    if (method === 'GET' && path === '/api/plugins')
      return { google_configured: google, plugins: state };
    if (method === 'GET' && path === '/api/mcp-servers') return servers;
    if (method === 'POST' && path.endsWith('/oauth/start') && !refuse)
      return { authorize_url: authorize };
    if (method === 'DELETE' && serverDeletes && !refuse) {
      state = [];
      servers = [];
    }
    if (method !== 'GET' && refuse)
      throw new (ApiError as new (s: number, m: string, b: object) => Error)(
        refuse.status,
        'refused',
        {
          code: refuse.code,
          ...(refuse.field ? { field: refuse.field } : {}),
        },
      );
    return undefined;
  });
});
afterEach(() => {
  apps.splice(0).forEach((unmount) => unmount());
  workspaceId.value = '';
  vi.unstubAllGlobals();
});
async function mount(slug: string, query = '') {
  workspaceId.value = 'w';
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:path(.*)*', component: { render: () => null } }],
  });
  await router.push('/settings/connections/plugins/' + slug + query);
  const root = node('root');
  const app = createTreeApp({ render: () => h(PluginDetailSettings, { slug }) });
  app.use(VueQueryPlugin, { queryClient: client });
  app.use(router);
  app.mount(root);
  apps.push(() => app.unmount());
  await settle();
  return { root, router, client };
}
const button = (root: Node, text: string) =>
  all(root).find((n) => n.tag === 'button' && textOf(n).trim() === text);
const byLabel = (root: Node, label: string) =>
  all(root).find((n) => n.props['aria-label'] === label);
const click = async (n: Node | undefined) => {
  (n!.props.onClick as () => void)();
  await settle();
};
const type = async (n: Node | undefined, value: string) => {
  (n!.props.onInput as (e: unknown) => void)({ target: { value } });
  await settle();
};
const writes = () => call.mock.calls.filter(([m]) => m !== 'GET');
const statusOf = (root: Node) =>
  all(root).find((n) => n.props['data-status'] !== undefined)?.props['data-status'];
const switchOf = (root: Node, name: string) =>
  byLabel(root, `Use ${name} in this workspace's studies`)!;
const confirmDisconnect = async (root: Node) => {
  await click(button(root, 'Disconnect'));
  await click(
    all(root)
      .filter((n) => n.tag === 'button' && textOf(n).trim() === 'Disconnect')
      .pop(),
  );
};
// Holds every later GET of the plugins list and the MCP server list until released.
function holdReads() {
  const held: Array<() => void> = [];
  const inner = call.getMockImplementation()!;
  let fail = false;
  call.mockImplementation(async (method: string, path: string, ...rest: unknown[]) => {
    if (method === 'GET' && (path === '/api/plugins' || path === '/api/mcp-servers')) {
      // The answer is the server's state when the read left, not when it returns.
      const answer = inner(method, path, ...rest);
      await new Promise<void>((resolve) => held.push(resolve));
      if (fail) throw new Error('offline');
      return answer;
    }
    return inner(method, path, ...rest);
  });
  return {
    release: (refuse = false) => {
      fail = refuse;
      held.splice(0).forEach((resolve) => resolve());
    },
  };
}
const connectedNotion = () => {
  state = [
    { slug: 'notion', status: 'connected', revision: 4, auth_kind: 'oauth', connected_by: 'Ada' },
  ];
  servers = [
    { id: 's1', name: 'Notion', plugin_slug: 'notion', policy_enabled: true, policy_revision: 1 },
  ];
};

it('shows Not connected as soon as the disconnect succeeds, before the lists are read again', async () => {
  connectedNotion();
  serverDeletes = true;
  const { root } = await mount('notion');
  expect(statusOf(root)).toBe('connected');
  const reads = holdReads();
  await confirmDisconnect(root);
  expect(statusOf(root)).toBe('not_connected');
  expect(switchOf(root, 'Notion').props.disabled).toBe(true);
  expect(switchOf(root, 'Notion').props['aria-checked']).toBe(false);
  expect(textOf(root)).not.toContain('Ada');
  expect(button(root, 'Disconnect')).toBeUndefined();
  reads.release();
  await settle();
  expect(notify).toHaveBeenCalledWith('Notion disconnected.');
  expect(statusOf(root)).toBe('not_connected');
});

it('keeps Not connected when the reads after the disconnect fail', async () => {
  connectedNotion();
  const { root } = await mount('notion');
  const reads = holdReads();
  await confirmDisconnect(root);
  reads.release(true);
  await settle();
  expect(statusOf(root)).toBe('not_connected');
  expect(switchOf(root, 'Notion').props.disabled).toBe(true);
});

it('does not let a list read started before the disconnect put Connected back', async () => {
  connectedNotion();
  const { root, client } = await mount('notion');
  const reads = holdReads();
  // A read that left before the DELETE and still carries the connected snapshot.
  const stale = client.refetchQueries({ queryKey: ['ws', 'w', 'plugins'] });
  const staleServers = client.refetchQueries({ queryKey: ['ws', 'w', 'mcp-servers'] });
  await settle();
  state = [];
  servers = [];
  await confirmDisconnect(root);
  expect(statusOf(root)).toBe('not_connected');
  reads.release();
  await Promise.all([stale, staleServers]);
  await settle();
  expect(statusOf(root)).toBe('not_connected');
  expect(switchOf(root, 'Notion').props.disabled).toBe(true);
});

it('tells a member only owners and admins can connect a plugin or change its availability', async () => {
  role = 'member';
  const { root } = await mount('notion');
  expect(textOf(root)).toContain(
    'Only workspace owners and admins can connect Notion or change its availability.',
  );
});

it('tells a manager to connect the plugin before its availability can change', async () => {
  const { root } = await mount('notion');
  expect(textOf(root)).not.toContain('Only workspace owners and admins');
  expect(textOf(root)).toContain('Connect Notion to change its availability.');
});

it('shows a manager no availability note once the plugin is connected', async () => {
  connectedNotion();
  const { root } = await mount('notion');
  expect(textOf(root)).not.toContain('Only workspace owners and admins');
  expect(textOf(root)).not.toContain('to change its availability.');
});

it('starts the vendor sign-in and leaves for its authorize URL', async () => {
  const { root } = await mount('notion');
  expect(textOf(root)).toContain('Not connected');
  await click(button(root, 'Connect Notion'));
  expect(call).toHaveBeenCalledWith('POST', '/api/plugins/notion/oauth/start', {}, undefined, {
    workspace: 'w',
  });
  expect(location.href).toBe('https://vendor.example/authorize?x=1');
});
const tenantUrlHint =
  'Enter just the subdomain before .benchling.com, without https:// or .benchling.com.';
const tenantFormatHint = 'Use lowercase letters, numbers and inner hyphens only, like acme-bio.';
const alertText = (root: Node) =>
  all(root)
    .filter((n) => n.props.role === 'alert')
    .map((n) => textOf(n))
    .join('\n');
it('keeps Connect disabled with no error while the Benchling tenant is empty', async () => {
  const { root } = await mount('benchling');
  expect(button(root, 'Connect Benchling')!.props.disabled).toBe(true);
  expect(alertText(root)).toBe('');
});
it('rejects a Benchling tenant typed as a URL or domain, with an inline hint', async () => {
  for (const raw of [
    'https://foo.benchling.com',
    'http://foo.benchling.com/',
    'foo.benchling.com',
  ]) {
    const { root } = await mount('benchling');
    await type(byLabel(root, 'Tenant'), raw);
    expect(button(root, 'Connect Benchling')!.props.disabled, raw).toBe(true);
    expect(alertText(root), raw).toBe(tenantUrlHint);
    await click(button(root, 'Connect Benchling'));
    expect(writes(), raw).toHaveLength(0);
    expect(textOf(root)).not.toContain('Could not reach Benchling');
    apps.splice(0).forEach((unmount) => unmount());
  }
});
it('rejects a Benchling tenant with invalid characters, with an inline hint', async () => {
  for (const raw of ['bad tenant!', '-bad-', 'Acme.Bio']) {
    const { root } = await mount('benchling');
    await type(byLabel(root, 'Tenant'), raw);
    expect(button(root, 'Connect Benchling')!.props.disabled, raw).toBe(true);
    expect(alertText(root), raw).toBe(raw === 'Acme.Bio' ? tenantUrlHint : tenantFormatHint);
    await click(button(root, 'Connect Benchling'));
    expect(writes(), raw).toHaveLength(0);
    apps.splice(0).forEach((unmount) => unmount());
  }
});
it('enables Connect for a valid Benchling tenant and sends it as typed', async () => {
  for (const raw of ['acme', 'my-lab']) {
    const { root } = await mount('benchling');
    call.mockClear();
    await type(byLabel(root, 'Tenant'), raw);
    expect(button(root, 'Connect Benchling')!.props.disabled, raw).toBe(false);
    expect(alertText(root), raw).toBe('');
    await click(button(root, 'Connect Benchling'));
    expect(writes()).toEqual([
      [
        'POST',
        '/api/plugins/benchling/oauth/start',
        { tenant: raw },
        undefined,
        { workspace: 'w' },
      ],
    ]);
    apps.splice(0).forEach((unmount) => unmount());
  }
});
it('clears the tenant hint once the Benchling tenant is corrected', async () => {
  const { root } = await mount('benchling');
  await type(byLabel(root, 'Tenant'), 'https://acme-bio.benchling.com');
  expect(alertText(root)).toBe(tenantUrlHint);
  await type(byLabel(root, 'Tenant'), 'acme-bio');
  expect(alertText(root)).toBe('');
  expect(button(root, 'Connect Benchling')!.props.disabled).toBe(false);
  await type(byLabel(root, 'Tenant'), '');
  expect(alertText(root)).toBe('');
  expect(button(root, 'Connect Benchling')!.props.disabled).toBe(true);
});
it('disables a Google plugin when the server has no Google sign-in app', async () => {
  google = false;
  const { root } = await mount('google-drive');
  expect(button(root, 'Connect Google Drive')!.props.disabled).toBe(true);
  expect(textOf(root)).toContain('This server has no Google sign-in app configured.');
});
it('saves a key without prefilling the saved one, then clears the field', async () => {
  state = [
    { slug: 'wandb', status: 'connected', revision: 2, auth_kind: 'key', saved_fields: ['apiKey'] },
  ];
  const { root } = await mount('wandb');
  const input = byLabel(root, 'API key')!;
  expect(input.props.type).toBe('password');
  expect(input.props.value).toBe('');
  expect(input.props.placeholder).toBe('Saved — enter a new value to replace');
  expect(button(root, 'Save')!.props.disabled).toBe(true);
  await type(input, 'k-123');
  const form = all(root).find((n) => n.tag === 'form')!;
  (form.props.onSubmit as (e: unknown) => void)({ preventDefault() {} });
  await settle();
  expect(call).toHaveBeenCalledWith(
    'PUT',
    '/api/plugins/wandb/credentials',
    { expected_revision: 2, fields: { apiKey: 'k-123' } },
    undefined,
    { workspace: 'w' },
  );
  expect(notify).toHaveBeenCalledWith('Weights & Biases saved.');
  expect(byLabel(root, 'API key')!.props.value).toBe('');
});
it('lets Hugging Face connect without a token', async () => {
  const { root } = await mount('huggingface');
  await click(button(root, 'Connect without a token'));
  expect(call).toHaveBeenCalledWith(
    'PUT',
    '/api/plugins/huggingface/credentials',
    { expected_revision: 0, fields: {} },
    undefined,
    { workspace: 'w' },
  );
  expect(notify).toHaveBeenCalledWith('Hugging Face connected.');
});
it('does not offer a tokenless connect where a key is required', async () => {
  const { root } = await mount('wandb');
  expect(button(root, 'Connect without a token')).toBeUndefined();
});
it('disconnects behind a confirmation', async () => {
  state = [
    { slug: 'notion', status: 'connected', revision: 4, auth_kind: 'oauth', connected_by: 'Ada' },
  ];
  const { root } = await mount('notion');
  expect(textOf(root)).toContain('Ada');
  await click(button(root, 'Disconnect'));
  expect(textOf(root)).toContain('Disconnect Notion?');
  expect(textOf(root)).toContain('the stored credentials are deleted');
  expect(writes()).toHaveLength(0);
  await click(
    all(root)
      .filter((n) => n.tag === 'button' && textOf(n).trim() === 'Disconnect')
      .pop(),
  );
  expect(call).toHaveBeenCalledWith(
    'DELETE',
    '/api/plugins/notion?revision=4',
    undefined,
    undefined,
    { workspace: 'w' },
  );
  expect(notify).toHaveBeenCalledWith('Notion disconnected.');
});
it('asks to reconnect when the vendor stopped accepting the sign-in', async () => {
  state = [{ slug: 'linear', status: 'needs_reconnect', revision: 1, auth_kind: 'oauth' }];
  const { root } = await mount('linear');
  expect(textOf(root)).toContain('Reconnect needed');
  expect(textOf(root)).toContain('Reconnect to resume.');
  expect(button(root, 'Reconnect')).toBeDefined();
});
it('turns availability on for the connected server with its policy revision', async () => {
  state = [{ slug: 'notion', status: 'connected', revision: 4, auth_kind: 'oauth' }];
  servers = [
    { id: 's1', name: 'Notion', plugin_slug: 'notion', policy_enabled: false, policy_revision: 7 },
  ];
  const { root } = await mount('notion');
  const toggle = byLabel(root, "Use Notion in this workspace's studies")!;
  expect(toggle.props.role).toBe('switch');
  expect(toggle.props['aria-checked']).toBe(false);
  await click(toggle);
  expect(call).toHaveBeenCalledWith(
    'PUT',
    '/api/availability/mcp/s1',
    { revision: 7, enabled: true },
    undefined,
    expect.anything(),
  );
});
it('keeps availability off until the plugin is connected', async () => {
  const { root } = await mount('notion');
  expect(byLabel(root, "Use Notion in this workspace's studies")!.props.disabled).toBe(true);
});
it('is read-only for a member', async () => {
  role = 'member';
  state = [{ slug: 'notion', status: 'connected', revision: 4, auth_kind: 'oauth' }];
  servers = [
    { id: 's1', name: 'Notion', plugin_slug: 'notion', policy_enabled: true, policy_revision: 1 },
  ];
  const { root } = await mount('notion');
  expect(button(root, 'Disconnect')).toBeUndefined();
  expect(button(root, 'Reconnect')).toBeUndefined();
  expect(byLabel(root, "Use Notion in this workspace's studies")!.props.disabled).toBe(true);
  const keyed = await mount('wandb');
  expect(byLabel(keyed.root, 'API key')).toBeUndefined();
});
it('shows Overleaf as a guide with no connect action and no availability box', async () => {
  const { root } = await mount('overleaf');
  expect(textOf(root)).toContain('Set up in your own agent CLI');
  expect(textOf(root)).toContain('Not connected');
  expect(textOf(root)).not.toContain('Workspace availability');
  expect(all(root).some((n) => n.tag === 'button' && /^Connect/.test(textOf(n)))).toBe(false);
});
it('shows at most three capabilities, the activity note and the policy links', async () => {
  const { root } = await mount('notion');
  const items = all(all(root).find((n) => n.props.class === 'setting-box access')!).filter(
    (n) => n.tag === 'li',
  );
  expect(items.length).toBeLessThanOrEqual(3);
  expect(textOf(root)).toContain("Every call is recorded in the study's Activity.");
  expect(
    all(root).filter((n) => n.tag === 'a' && String(n.props.href).startsWith('https://')).length,
  ).toBeGreaterThanOrEqual(3);
});
it('announces a finished sign-in once and drops the parameter', async () => {
  const { router } = await mount('notion', '?connected=1');
  expect(notify).toHaveBeenCalledWith('Notion connected.');
  expect(router.currentRoute.value.query.connected).toBeUndefined();
});
it('explains a failed sign-in from the address', async () => {
  const { root } = await mount('notion', '?error=token_exchange_failed');
  expect(textOf(root)).toContain('Notion did not complete the sign-in. Try again.');
});
it('explains a refused request from its code', async () => {
  const { root } = await mount('notion');
  refuse = { status: 422, code: 'registration_unsupported' };
  await click(button(root, 'Connect Notion'));
  expect(textOf(root)).toContain("Notion's sign-in does not support Lykeion yet.");
  expect(location.href).toBe('');
});
it('says the provider rejected client registration when sign-in start fails with registration_failed', async () => {
  const { root } = await mount('notion');
  refuse = { status: 502, code: 'registration_failed' };
  await click(button(root, 'Connect Notion'));
  expect(textOf(root)).toContain('Notion did not accept Lykeion as a client.');
  expect(textOf(root)).not.toContain('Could not reach');
  expect(location.href).toBe('');
});
it('says when the slug is not a plugin', async () => {
  const { root } = await mount('nope');
  expect(textOf(root)).toContain('Plugin not found.');
});
it('reconnects Benchling with the saved tenant, or a changed one', async () => {
  state = [
    {
      slug: 'benchling',
      status: 'needs_reconnect',
      revision: 3,
      auth_kind: 'oauth',
      tenant: 'acme',
    },
  ];
  const { root } = await mount('benchling');
  expect(byLabel(root, 'Tenant')!.props.value).toBe('acme');
  await click(button(root, 'Reconnect'));
  expect(call).toHaveBeenCalledWith(
    'POST',
    '/api/plugins/benchling/oauth/start',
    { tenant: 'acme' },
    undefined,
    { workspace: 'w' },
  );
  // A successful start leaves the page, so the changed tenant is tried on a fresh mount.
  call.mockClear();
  const again = await mount('benchling');
  await type(byLabel(again.root, 'Tenant'), 'acme-two');
  await click(button(again.root, 'Reconnect'));
  expect(call).toHaveBeenCalledWith(
    'POST',
    '/api/plugins/benchling/oauth/start',
    { tenant: 'acme-two' },
    undefined,
    { workspace: 'w' },
  );
});
it('shows a member the saved Benchling tenant as text', async () => {
  role = 'member';
  state = [
    { slug: 'benchling', status: 'connected', revision: 3, auth_kind: 'oauth', tenant: 'acme' },
  ];
  const { root } = await mount('benchling');
  expect(byLabel(root, 'Tenant')).toBeUndefined();
  expect(textOf(root)).toContain('acme.benchling.com');
});
it('explains a missing required field', async () => {
  state = [{ slug: 'wandb', status: 'connected', revision: 2, auth_kind: 'key', saved_fields: [] }];
  const { root } = await mount('wandb');
  refuse = { status: 422, code: 'missing_field' };
  await type(byLabel(root, 'API key'), 'k');
  const form = all(root).find((n) => n.tag === 'form')!;
  (form.props.onSubmit as (e: unknown) => void)({ preventDefault() {} });
  await settle();
  expect(textOf(root)).toContain('Enter a value for each required field.');
  expect(notify).not.toHaveBeenCalled();
});
it.each(['javascript:alert(1)', 'http://example.com/auth', 'not a url'])(
  'refuses to leave for a non-https authorize URL: %s',
  async (url) => {
    authorize = url;
    const { root } = await mount('notion');
    await click(button(root, 'Connect Notion'));
    expect(location.href).toBe('');
    expect(textOf(root)).toContain('Could not reach Notion. Try again.');
    expect(button(root, 'Connect Notion')!.props.disabled).toBe(false);
  },
);

it('prompts to connect remaining unconnected Google apps after ?connected=1 on a Google plugin', async () => {
  state = [{ slug: 'google-drive', status: 'connected', revision: 1, auth_kind: 'oauth' }];
  const { root } = await mount('google-drive', '?connected=1');
  expect(textOf(root)).toContain('Connect other Google apps:');
  const links = all(root)
    .filter(
      (n) =>
        n.tag === 'a' && String(n.props.href ?? '').startsWith('/settings/connections/plugins/'),
    )
    .map((n) => ({ href: n.props.href, text: textOf(n).trim() }));
  expect(links).toEqual([
    { href: '/settings/connections/plugins/google-docs', text: 'Connect Google Docs' },
    { href: '/settings/connections/plugins/google-calendar', text: 'Connect Google Calendar' },
  ]);
});
it('omits already-connected Google apps and hides the prompt for non-Google plugins', async () => {
  state = [
    { slug: 'google-drive', status: 'connected', revision: 1, auth_kind: 'oauth' },
    { slug: 'google-docs', status: 'connected', revision: 1, auth_kind: 'oauth' },
    { slug: 'google-calendar', status: 'connected', revision: 1, auth_kind: 'oauth' },
  ];
  const { root } = await mount('google-drive', '?connected=1');
  expect(textOf(root)).not.toContain('Connect other Google apps:');

  const { root: notionRoot } = await mount('notion', '?connected=1');
  expect(textOf(notionRoot)).not.toContain('Connect other Google apps:');
});
const submit = async (root: Node) => {
  const form = all(root).find((n) => n.tag === 'form')!;
  (form.props.onSubmit as (e: unknown) => void)({ preventDefault() {} });
  await settle();
};
const alerts = (root: Node) =>
  all(root)
    .filter((n) => n.props.role === 'alert')
    .map((n) => textOf(n).trim());

it.each([
  ['zotero', ['Zotero API key', 'Library ID']],
  ['mendeley', ['Client ID', 'Client secret', 'Refresh token']],
])('keeps Save disabled on %s until every required field is filled', async (slug, labels) => {
  const { root } = await mount(slug);
  expect(button(root, 'Save')!.props.disabled).toBe(true);
  for (const label of labels.slice(0, -1)) {
    await type(byLabel(root, label), 'v-' + label.length);
    expect(button(root, 'Save')!.props.disabled).toBe(true);
  }
  // Whitespace is not a value.
  await type(byLabel(root, labels[labels.length - 1]), '   ');
  expect(button(root, 'Save')!.props.disabled).toBe(true);
  await type(byLabel(root, labels[labels.length - 1]), 'last');
  expect(button(root, 'Save')!.props.disabled).toBe(false);
  // Emptying a required field again disables Save.
  await type(byLabel(root, labels[0]), '');
  expect(button(root, 'Save')!.props.disabled).toBe(true);
});

it('still lets a connected plugin replace one saved field at a time', async () => {
  state = [
    {
      slug: 'mendeley',
      status: 'connected',
      revision: 3,
      auth_kind: 'local',
      saved_fields: ['clientId', 'clientSecret', 'refreshToken'],
    },
  ];
  const { root } = await mount('mendeley');
  expect(button(root, 'Save')!.props.disabled).toBe(true);
  await type(byLabel(root, 'Client secret'), 'new-secret');
  expect(button(root, 'Save')!.props.disabled).toBe(false);
  await submit(root);
  expect(writes()).toEqual([
    [
      'PUT',
      '/api/plugins/mendeley/credentials',
      { expected_revision: 3, fields: { clientSecret: 'new-secret' } },
      undefined,
      { workspace: 'w' },
    ],
  ]);
});

it('names the missing field beside Save when the server refuses with missing_field', async () => {
  const { root } = await mount('zotero');
  refuse = { status: 400, code: 'missing_field', field: 'apiKey' };
  await type(byLabel(root, 'Zotero API key'), 'k');
  await type(byLabel(root, 'Library ID'), '1');
  await submit(root);
  expect(alerts(root)).toEqual(['Enter a value for Zotero API key.']);
  // The alert sits inside the credentials form, next to Save, not at the top of the page.
  const form = all(root).find((n) => n.tag === 'form')!;
  expect(all(form).some((n) => n.props.role === 'alert')).toBe(true);
  expect(notify).not.toHaveBeenCalled();
  expect(byLabel(root, 'Zotero API key')!.props.value).toBe('k');
});

it.each([undefined, 'somethingElse'])(
  'asks for every required field beside Save when missing_field names no known field: %s',
  async (field) => {
    const { root } = await mount('mendeley');
    refuse = { status: 400, code: 'missing_field', field };
    await type(byLabel(root, 'Client ID'), 'id');
    await type(byLabel(root, 'Client secret'), 'secret');
    await type(byLabel(root, 'Refresh token'), 'refresh');
    await submit(root);
    expect(alerts(root)).toEqual(['Enter a value for each required field.']);
    expect(notify).not.toHaveBeenCalled();
  },
);

it('shows another refused save beside Save', async () => {
  state = [
    { slug: 'wandb', status: 'connected', revision: 2, auth_kind: 'key', saved_fields: ['apiKey'] },
  ];
  const { root } = await mount('wandb');
  refuse = { status: 409, code: 'stale_revision' };
  await type(byLabel(root, 'API key'), 'k');
  await submit(root);
  expect(alerts(root)).toEqual(['This plugin changed. Reload and try again.']);
});
