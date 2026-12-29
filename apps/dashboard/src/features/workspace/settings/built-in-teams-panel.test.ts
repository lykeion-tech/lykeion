// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import {
  allOf,
  answer,
  closeLab,
  hasButton,
  one,
  openLab,
  page,
  press,
  refuse,
  sent,
  settle,
  team,
  workspace,
} from '../../../../../../tests/lab';

afterEach(closeLab);

const patch = '/api/workspaces/w1/built-in-teams';
const teams = (...off: string[]) =>
  [
    team({ id: 't2', name: 'Validation Team', stage: 'validation', source: 'shipped' }),
    team({ id: 't1', name: 'Grounding Team', stage: 'grounding', source: 'shipped' }),
    team({ id: 'own', name: 'Mine' }),
  ].map((row) => ({ ...row, turned_off: off.includes(row.id) }));
const open = (more = {}) =>
  openLab('/settings/built-in-agents', { 'GET /api/teams': teams(), ...more });
const row = (name: string) => one<HTMLButtonElement>('[role="switch"]', name);
const state = () => allOf('[role="switch"]').map((el) => el.getAttribute('aria-checked'));
const switched = () => sent('PATCH', patch).map((request) => request.body);

it('turns one built-in Team off, and says what that means', async () => {
  await open({ [`PATCH ${patch}`]: undefined });
  expect(allOf('[role="switch"]').map((el) => el.getAttribute('aria-label'))).toEqual([
    'Grounding Team',
    'Validation Team',
  ]);
  expect(page()).toContain('2 of 2 Teams');
  expect(row('Grounding Team').textContent).toContain('Scout');
  answer({ 'GET /api/teams': teams('t1') });
  await press(row('Grounding Team'));
  expect(switched()).toEqual([{ turned_off: { t1: true } }]);
  expect(state()).toEqual(['false', 'true']);
  expect(page()).toContain('1 of 2 Teams');
  const note = document.getElementById(row('Grounding Team').getAttribute('aria-describedby')!);
  expect(note!.textContent).toBe('You’ll choose your own agent or Team for Grounding.');
  expect(row('Grounding Team').textContent).not.toContain('Scout');
});

it('keeps a saved choice even when the list cannot be read again', async () => {
  await open({ [`PATCH ${patch}`]: undefined });
  answer({ 'GET /api/teams': refuse(500, 'Down') });
  await press(row('Grounding Team'));
  expect(state()).toEqual(['false', 'true']);
});

it('puts the switch back when the server refuses', async () => {
  await open({ [`PATCH ${patch}`]: refuse(403, 'Only admins can do this') });
  await press(row('Grounding Team'));
  expect(state()).toEqual(['true', 'true']);
  expect(one('[role="alert"]').textContent).toContain('Only admins can do this');
});

it('takes one change at a time', async () => {
  let finish!: () => void;
  await open({
    [`PATCH ${patch}`]: () => new Promise<void>((resolve) => (finish = () => resolve())),
  });
  await press(row('Grounding Team'));
  expect(state()).toEqual(['false', 'true']);
  expect(allOf('[role="switch"]').map((el) => el.getAttribute('aria-disabled'))).toEqual([
    'true',
    'true',
  ]);
  await press(row('Validation Team'));
  expect(switched()).toHaveLength(1);
  answer({ 'GET /api/teams': teams('t1'), [`PATCH ${patch}`]: undefined });
  finish();
  await settle();
  answer({ 'GET /api/teams': teams('t1', 't2') });
  await press(row('Validation Team'));
  expect(switched()).toEqual([{ turned_off: { t1: true } }, { turned_off: { t2: true } }]);
  expect(state()).toEqual(['false', 'false']);
  expect(page()).toContain('No built-in Teams');
});

it('turns off every Team that is on in one request, then all on', async () => {
  await open({ 'GET /api/teams': teams('t1'), [`PATCH ${patch}`]: undefined });
  answer({ 'GET /api/teams': teams('t1', 't2') });
  await press('Turn all off');
  answer({ 'GET /api/teams': teams() });
  await press('Turn all on');
  expect(switched()).toEqual([
    { turned_off: { t2: true } },
    { turned_off: { t1: false, t2: false } },
  ]);
  expect(state()).toEqual(['true', 'true']);
});

it('shows a member the choice without letting them change it', async () => {
  await open({
    'GET /api/teams': teams('t1'),
    'GET /api/workspaces': [{ ...workspace, role: 'member' }],
  });
  expect(allOf('[role="switch"]')).toHaveLength(0);
  expect(hasButton('Turn all off')).toBe(false);
  expect(allOf('.built-in-team').map((el) => el.querySelector('.state')!.textContent)).toEqual([
    'Off',
    'On',
  ]);
  expect(page()).toContain('Only workspace owners and admins can change these.');
});

it('offers to try again when the Teams cannot be read', async () => {
  await open({ 'GET /api/teams': refuse(500, 'Down') });
  expect(one('[role="alert"]').textContent).toContain('Down');
  answer({ 'GET /api/teams': teams() });
  await press('Retry');
  expect(state()).toEqual(['true', 'true']);
});
