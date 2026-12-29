// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import type { StudyProposal } from '../../api/types';
import {
  agent,
  allOf,
  answer,
  button,
  card,
  closeLab,
  fill,
  key,
  one,
  openLab,
  page,
  press,
  project,
  refuse,
  sent,
  settle,
  team,
} from '../../../../../tests/lab';

afterEach(closeLab);
const todo = (over: Partial<StudyProposal> = {}): StudyProposal => ({
  id: 's1',
  workspace_id: 'w1',
  owner_id: 'u1',
  revision: 4,
  title: 'Naps',
  priority: 'high',
  description: 'Do naps help recall?',
  stage: 'grounding',
  assignee: { type: 'agent', agent_id: 'a1' },
  project_id: null,
  created_at: '2026-12-01T09:00:00Z',
  updated_at: '2026-12-01T09:00:00Z',
  ...over,
});
const studies = [
  card(),
  card({
    id: 'c2',
    number: 2,
    title: 'Dreams',
    owner_id: 'u2',
    board_column: 'hypotheses',
    assignee_type: 'agent',
    assignee_id: 'a1',
    research_id: 'p1',
  }),
  card({
    id: 'c3',
    number: 3,
    title: 'Stuck one',
    state: 'blocked',
    flag: 'escalated',
    board_column: 'experimentation',
  }),
  card({ id: 'c4', number: 4, title: 'Finished', state: 'done', board_column: 'validation' }),
  card({
    id: 'c5',
    number: 5,
    title: 'Busy',
    agent_running: true,
    running_clis: [{ harness: 'claude', board_column: 'grounding' }],
    teams: { grounding: { pack_id: 't1', name: 'Readers' } },
  } as never),
];
const open = (more = {}, path = '/studies') =>
  openLab(path, {
    'GET /api/cards': studies,
    'GET /api/researches': [project()],
    'GET /api/study-proposals': { items: [todo()], next_cursor: null },
    ...more,
  });
const titles = (column: string) =>
  allOf(`section[aria-label="${column}"] .task-card`).map((el) => el.dataset.card ?? 'todo');
const cards = () => allOf('[data-card]').map((el) => el.dataset.card);

it('puts each study in the column it is in, and blocked studies on their own', async () => {
  await open();
  expect(titles('To-do')).toEqual(['todo']);
  expect(titles('Hypotheses')).toEqual(['c2']);
  expect(titles('Blocked')).toEqual(['c3']);
  expect(titles('Experimentation')).toEqual([]);
  expect(titles('Done')).toEqual(['c4']);
  expect(one('[data-card="c4"]').textContent).toContain('Full study');
  expect(one('[data-card="c2"]').textContent).toContain('Memory');
  expect(one('.working-chip').getAttribute('aria-label')).toContain('1 study running');
  expect(one('.working-chip').getAttribute('aria-description')).toBe('Readers: Claude Code');
});

it('names the agent and Team of past work after they are turned off', async () => {
  await open({
    'GET /api/cards': [studies[1]],
    'GET /api/agents': [agent({ turned_off: true })],
    'GET /api/teams': [team({ source: 'shipped', turned_off: true })],
    'GET /api/study-proposals': {
      items: [todo({ assignee: { type: 'team', pack_id: 't1' } })],
      next_cursor: null,
    },
  });
  expect(document.body.innerHTML).toContain('Reader');
  expect(document.body.innerHTML).toContain('Readers');
  expect(document.body.innerHTML).not.toMatch(/Unavailable (agent|Team)/);
});

it('filters by owner and column, and clears the filters', async () => {
  await open();
  await press(/^Filter/);
  await press(one('[data-category="Owner"]'));
  await press(one('[role="menuitemcheckbox"]', 'Ben'));
  expect(cards()).toEqual(['c2']);
  expect(titles('To-do')).toEqual([]);
  await press(one('.filter-chip', /Owner: Ben/));
  expect(cards()).toHaveLength(5);
  await press(/^Filter/);
  await press(one('[data-category="Column"]'));
  await press(one('[role="menuitemcheckbox"]', 'To-do'));
  expect(cards()).toEqual([]);
  expect(titles('To-do')).toEqual(['todo']);
  await press(one('.filter-summary .text-button', 'Clear'));
  await press(/^Filter/);
  await press(one('[data-category="Flag"]'));
  await press(one('[role="menuitemcheckbox"]', 'Queued'));
  expect(page()).toContain('No studies match these filters');
  await press(one('.board-empty button', 'Clear filters'));
  expect(cards()).toHaveLength(5);
});

