// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import {
  allOf,
  answer,
  closeLab,
  fill,
  hasButton,
  manifest,
  me,
  one,
  openLab,
  page,
  press,
  refuse,
  sent,
  team,
  workspace,
} from '../../../../../tests/lab';

afterEach(closeLab);

const stages = ['grounding', 'hypotheses', 'experimentation', 'validation', 'proof'];
const teams = (...off: string[]) =>
  stages.map((stage) =>
    team({
      id: stage,
      name: `${stage[0]!.toUpperCase()}${stage.slice(1)} Team`,
      stage,
      source: 'shipped',
      manifest: manifest(),
      turned_off: off.includes(stage),
    }),
  );
const other = { ...workspace, id: 'w9', name: 'New lab', slug: 'new-lab', role: 'owner' as const };
const open = (more = {}, path = '/onboarding?step=laboratory') =>
  openLab(path, {
    'GET /api/me': { ...me, onboarded_at: null },
    'GET /api/teams': teams(),
    'POST /api/workspaces': other,
    'GET /api/workspaces/w9': other,
    'GET /api/workspaces/w9/members': [],
    'GET /api/workspaces/w9/plan': { on: false },
    'GET /api/workspaces': [workspace, other],
    'PATCH /api/workspaces/w1/built-in-teams': undefined,
    'PATCH /api/workspaces/w9/built-in-teams': undefined,
    ...more,
  });
const heading = () => one('.content > h2').textContent;
const rail = () => allOf('.steps li').map((el) => el.textContent);
const state = () =>
  Object.fromEntries(
    allOf('[role="switch"]').map((el, i) => [
      stages[i],
      el.getAttribute('aria-checked') === 'true',
    ]),
  );
const row = (name: string) => one('[role="switch"]', `${name} Team`);
const switched = (id: string) =>
  sent('PATCH', `/api/workspaces/${id}/built-in-teams`).map((request) => request.body);
const back = () => press(one('[aria-label="Back"]'));
async function create() {
  await fill('Workspace name', 'New lab');
  await press('Create workspace');
  expect(heading()).toBe('Customize');
}
async function choose(name: string) {
  await press(one('input[type="radio"]', name));
  await press('Continue');
  expect(heading()).toBe('Customize');
}

it('asks about built-in agents between Customize and Machines, with all of them on', async () => {
  await open();
  expect(rail()).toEqual([
    'Welcome',
    'Research Profile',
    'Laboratory',
    'Customize',
    'Agents',
    'Machines',
  ]);
  await create();
  await press('Skip');
  expect(heading()).toBe('Built-in agents');
  expect(Object.values(state())).toEqual([true, true, true, true, true]);
  await back();
  await press('Continue');
  expect(heading()).toBe('Built-in agents');
  expect(hasButton('Skip')).toBe(false);
  await press('Continue');
  expect(heading()).toBe('Machines');
  expect(switched('w9')).toEqual([]);
});

it('saves only the Teams that changed, and shows them again on coming back', async () => {
  await open();
  await create();
  await press('Continue');
  await press(row('Grounding'));
  await press(row('Proof'));
  await press(row('Validation'));
  await press(row('Validation'));
  answer({ 'GET /api/teams': teams('grounding', 'proof') });
  await press('Continue');
  expect(heading()).toBe('Machines');
  expect(switched('w9')).toEqual([{ turned_off: { grounding: true, proof: true } }]);
  await back();
  expect(state()).toMatchObject({ grounding: false, proof: false, validation: true });
  await press('Continue');
  expect(switched('w9')).toHaveLength(1);
});

it('continues without any built-in agents', async () => {
  await open();
  await create();
  await press('Continue');
  await press('Turn all off');
  expect(page()).toContain('No built-in Teams');
  await press('Continue without built-in agents');
  expect(heading()).toBe('Machines');
  expect(Object.keys(switched('w9')[0].turned_off)).toHaveLength(5);
});

it('opens an existing workspace as it is', async () => {
  await open({ 'GET /api/teams': teams('validation') });
  await choose(workspace.name);
  await press('Continue');
  expect(state()).toMatchObject({ grounding: true, validation: false });
});

it('leaves the step out for a member', async () => {
  await open({ 'GET /api/workspaces': [{ ...workspace, role: 'member' }, other] });
  await choose(workspace.name);
  expect(rail()).not.toContain('Agents');
  await press('Continue');
  expect(heading()).toBe('Machines');
  await back();
  expect(heading()).toBe('Customize');
});

it('changes nothing for someone who has done this before', async () => {
  await open({ 'PATCH /api/me': { ...me, onboarded_at: null } }, '/onboarding');
  await press(/done this before/);
  await press('Skip profile');
  expect(switched('w1')).toEqual([]);
  expect(sent('PATCH', '/api/me').at(-1)!.body).toEqual({ onboarded: true });
});

it('lets someone continue when the Teams cannot be read', async () => {
  await open({ 'GET /api/teams': refuse(500, 'Down') });
  await create();
  await press('Continue');
  expect(one('[role="alert"]').textContent).toContain('Could not load the built-in Teams.');
  answer({ 'GET /api/teams': teams() });
  await press('Retry');
  expect(Object.keys(state())).toHaveLength(5);
  await back();
  answer({ 'GET /api/teams': refuse(500, 'Down') });
  await press('Continue');
  await press('Continue');
  expect(heading()).toBe('Machines');
  expect(switched('w9')).toEqual([]);
});

it('lets someone whose rights were removed finish without saving', async () => {
  await open({ 'PATCH /api/workspaces/w9/built-in-teams': refuse(403, 'Admins only') });
  await create();
  await press('Continue');
  expect(hasButton('Continue without saving')).toBe(false);
  await press(row('Grounding'));
  await press('Continue');
  expect(heading()).toBe('Built-in agents');
  expect(state()).toMatchObject({ grounding: false });
  expect(one('[role="alert"]').textContent).toContain('Admins only');
  await press('Continue without saving');
  expect(heading()).toBe('Machines');
  expect(switched('w9')).toHaveLength(1);
  await back();
  expect(state()).toMatchObject({ grounding: true });
});

it('forgets unsaved switches when another workspace is chosen', async () => {
  await open({
    'GET /api/teams': (request: { workspace: string | null }) =>
      request.workspace === 'w1' ? teams('hypotheses') : teams(),
  });
  await create();
  await press('Continue');
  await press(row('Grounding'));
  await back();
  await back();
  await choose(workspace.name);
  await press('Continue');
  expect(state()).toMatchObject({ grounding: true, hypotheses: false });
  await press('Continue');
  expect(heading()).toBe('Machines');
  expect([...switched('w1'), ...switched('w9')]).toEqual([]);
});
