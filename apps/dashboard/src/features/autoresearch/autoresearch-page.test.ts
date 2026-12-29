// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import {
  agent,
  allOf,
  answer,
  button,
  closeLab,
  fill,
  hasButton,
  one,
  openLab,
  page,
  press,
  refuse,
  sent,
  settle,
  team,
} from '../../../../../tests/lab';

afterEach(closeLab);
const at = '2026-12-01T09:00:00Z';
const digest = {
  id: 'ar1',
  owner_id: 'u1',
  title: 'Digest',
  description: 'Read the news.',
  execution_mode: 'run_only',
  title_template: '',
  status: 'active',
  pause_reason: '',
  created_at: at,
  assignee_type: 'agent',
  assignee_id: 'a1',
  scope_from: 'grounding',
  scope_to: 'validation',
};
const daily = {
  id: 'tr1',
  kind: 'schedule',
  cron: '0 9 * * *',
  tz: 'Europe/Rome',
  next_run_at: at,
  provider: 'generic',
  enabled: true,
  signed: false,
  created_at: at,
};
const detail = (over = {}) => ({
  ...digest,
  triggers: [daily],
  collaborators: [],
  subscribers: [],
  ...over,
});
const run = (over = {}) => ({
  id: 'n1',
  workspace_id: 'w1',
  autoresearch_id: 'ar1',
  acting_user_id: 'u1',
  agent_run_id: null,
  payload: {},
  idempotency_key: 'k',
  updated_at: at,
  trigger_id: null,
  source: 'manual',
  planned_at: at,
  status: 'completed',
  reason: '',
  card_id: null,
  report: '',
  created_at: at,
  ...over,
});
const openOne = (more = {}) =>
  openLab('/settings/autoresearch/ar1', {
    'GET /api/autoresearch': [digest],
    'GET /api/autoresearch/ar1': detail(),
    'GET /api/autoresearch/ar1/runs': [],
    ...more,
  });
const made = '/api/autoresearch/with-trigger';
async function assign() {
  await press(one('.autoresearch-form .property-line button'));
  await press(one('[role="menuitem"]', /Reader/));
}

it('starts from a template and creates a schedule', async () => {
  const { router } = await openLab('/settings/autoresearch', {
    [`POST ${made}`]: refuse(400, 'That schedule is too frequent.'),
    'GET /api/autoresearch/ar1': detail(),
    'GET /api/autoresearch/ar1/runs': [],
  });
  await press(/^Literature watch/);
  const create = () => button('Create autoresearch');
  expect(create().disabled).toBe(true);
  await fill('Runbook', 'Read the news.');
  expect(create().disabled).toBe(true);
  await assign();
  expect(create().disabled).toBe(false);
  await press(/^Run only/);
  await fill('Scheduled time', '07:30');
  await fill('Schedule days', 'week');
  await press('Mon');
  expect(page()).toContain('Choose at least one day of the week.');
  expect(create().disabled).toBe(true);
  await press('Fri');
  await press('Tue');
  await press(create());
  expect(sent('POST', made)[0]!.body).toMatchObject({
    title: 'Literature watch',
    description: 'Read the news.',
    execution_mode: 'run_only',
    assignee: { type: 'agent', id: 'a1' },
    trigger: { kind: 'schedule', cron: '30 7 * * 2,5', tz: 'Europe/Rome' },
  });
  expect(one('.autoresearch-form [role="alert"]').textContent).toBe(
    'That schedule is too frequent.',
  );
  answer({ [`POST ${made}`]: { autoresearch: digest } });
  await press(create());
  expect(router.currentRoute.value.path).toBe('/settings/autoresearch/ar1');
  expect(one('h2', 'Digest')).toBeTruthy();
});

it('schedules at an interval, on a day of the month, or by a cron typed by hand', async () => {
  await openLab('/settings/autoresearch');
  await press('New autoresearch');
  const cron = () => one('.autoresearch-form code').textContent;
  await press('At an interval');
  await fill('Interval', '2');
  await fill('Window start', '08:00');
  await fill('Window end', '18:00');
  await fill('Schedule days', 'month');
  await fill('Day of month', '15');
  expect(cron()).toBe('0 8-18/2 15 * *');
  await fill('Interval unit', 'minutes');
  await fill('Interval', '30');
  expect(cron()).toBe('*/30 8-18 15 * *');
  await press('Custom cron expression');
  await fill('Cron expression', '5 4 * * 1');
  expect(cron()).toBe('5 4 * * 1');
  // Going back to the fields must use the fields, not a cron no longer shown.
  await press('Use the fields above');
  expect(cron()).toBe('*/30 8-18 15 * *');
});

