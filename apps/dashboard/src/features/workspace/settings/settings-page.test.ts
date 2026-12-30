// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import {
  allOf,
  answer,
  button,
  closeLab,
  field,
  fill,
  hasButton,
  key,
  me,
  nameOf,
  one,
  openLab,
  page,
  press,
  project,
  refuse,
  sent,
  settle,
  workspace,
} from '../../../../../../tests/lab';

afterEach(closeLab);

it('saves the name and career stage of the person signed in', async () => {
  await openLab('/settings/profile', { 'PATCH /api/me': undefined });
  expect(page()).toContain('ada@lab.test');
  answer({ 'GET /api/me': { ...me, name: 'Ada L.' } });
  await fill('Name', 'Ada L.');
  field('Name').dispatchEvent(new Event('blur'));
  await settle();
  expect(sent('PATCH', '/api/me')[0]!.body).toEqual({ name: 'Ada L.' });
  expect(field('Name').value).toBe('Ada L.');
});

it('refuses an avatar that is too large or of another type', async () => {
  await openLab('/settings/profile', { 'PATCH /api/me': undefined });
  const input = one<HTMLInputElement>('input[type="file"]');
  const pick = async (file: File) => {
    Object.defineProperty(input, 'files', { value: [file], configurable: true });
    input.dispatchEvent(new Event('change'));
    await settle(20);
  };
  await pick(new File(['x'], 'a.gif', { type: 'image/gif' }));
  expect(page()).toContain('Choose a PNG or JPEG of at most 512 KB.');
  await pick(new File([new Uint8Array(513 * 1024)], 'a.png', { type: 'image/png' }));
  expect(sent('PATCH', '/api/me')).toHaveLength(0);
  await pick(new File(['x'], 'a.png', { type: 'image/png' }));
  expect(sent('PATCH', '/api/me')[0]!.body.avatar_url).toMatch(/^data:image\/png;base64,/);
});

it('shows a new token once, copies it, and revokes tokens', async () => {
  const token = {
    id: 'k1',
    prefix: 'lyk_ab',
    name: 'Laptop',
    expires_at: '2027-03-01T00:00:00Z',
    revoked_at: null,
    created_at: me.created_at,
  };
  await openLab('/settings/tokens', {
    'POST /api/tokens': { ...token, token: 'lyk_secret' },
    'DELETE /api/tokens/k1': undefined,
  });
  expect(page()).toContain('No tokens yet.');
  answer({ 'GET /api/tokens': [token] });
  await fill('Token name', '  Laptop ');
  await press(one('.token-creation-form button', 'Save key'));
  expect(sent('POST', '/api/tokens')[0]!.body).toEqual({ name: 'Laptop' });
  expect(page()).toContain('lyk_secret');
  const copied = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue();
  await press(/^Copy/);
  expect(copied).toHaveBeenCalledWith('lyk_secret');
  answer({ 'GET /api/tokens': [] });
  await press(one('table button', /Revoke/));
  expect(sent('DELETE', '/api/tokens/k1')).toHaveLength(1);
  expect(page()).not.toContain('lyk_secret');
});

it('saves and removes a TypeSafe key without ever showing it again', async () => {
  await openLab('/settings/tokens', {
    'PUT /api/me/typesafe-key': undefined,
    'DELETE /api/me/typesafe-key': undefined,
  });
  await fill('TypeSafe key', ' ts-secret ');
  answer({ 'GET /api/me': { ...me, typesafe_key_set: true } });
  await press(one('.tokens-section button, form button, .setting-row button', 'Save key'));
  expect(sent('PUT', '/api/me/typesafe-key')[0]!.body).toEqual({ key: 'ts-secret' });
  expect(page()).toContain('Key saved');
  expect(document.body.innerHTML).not.toContain('ts-secret');
  await press(/^Remove/);
  expect(sent('DELETE', '/api/me/typesafe-key')).toHaveLength(1);
});

it('saves, replaces and removes an OpenRouter key without ever showing it again', async () => {
  await openLab('/settings/tokens', {
    'PUT /api/me/openrouter-key': undefined,
    'DELETE /api/me/openrouter-key': undefined,
  });
  await fill('OpenRouter key', ' sk-or-secret ');
  answer({ 'GET /api/me': { ...me, openrouter_key_set: true } });
  await press(one('form:has([aria-label="OpenRouter key"]) button', 'Save key'));
  expect(sent('PUT', '/api/me/openrouter-key')[0]!.body).toEqual({ key: 'sk-or-secret' });
  expect(sent('PUT', '/api/me/typesafe-key')).toHaveLength(0);
  expect(document.body.innerHTML).not.toContain('sk-or-secret');
  await press('Replace the OpenRouter key');
  await fill('OpenRouter key', 'sk-or-other');
  await press('Cancel');
  expect(page()).toContain('Key saved');
  await press('Remove the OpenRouter key');
  expect(sent('DELETE', '/api/me/openrouter-key')).toHaveLength(1);
});