it('works its menus from the keyboard', async () => {
  await open();
  const filter = button(/^Filter/);
  filter.focus();
  await key(filter, 'ArrowDown');
  expect(document.activeElement?.textContent).toContain('Column');
  await key(document.activeElement as HTMLElement, 'ArrowUp');
  expect(document.activeElement?.textContent).toContain('Owner');
  await key(document.activeElement as HTMLElement, 'ArrowRight');
  expect(document.activeElement?.textContent).toContain('Ada');
  await key(document.activeElement as HTMLElement, 'ArrowLeft');
  expect(document.activeElement?.textContent).toContain('Owner');
  await key(document.activeElement as HTMLElement, 'Escape');
  expect(document.querySelector('.filter-menu')).toBeNull();
});

it('remembers the list view and the card properties someone hid', async () => {
  await open();
  await press('Display');
  await press(one('[role="switch"]', 'Question'));
  await press('Display');
  expect(one('[data-card="c1"]').textContent).not.toContain('Does sleep');
  await press('Board');
  await press(one('.list-group', /^Hypotheses/));
  expect(page()).not.toContain('Dreams');
  expect(JSON.parse(localStorage.getItem('lykeion.study-display')!)).toMatchObject({
    mode: 'List',
  });
  await press('Display');
  await press('Reset');
  expect(JSON.parse(localStorage.getItem('lykeion.study-display')!).properties).toContain(
    'Question',
  );
});

it('asks before deleting a study and says why it could not', async () => {
  const confirm = vi.fn(() => false);
  await open({ 'DELETE /api/cards/c1': refuse(409, 'A run is still going') });
  vi.stubGlobal('confirm', confirm);
  await press('Actions for LAB-1');
  await press(one('.study-menu button', 'Delete'));
  expect(confirm).toHaveBeenCalledWith('Delete LAB-1 “Sleep and memory”? This cannot be undone.');
  expect(sent('DELETE', '/api/cards/c1')).toHaveLength(0);
  confirm.mockReturnValue(true);
  await press('Actions for LAB-1');
  await press(one('.study-menu button', 'Delete'));
  expect(one('[role="alert"]').textContent).toContain('A run is still going');
  answer({ 'DELETE /api/cards/c1': undefined, 'GET /api/cards': studies.slice(1) });
  await press('Actions for LAB-1');
  await press(one('.study-menu button', 'Delete'));
  expect(cards()).not.toContain('c1');
});

it('moves a study into a project, a new one, or out of its project', async () => {
  await open({ 'PATCH /api/cards/*/properties': undefined });
  await press('Actions for LAB-1');
  await press(one('.study-menu button', 'Add to project'));
  await fill('Search projects', 'nothing');
  expect(page()).toContain('No matching projects');
  await fill('Search projects', 'mem');
  await press(one('.project-picker-list button', 'Memory'));
  expect(sent('PATCH', '/api/cards/c1/properties')[0]!.body).toEqual({ research_id: 'p1' });
  await press('Actions for LAB-1');
  await press(one('.study-menu button', 'Add to project'));
  await fill('Search projects', 'Napping');
  await press('New project');
  await press('Create and add');
  expect(sent('PATCH', '/api/cards/c1/properties')[1]!.body).toEqual({
    new_project_name: 'Napping',
  });
  await press('Actions for LAB-2');
  await press(one('.study-menu button', 'Add to project'));
  await press('Remove from project');
  expect(sent('PATCH', '/api/cards/c2/properties')[0]!.body).toEqual({ research_id: null });
});

it('changes a to-do only at the revision on screen', async () => {
  await open({
    'PATCH /api/study-proposals/s1/project': refuse(409, 'This to-do changed'),
    'DELETE /api/study-proposals/s1': undefined,
  });
  vi.stubGlobal('confirm', () => true);
  await press('Actions for Naps');
  await press(one('.study-menu button', 'Add to project'));
  await press(one('.project-picker-list button', 'Memory'));
  expect(sent('PATCH', '/api/study-proposals/s1/project')[0]!.body).toEqual({
    revision: 4,
    project_id: 'p1',
  });
  expect(page()).toContain('This to-do changed');
  await key(document.body, 'Escape');
  await press('Actions for Naps');
  await press(one('.study-menu button', 'Delete'));
  expect(sent('DELETE', '/api/study-proposals/s1')[0]!.query.get('revision')).toBe('4');
});

it('says when to-dos cannot be shown', async () => {
  await open({ 'GET /api/study-proposals': refuse(500, 'boom') });
  expect(page()).toContain('Couldn’t load proposals.');
  answer({ 'GET /api/study-proposals': { items: [todo()], next_cursor: null } });
  await press('Retry');
  expect(titles('To-do')).toEqual(['todo']);
  closeLab();
  await open({ 'GET /api/study-proposals': refuse(404, 'not found') });
  expect(page()).toContain('Update your Lykeion server to queue studies.');
});

it('shows only my studies on My Studies, and what to do when there are none', async () => {
  await open({}, '/my-studies');
  expect(cards()).not.toContain('c2');
  expect(cards()).toHaveLength(4);
  closeLab();
  await open(
    { 'GET /api/cards': [], 'GET /api/study-proposals': { items: [], next_cursor: null } },
    '/my-studies',
  );
  expect(page()).toContain('No studies of yours yet');
});