it('shows a webhook address once, right after it is made', async () => {
  const { router } = await openLab('/settings/autoresearch', {
    'GET /api/autoresearch': [digest],
    'GET /api/autoresearch/ar1': detail({ triggers: [{ ...daily, kind: 'webhook' }] }),
    'GET /api/autoresearch/ar1/runs': [],
    [`POST ${made}`]: { autoresearch: digest, url: '/hooks/secret' },
    'DELETE /api/autoresearch/ar1': undefined,
  });
  expect(button(/^Digest/).textContent).toContain('Run only · Active');
  await press('New autoresearch');
  await fill('Autoresearch name', 'Digest');
  await fill('Runbook', 'Read the news.');
  await assign();
  await press('Webhook');
  await press('Create autoresearch');
  expect(sent('POST', made)[0]!.body.trigger).toEqual({ kind: 'webhook' });
  expect(one<HTMLInputElement>('input', 'Webhook URL').value).toMatch(
    /^https?:\/\/.*\/hooks\/secret$/,
  );
  expect(page()).toContain('Webhook (generic)');
  const confirm = vi.fn(() => false);
  vi.stubGlobal('confirm', confirm);
  await press('Delete');
  expect(sent('DELETE', '/api/autoresearch/ar1')).toHaveLength(0);
  confirm.mockReturnValue(true);
  answer({ 'GET /api/autoresearch': [] });
  await press('Delete');
  expect(router.currentRoute.value.path).toBe('/settings/autoresearch');
  expect(page()).toContain('No autoresearch yet');
  answer({ 'GET /api/autoresearch': [digest] });
  await router.push('/settings/autoresearch/ar1');
  await settle();
  expect(allOf('input', 'Webhook URL')).toHaveLength(0);
});

it('starts one run however often Run now is pressed', async () => {
  let done!: (value: unknown) => void;
  await openOne({
    'POST /api/autoresearch/ar1/run': () => new Promise((resolve) => (done = resolve)),
  });
  expect(page()).toContain('No runs yet.');
  button('Run now').click();
  button('Run now').click();
  await settle();
  expect(sent('POST', '/api/autoresearch/ar1/run')).toHaveLength(1);
  answer({ 'GET /api/autoresearch/ar1/runs': [run({ status: 'queued' })] });
  done(run({ status: 'queued' }));
  await settle();
  expect(button(/^Queued/).textContent).toContain('View run');
  expect(button('Run now').disabled).toBe(false);
});

it('pauses and resumes, and says why it could not', async () => {
  await openOne({
    'POST /api/autoresearch/ar1/pause': refuse(403, 'Only its owner may pause it.'),
  });
  expect(page()).toContain('Assigned to Reader · Grounding → Validation');
  expect(page()).toContain('next run');
  await press('Pause');
  expect(page()).toContain('Only its owner may pause it.');
  answer({
    'POST /api/autoresearch/ar1/pause': undefined,
    'GET /api/autoresearch/ar1': detail({ status: 'paused', pause_reason: 'On holiday' }),
  });
  await press('Pause');
  expect(page()).toContain('On holiday');
  expect(page()).not.toContain('next run');
  expect(button('Run now').disabled).toBe(true);
  answer({ 'POST /api/autoresearch/ar1/resume': undefined, 'GET /api/autoresearch/ar1': detail() });
  await press('Resume');
  expect(hasButton('Pause')).toBe(true);
});

it('opens a run: the study it made, its report, or that there is none', async () => {
  await openOne({
    'GET /api/autoresearch/ar1/runs': [
      run({ id: 'n1', card_id: 'c1' }),
      run({ id: 'n2', report: 'Three **new** papers.' }),
      run({ id: 'n3', status: 'failed', reason: 'assignee_unavailable' }),
    ],
    'GET /api/autoresearch-runs/n2': {
      autoresearch_title: 'Digest',
      run: run({ report: 'Three **new** papers.' }),
    },
    'GET /api/autoresearch-runs/n3': refuse(500, 'Database is busy'),
  });
  expect(button(/Open study/).getAttribute('href')).toBe('#/studies/c1');
  await press(/Open report/);
  await vi.waitFor(() => expect(one('#run-report strong').textContent).toBe('new'));
  expect(page()).toContain('As submitted by the agent');
  await press('Close run');
  await press(/View run/);
  expect(one('.run-detail [role="alert"]').textContent).toContain('Database is busy');
  answer({ 'GET /api/autoresearch-runs/n3': { run: run({ status: 'running' }) } });
  await press('Retry');
  expect(page()).toContain('Waiting for a report');
  await press('Close');
  answer({
    'GET /api/autoresearch-runs/n3': {
      run: run({ status: 'failed', reason: 'assignee_unavailable' }),
    },
  });
  await press(/View run/);
  expect(page()).toContain('No report was submitted');
});

it('says when Autoresearch cannot be loaded, and tries again', async () => {
  await openLab('/settings/autoresearch', {
    'GET /api/autoresearch': refuse(500, 'Database is busy'),
  });
  expect(one('[role="alert"]').textContent).toContain('Database is busy');
  answer({ 'GET /api/autoresearch': [digest] });
  await press('Retry');
  expect(hasButton(/^Digest/)).toBe(true);
});

it('names a turned-off agent it already uses, and offers none to a new one', async () => {
  const off = { source: 'shipped', turned_off: true } as const;
  await openOne({
    'GET /api/agents': [agent({ source: 'built_in', turned_off: true })],
    'GET /api/teams': [team({ ...off, added: false })],
  });
  expect(page()).toContain('Reader · ');
  expect(button('Run now').disabled).toBe(false);
  await press('Back to Autoresearch');
  await press('New autoresearch');
  await press(one('.autoresearch-form .property-line button'));
  expect(allOf('.assignee-menu [role="menuitem"]', /Reader/)).toHaveLength(0);
});