it('offers no OpenRouter key on a server that keeps none', async () => {
  await openLab('/settings/tokens', { 'GET /api/me': { ...me, openrouter_key_set: undefined } });
  expect(page()).toContain('TypeSafe key');
  expect(allOf('input').map(nameOf)).not.toContain('OpenRouter key');
});

it('saves workspace details and checks the card prefix before sending it', async () => {
  await openLab('/settings/general', { 'PATCH /api/workspaces/w1': undefined });
  await fill('Workspace name', ' Sleep Lab ');
  await fill('Research context', 'Sleep');
  await press(one('button.save-button'));
  expect(sent('PATCH', '/api/workspaces/w1')[0]!.body).toEqual({
    name: 'Sleep Lab',
    description: '',
    research_context: 'Sleep',
  });
  await press(/^Change prefix/);
  await fill('Card prefix', 'lab-1');
  await press('Save prefix');
  expect(page()).toContain('A card prefix is two to six capital letters');
  await fill('Card prefix', 'SLEEP');
  await press('Save prefix');
  expect(sent('PATCH', '/api/workspaces/w1')[1]!.body).toEqual({ card_prefix: 'SLEEP' });
});

it('asks before leaving or deleting, and says what happens to a paid plan', async () => {
  const ask = vi.fn((_: string) => false);
  await openLab('/settings/general', {
    'GET /api/workspaces/w1/plan': {
      on: true,
      plan: 'group',
      seats: 5,
      members: 2,
      pending: 0,
      read_only_at: null,
      read_only: false,
      jev: { available: false, on: false },
      status: 'active',
      seller: 'apple',
    },
    'DELETE /api/workspaces/w1': undefined,
    'POST /api/workspaces/w1/leave': undefined,
  });
  vi.stubGlobal('confirm', ask);
  await press(/^Delete/);
  expect(ask.mock.calls[0]![0]).toContain('Apple bills this plan and keeps charging');
  await press(/^Leave/);
  expect(ask.mock.calls[1]![0]).toContain('Leave Test Lab?');
  expect(sent('DELETE', '/api/workspaces/w1')).toHaveLength(0);
  expect(sent('POST', '/api/workspaces/w1/leave')).toHaveLength(0);
  ask.mockReturnValue(true);
  answer({
    'GET /api/workspaces': [{ ...workspace, id: 'w2', name: 'Other' }],
    'GET /api/workspaces/w2': { ...workspace, id: 'w2', name: 'Other' },
    'GET /api/workspaces/w2/members': [],
  });
  await press(/^Delete/);
  expect(sent('DELETE', '/api/workspaces/w1')[0]!.query.get('apple')).toBe('keep');
});

it('hides what only owners may do from an ordinary member', async () => {
  await openLab('/settings/general', { 'GET /api/workspaces': [{ ...workspace, role: 'member' }] });
  expect(hasButton(/^Delete/)).toBe(false);
  expect(field('Workspace name').readOnly || field('Workspace name').disabled).toBe(true);
});

it('finds a section by name and opens it', async () => {
  const { router } = await openLab('/settings/profile');
  await fill('Search settings', 'short');
  expect(
    allOf('.settings-rail button')
      .map((b) => b.textContent!.trim())
      .filter(Boolean),
  ).toEqual(['Shortcuts']);
  await press('Shortcuts');
  expect(router.currentRoute.value.query.tab).toBe('shortcuts');
  expect(page()).toContain('Keyboard shortcuts');
  await fill('Search settings', 'zzz');
  expect(page()).toContain('No matching settings.');
});

it('changes the theme and the time zone', async () => {
  await openLab('/settings/preferences', { 'PATCH /api/me': undefined });
  const before = document.documentElement.outerHTML.slice(0, 200);
  const other = allOf('button[aria-pressed="false"], [role="radio"][aria-checked="false"]').find(
    (b) => b.closest('.settings-content, main, section'),
  );
  await press(other!);
  expect(document.documentElement.outerHTML.slice(0, 200)).not.toBe(before);
  await press('Time zone');
  await fill(one('input', /time ?zone/i), 'tokyo');
  const search = one('input', /time ?zone/i);
  await key(search, 'ArrowDown');
  await key(search, 'Enter');
  expect(sent('PATCH', '/api/me')[0]!.body).toEqual({ timezone: 'Asia/Tokyo' });
  expect(document.activeElement).toBe(button('Time zone'));
  await press('Time zone');
  await key(one('input', /time ?zone/i), 'Escape');
  expect(allOf('input', /search time/i)).toHaveLength(0);
});