const pick = async (label: string, option: string) => {
  await press(new RegExp(`^${label}:`));
  await press(one(`[aria-label="${label} options"] button`, option));
};

it('starts a to-do at its saved revision, without saving what did not change', async () => {
  const { router } = await open({ 'POST /api/study-proposals/s1/start': { card_id: 'c1' } });
  await press(one('section[aria-label="To-do"] .task-card'));
  await press('Start study');
  expect(sent('PUT', '/api/study-proposals/s1')).toHaveLength(0);
  expect(sent('POST', '/api/study-proposals/s1/start')[0]!.body).toMatchObject({
    revision: 4,
    operation_id: expect.stringMatching(/^[0-9a-f-]{36}$/),
  });
  expect(router.currentRoute.value.path).toBe('/studies/c1');
});

it('saves an edited to-do before starting it, keeping what the form does not show', async () => {
  await open({
    'GET /api/agents': [agent(), agent({ id: 'a2', name: 'Thinker', stage: 'hypotheses' })],
    'GET /api/teams': [team()],
    'PUT /api/study-proposals/s1': todo({
      revision: 5,
      stage: 'hypotheses',
      assignee: { type: 'agent', agent_id: 'a2' },
      project_id: 'p1',
      description: 'New words',
    }),
    'POST /api/study-proposals/s1/start': { card_id: 'c1' },
  });
  await press(one('section[aria-label="To-do"] .task-card'));
  await fill(one('.proposal-form textarea'), 'New words');
  await pick('Stage', 'Hypotheses');
  // The reader doesn't work this stage, so nobody is assigned until someone is chosen.
  expect(button('Start study').disabled).toBe(true);
  await pick('Assignee', 'Thinker');
  await pick('Project', 'Memory');
  await press('Start study');
  expect(sent('PUT', '/api/study-proposals/s1')[0]!.body).toEqual({
    revision: 4,
    title: 'Naps',
    priority: 'high',
    description: 'New words',
    stage: 'hypotheses',
    project_id: 'p1',
    assignee: { type: 'agent', agent_id: 'a2' },
  });
  expect(sent('POST', '/api/study-proposals/s1/start')[0]!.body.revision).toBe(5);
});

it('saves an edited to-do on closing, and loads a newer one instead of overwriting it', async () => {
  await open({ 'PUT /api/study-proposals/s1': refuse(409, 'This proposal changed') });
  await press(one('section[aria-label="To-do"] .task-card'));
  await fill(one('.proposal-form textarea'), 'Mine');
  answer({
    'GET /api/study-proposals': {
      items: [todo({ revision: 6, description: 'Theirs' })],
      next_cursor: null,
    },
  });
  await press(one('.proposal-form footer button', 'Close'));
  await settle();
  expect(sent('PUT', '/api/study-proposals/s1')).toHaveLength(1);
  expect(page()).toContain('Load latest revision');
  expect(button('Start study').disabled).toBe(true);
  await press('Load latest revision');
  expect(one<HTMLTextAreaElement>('.proposal-form textarea').value).toBe('Theirs');
  await press(one('.proposal-form footer button', 'Close'));
  expect(document.querySelector('.proposal-form')).toBeNull();
});

it('lets only its owner change a to-do', async () => {
  await open({
    'GET /api/study-proposals': { items: [todo({ owner_id: 'u2' })], next_cursor: null },
  });
  await press(one('section[aria-label="To-do"] .task-card'));
  expect(one<HTMLFieldSetElement>('.proposal-form fieldset').disabled).toBe(true);
  expect(allOf('.proposal-form footer button').map((el) => el.textContent!.trim())).toEqual([
    'Close',
  ]);
});

it('keeps the turned-off Team a to-do already names, and offers no other', async () => {
  const off = (id: string, name: string) =>
    team({ id, name, source: 'shipped', added: false, turned_off: true });
  await open({
    'GET /api/study-proposals': {
      items: [todo({ assignee: { type: 'team', pack_id: 'b1' } })],
      next_cursor: null,
    },
    'GET /api/teams': [off('b1', 'Grounding Team'), off('b2', 'Second Team')],
    'POST /api/study-proposals/s1/start': { card_id: 'c1' },
  });
  await press(one('section[aria-label="To-do"] .task-card'));
  expect(page()).not.toContain('Unavailable Team');
  await press(/^Assignee: Grounding Team/);
  expect(allOf('[aria-label="Assignee options"] button', 'Grounding Team')).toHaveLength(1);
  expect(allOf('[aria-label="Assignee options"] button', 'Second Team')).toHaveLength(0);
  await press('Start study');
  expect(sent('PUT', '/api/study-proposals/s1')).toHaveLength(0);
  expect(sent('POST', '/api/study-proposals/s1/start')).toHaveLength(1);
});
