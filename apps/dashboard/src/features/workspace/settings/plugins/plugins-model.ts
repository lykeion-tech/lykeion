import { apps } from '@lykeion/plugins/generated/apps';
import { catalog } from '@lykeion/plugins/generated/catalog';
import type { App, AppCategory } from '@lykeion/plugins/types';
import type { PluginState, PluginStatus } from '../../../../api/plugins';

export const categoryLabels: Partial<Record<AppCategory, string>> = {
  'writing-references': 'Writing & References',
  'lab-data': 'Lab & Data',
  storage: 'Storage',
  productivity: 'Productivity',
};
export const categoryOrder: AppCategory[] = [
  'writing-references',
  'lab-data',
  'storage',
  'productivity',
];

// Slack and GitHub live under Communication and Code, so Plugins lists the other 13 apps.
const bySlug = new Map(apps.map((a) => [a.slug, a]));
export const pluginApps: readonly App[] = catalog.order
  .map((slug) => bySlug.get(slug))
  .filter((a): a is App => !!a && a.connection.kind !== 'native');
export const findPluginApp = (slug: string) => pluginApps.find((a) => a.slug === slug);
const nativeTabs: Record<string, string> = { slack: 'communication', github: 'code' };

// Where /settings/connections/plugins/<slug> goes when the slug is not a plugin: true keeps the route.
export function pluginRedirect(slug: string | undefined) {
  if (slug && findPluginApp(slug)) return true;
  const tab = (slug && nativeTabs[slug]) || 'plugins';
  return { path: '/settings', query: { tab } };
}
export const pluginPath = (slug: string) =>
  `/settings/connections/plugins/${encodeURIComponent(slug)}`;
export const pluginsPath = '/settings/plugins';

export const isManager = (role: string | undefined) => role === 'owner' || role === 'admin';

export const isGoogleApp = (app: App) =>
  app.connection.kind === 'oauth' && app.connection.client === 'google';
export const isGoogleUnconfigured = (app: App, googleConfigured: boolean | undefined) =>
  isGoogleApp(app) && googleConfigured === false;
export function otherUnconnectedGoogleApps(
  currentSlug: string,
  states: ReadonlyMap<string, PluginState>,
): readonly App[] {
  return pluginApps.filter(
    (a) =>
      isGoogleApp(a) &&
      a.slug !== currentSlug &&
      statusOf(a, states.get(a.slug)) === 'not_connected',
  );
}

// An app the server has not connected, and every cli-guided app, is "not connected".
export function statusOf(app: App, state: PluginState | undefined): PluginStatus {
  if (app.connection.kind === 'cli-guided') return 'not_connected';
  return state?.status ?? 'not_connected';
}
export const statusText = (status: PluginStatus) =>
  status === 'connected'
    ? 'Connected'
    : status === 'needs_reconnect'
      ? 'Reconnect needed'
      : 'Not connected';

// The one plain button of a list row.
export function actionLabel(app: App, status: PluginStatus, manager: boolean) {
  if (!manager) return 'View';
  if (app.connection.kind === 'cli-guided') return 'Set up';
  return status === 'not_connected' ? 'Connect' : 'Manage';
}

export function filterApps(list: readonly App[], q: string, category: string) {
  const needle = q.trim().toLowerCase();
  return list.filter(
    (a) =>
      (!category || a.category === category) &&
      (!needle || `${a.name} ${a.tagline} ${a.creator.name}`.toLowerCase().includes(needle)),
  );
}

// Same RFC 1123 label rule as tenantPattern in server/internal/plugins/plugins.go.
export const validTenant = (t: string) => /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(t);
// The inline hint for a tenant typed as something other than that label: '' when the input is
// empty or valid, so an untouched field and a good tenant show no error.
export function tenantHint(raw: string): string {
  if (raw === '' || validTenant(raw)) return '';
  if (/[:/.]|benchling\.com/i.test(raw))
    return 'Enter just the subdomain before .benchling.com, without https:// or .benchling.com.';
  return 'Use lowercase letters, numbers and inner hyphens only, like acme-bio.';
}

export function authText(app: App) {
  switch (app.connection.kind) {
    case 'oauth':
      return 'OAuth 2.1 with PKCE';
    case 'key':
      return 'API key in a request header';
    case 'local':
      return 'Secrets passed as environment variables';
    default:
      return 'Set up in your own agent CLI';
  }
}
export function runsText(app: App) {
  return app.connection.kind === 'local'
    ? 'On the connected machine that claims each run'
    : "On Lykeion's server, one session per run";
}
export function serverText(app: App) {
  const c = app.connection;
  if (c.kind === 'local') return { label: 'Command', value: [c.command, ...c.args].join(' ') };
  if (c.kind === 'oauth' || c.kind === 'key' || c.kind === 'cli-guided')
    return { label: 'Server URL', value: c.url };
  return null;
}
export const storageNote = (app: App) =>
  app.connection.kind === 'local'
    ? 'Secrets are encrypted at rest with AES-256-GCM and passed only to the sandboxed process on the connected machine.'
    : 'Tokens are encrypted at rest with AES-256-GCM and injected by the server broker — agents never see your credentials.';

// A refused save names the missing field by its id when the server sent one.
export function missingFieldText(fields: readonly { id: string; label: string }[], field: unknown) {
  const label = typeof field === 'string' ? fields.find((f) => f.id === field)?.label : undefined;
  return label ? 'Enter a value for ' + label + '.' : 'Enter a value for each required field.';
}

// The message for a refused request or a failed sign-in: the server's code, then its status.
export function messageFor(app: App, code: string, status = 0) {
  switch (code) {
    case 'invalid_tenant':
      return 'Enter the part before .benchling.com, using lowercase letters, numbers and hyphens.';
    case 'google_not_configured':
      return 'This server has no Google sign-in app configured.';
    case 'unsupported_authorization_server':
    case 'registration_unsupported':
      return `${app.name}'s sign-in does not support Lykeion yet.`;
    case 'invalid_state':
      return 'The sign-in expired or was started by someone else. Try again.';
    case 'denied':
      return 'Access was not granted.';
    case 'registration_failed':
      return `${app.name} did not accept Lykeion as a client.`;
    case 'token_exchange_failed':
      return `${app.name} did not complete the sign-in. Try again.`;
    case 'name_conflict':
      return `A custom connector named “${app.slug}” already exists. Rename or remove it under Connectors first.`;
    case 'forbidden':
      return 'Only workspace owners and admins can change plugins.';
    case 'stale_revision':
      return 'This plugin changed. Reload and try again.';
    case 'save_failed':
      return `Signed in to ${app.name}, but Lykeion could not save the connection. Try again.`;
    case 'secret_missing':
      return 'Plugins are unavailable because this server has no LYK_SECRET_KEY set.';
    case 'missing_field':
      return 'Enter a value for each required field.';
    default:
      return status === 403
        ? 'Only workspace owners and admins can change plugins.'
        : `Could not reach ${app.name}. Try again.`;
  }
}