const coverage = {
  tokens: 'complete',
  cost: 'complete',
  time: 'complete',
  studies: 'complete',
  missing_usage_attempts: 0,
  missing_timing_attempts: 0,
};
const metrics = (over = {}) => ({
  includes_estimates: false,
  input_tokens: 1200,
  ordinary_input_tokens: 1000,
  cache_read_tokens: 200,
  cache_write_tokens: 0,
  output_tokens: 300,
  cost_usd: 1.5,
  cost_reported_usd: 1.5,
  cost_estimated_usd: 0,
  runtime_seconds: 5400,
  studies: 2,
  coverage,
  ...over,
});
const report = {
  timezone: 'Europe/Rome',
  scope: 'all',
  association_basis: 'current',
  range: '30d',
  cadence: 'daily',
  start: '2026-12-01T00:00:00Z',
  end: '2026-12-03T00:00:00Z',
  now: '2026-12-03T00:00:00Z',
  summary: metrics({ includes_estimates: true, cost_estimated_usd: 0.004 }),
  buckets: [
    { ...metrics(), start: '2026-12-01T00:00:00Z', end: '2026-12-02T00:00:00Z' },
    {
      ...metrics({ coverage: { ...coverage, tokens: 'missing', cost: 'partial' } }),
      start: '2026-12-02T00:00:00Z',
      end: '2026-12-03T00:00:00Z',
    },
  ],
  agents: [
    { ...metrics({ cost_usd: 0.5 }), agent_id: 'a1', name: 'Reader', roles: [], harnesses: [] },
    {
      ...metrics({ input_tokens: 9000, cost_usd: 1 }),
      agent_id: null,
      name: '',
      roles: ['scout'],
      harnesses: ['claude'],
    },
    {
      ...metrics({ coverage: { ...coverage, tokens: 'missing' } }),
      agent_id: 'a3',
      name: 'Quiet',
      roles: [],
      harnesses: [],
    },
  ],
  unassigned: { ...metrics(), attempts: 3 },
};
const rows = () =>
  allOf('table[aria-label="Agent usage"] tbody tr').map((r) =>
    r.querySelector('td')!.textContent!.trim(),
  );

it('ranks agents by the chosen measure and never calls missing usage zero', async () => {
  await openLab('/settings/profile', {
    'GET /api/analytics': report,
    'GET /api/researches': [project()],
  });
  expect(one('[data-testid="analytics-summary"]').textContent).toContain('$1.50');
  expect(one('[data-testid="analytics-summary"]').textContent).toContain('$0.004 estimated');
  expect(rows()).toEqual(['Unattributedscout · claude', 'Reader', 'Quiet']);
  expect(allOf('table[aria-label="Agent usage"] tbody tr')[2]!.textContent).toContain(
    'Usage not reported',
  );
  expect(page()).toContain('Missing measurements are not zero.');
  expect(page()).toContain('3 attempts have no recoverable end time');
  await press(one('[aria-label="Chart metric"] button', 'Cost'));
  expect(rows()[0]).toBe('Quiet');
  await press(one('[aria-label="Chart metric"] button', 'Time'));
  expect(one('[data-testid="analytics-summary"]').textContent).toContain('1.5h');
  await press('Weekly');
  await press('7d');
  await fill(one('select', 'Research scope'), 'p1');
  const last = sent('GET', '/api/analytics').at(-1)!.query;
  expect([last.get('cadence'), last.get('range'), last.get('scope')]).toEqual([
    'weekly',
    '7d',
    'p1',
  ]);
});

it('offers to read analytics again after a failure', async () => {
  await openLab('/settings/profile', { 'GET /api/analytics': refuse(500, 'Database is busy') });
  expect(page()).toContain('Could not load analytics. Database is busy');
  answer({
    'GET /api/analytics': { ...report, agents: [], buckets: [], summary: metrics({ studies: 0 }) },
  });
  await press(one('[data-testid="analytics-panel"] button', 'Retry'));
  expect(page()).toContain('No executed study activity in this period.');
  expect(page()).toContain('No agent activity in this period.');
});
