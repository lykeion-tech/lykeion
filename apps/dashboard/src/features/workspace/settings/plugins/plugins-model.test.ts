import { expect, it } from 'vitest';
import {
  actionLabel,
  filterApps,
  findPluginApp,
  isGoogleApp,
  isGoogleUnconfigured,
  otherUnconnectedGoogleApps,
  messageFor,
  missingFieldText,
  tenantHint,
  pluginApps,
  pluginRedirect,
  statusOf,
  statusText,
  validTenant,
} from './plugins-model';

const app = (slug: string) => findPluginApp(slug)!;

it('lists the 13 research apps in catalog order without Slack or GitHub', () => {
  expect(pluginApps.map((a) => a.slug)).toEqual([
    'notion',
    'google-drive',
    'wandb',
    'google-docs',
    'google-calendar',
    'dropbox',
    'linear',
    'huggingface',
    'benchling',
    'obsidian',
    'zotero',
    'overleaf',
    'mendeley',
  ]);
});
it('shows a cli-guided app as not connected whatever the server says', () => {
  expect(statusOf(app('overleaf'), { slug: 'overleaf', status: 'connected' })).toBe(
    'not_connected',
  );
  expect(statusOf(app('notion'), undefined)).toBe('not_connected');
  expect(statusText(statusOf(app('notion'), { slug: 'notion', status: 'needs_reconnect' }))).toBe(
    'Reconnect needed',
  );
});
it('labels the button by role, kind and status', () => {
  expect(actionLabel(app('notion'), 'not_connected', true)).toBe('Connect');
  expect(actionLabel(app('notion'), 'connected', true)).toBe('Manage');
  expect(actionLabel(app('notion'), 'needs_reconnect', true)).toBe('Manage');
  expect(actionLabel(app('overleaf'), 'not_connected', true)).toBe('Set up');
  expect(actionLabel(app('notion'), 'connected', false)).toBe('View');
  expect(actionLabel(app('overleaf'), 'not_connected', false)).toBe('View');
});
it('filters by name, tagline and creator, and by category', () => {
  expect(filterApps(pluginApps, 'notion', '').map((a) => a.slug)).toEqual(['notion']);
  expect(filterApps(pluginApps, '', 'storage').length).toBeGreaterThan(0);
  expect(filterApps(pluginApps, 'zzzz', '')).toEqual([]);
  expect(filterApps(pluginApps, '  NOTION ', 'productivity').map((a) => a.slug)).toEqual([
    'notion',
  ]);
});
it('accepts tenant names the server accepts', () => {
  for (const ok of ['acme-bio', 'a', '0x', 'a'.repeat(63)]) expect(validTenant(ok)).toBe(true);
  for (const bad of ['Acme', 'a.b', 'a/b', '', '-', '-acme', 'acme-', 'a'.repeat(64)])
    expect(validTenant(bad)).toBe(false);
});
const urlHint =
  'Enter just the subdomain before .benchling.com, without https:// or .benchling.com.';
const formatHint = 'Use lowercase letters, numbers and inner hyphens only, like acme-bio.';
it('explains a Benchling tenant that is not just the label', () => {
  for (const raw of [
    'https://foo.benchling.com',
    'http://foo.benchling.com/',
    'foo.benchling.com',
    'foo/',
  ])
    expect(tenantHint(raw)).toBe(urlHint);
  for (const raw of ['bad tenant!', '-bad-', 'acme-', 'Acme', 'a_b', 'a'.repeat(64)])
    expect(tenantHint(raw), raw).not.toBe('');
  for (const raw of ['bad tenant!', '-bad-', 'Acme', ' acme-bio '])
    expect(tenantHint(raw)).toBe(formatHint);
});
it('shows no tenant hint for an empty or valid tenant', () => {
  for (const raw of ['', 'acme', 'my-lab', 'acme-bio']) expect(tenantHint(raw)).toBe('');
});
it('sends unknown and native slugs elsewhere', () => {
  expect(pluginRedirect('notion')).toBe(true);
  expect(pluginRedirect('slack')).toEqual({ path: '/settings', query: { tab: 'communication' } });
  expect(pluginRedirect('github')).toEqual({ path: '/settings', query: { tab: 'code' } });
  expect(pluginRedirect('nope')).toEqual({ path: '/settings', query: { tab: 'plugins' } });
});
it('maps every server code to a message', () => {
  const notion = app('notion');
  expect(messageFor(notion, 'registration_failed', 502)).toBe(
    'Notion did not accept Lykeion as a client.',
  );
  expect(messageFor(notion, 'registration_failed', 502)).not.toContain('Could not reach');
  expect(messageFor(notion, 'token_exchange_failed')).toBe(
    'Notion did not complete the sign-in. Try again.',
  );
  expect(messageFor(notion, 'registration_unsupported')).toBe(
    "Notion's sign-in does not support Lykeion yet.",
  );
  expect(messageFor(notion, 'name_conflict')).toContain('named “notion”');
  expect(messageFor(notion, '', 403)).toBe('Only workspace owners and admins can change plugins.');
  expect(messageFor(notion, 'stale_revision')).toBe('This plugin changed. Reload and try again.');
  expect(messageFor(notion, 'save_failed')).toBe(
    'Signed in to Notion, but Lykeion could not save the connection. Try again.',
  );
  expect(messageFor(notion, 'secret_missing', 503)).toBe(
    'Plugins are unavailable because this server has no LYK_SECRET_KEY set.',
  );
});

it('identifies Google apps and remaining unconnected Google apps', () => {
  expect(isGoogleApp(app('google-drive'))).toBe(true);
  expect(isGoogleApp(app('google-docs'))).toBe(true);
  expect(isGoogleApp(app('google-calendar'))).toBe(true);
  expect(isGoogleApp(app('notion'))).toBe(false);
  expect(isGoogleUnconfigured(app('google-docs'), false)).toBe(true);
  expect(isGoogleUnconfigured(app('google-docs'), true)).toBe(false);
  expect(isGoogleUnconfigured(app('notion'), false)).toBe(false);
  const none = new Map();
  expect(otherUnconnectedGoogleApps('google-drive', none).map((a) => a.slug)).toEqual([
    'google-docs',
    'google-calendar',
  ]);
  const oneConnected = new Map([
    ['google-docs', { slug: 'google-docs', status: 'connected' as const }],
  ]);
  expect(otherUnconnectedGoogleApps('google-drive', oneConnected).map((a) => a.slug)).toEqual([
    'google-calendar',
  ]);
});

it('names the missing credential field when the server says which one', () => {
  const zotero = app('zotero');
  const fields =
    zotero.connection.kind === 'local'
      ? zotero.connection.secretFields.map((f) => ({ id: f.id, label: f.label }))
      : [];
  expect(missingFieldText(fields, 'libraryId')).toBe('Enter a value for Library ID.');
  expect(missingFieldText(fields, undefined)).toBe('Enter a value for each required field.');
  expect(missingFieldText(fields, 'nope')).toBe('Enter a value for each required field.');
});
