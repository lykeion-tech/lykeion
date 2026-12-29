// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import {
  agent,
  allOf,
  answer,
  button,
  card,
  closeLab,
  field,
  fill,
  hasButton,
  key,
  one,
  openLab,
  page,
  press,
  project,
  refuse,
  sent,
  settle,
} from '../../../../../tests/lab';

afterEach(closeLab);
const detail = (over = {}) => ({ ...project(over), studies: [] });

it('lists projects with their progress, lead and priority', async () => {
  await openLab('/projects', {
    'GET /api/researches': [
      project({ priority: 'high', status: 'in_progress', lead_type: 'member', lead_id: 'u2' }),
      project({ id: 'p2', name: 'Vision', lead_type: 'agent', lead_id: 'gone' }),
    ],
    'GET /api/cards': [
      card({ research_id: 'p1', board_column: 'done', state: 'done' }),
      card({ id: 'c2', number: 2, research_id: 'p1' }),
    ],
  });
  const [memory, vision] = allOf('.projects-table tbody tr');
  expect(memory!.textContent).toContain('High');
  expect(memory!.textContent).toContain('In Progress');
  expect(memory!.textContent).toContain('1/2');
  expect(memory!.querySelector('.table-lead-avatar')?.getAttribute('title')).toBe('Ben');
  expect(vision!.querySelector('.table-lead-avatar')?.getAttribute('title')).toBe(
    'Unavailable lead',
  );
});

it('names a lead whose Team is turned off, and offers no other such agent', async () => {
  const gone = agent({ name: 'Grounding leader', turned_off: true });
  await openLab('/projects', {
    'GET /api/researches': [project({ lead_type: 'agent', lead_id: 'a1' })],
    'GET /api/researches/p1': detail({ lead_type: 'agent', lead_id: 'a1' }),
    'GET /api/agents': [
      gone,
      agent({ id: 'a2', name: 'Grounding auditor', turned_off: true }),
      agent({ id: 'a3', name: 'Mine' }),
    ],
  });
  expect(one('.table-lead-avatar').getAttribute('title')).toBe('Grounding leader');
  await press('New Project');
  await press(/^Lead/);
  expect(allOf('.project-picker-menu button', /Grounding/)).toHaveLength(0);
  expect(allOf('.project-picker-menu button', /Mine/)).toHaveLength(1);
  await closeLab();

  await openLab('/projects/p1', {
    'GET /api/researches/p1': detail({ lead_type: 'agent', lead_id: 'a1' }),
    'GET /api/agents': [
      gone,
      agent({ id: 'a2', name: 'Grounding auditor', turned_off: true }),
      agent({ id: 'a3', name: 'Mine' }),
    ],
  });
  const options = allOf('select option').map((el) => el.textContent!.trim());
  expect(options).toContain('Grounding leader');
  expect(options).toContain('Mine');
  expect(options).not.toContain('Grounding auditor');
});

it('creates a project with the properties picked in the form and opens it', async () => {
  const { router } = await openLab('/projects', {
    'POST /api/researches': project({ id: 'p9', name: 'Dreams' }),
    'GET /api/researches/p9': detail({ id: 'p9', name: 'Dreams' }),
  });
  expect(page()).toContain('No Projects yet');
  await press('Create Project');
  await fill(field(/name|title/i), 'Dreams');
  await press(/^Planned/);
  await press(/^In Progress/);
  await press(/No priority$/);
  await press(one('.project-picker-menu button', /Urgent/));
  await press(/^Lead/);
  await fill(one('.project-picker-menu input'), 'be');
  expect(allOf('.project-picker-menu button', /Ada/)).toHaveLength(0);
  await press(allOf('.project-picker-menu button', /Ben/)[0]!);
  await press(one('dialog button', 'Create Project'));
  expect(sent('POST', '/api/researches')[0]!.body).toMatchObject({
    name: 'Dreams',
    status: 'in_progress',
    priority: 'urgent',
    lead_type: 'member',
    lead_id: 'u2',
    start_date: null,
    due_date: null,
  });
  expect(router.currentRoute.value.path).toBe('/projects/p9');
});

it('keeps the form and its text when the server refuses it', async () => {
  await openLab('/projects', { 'POST /api/researches': refuse(400, 'That name is taken.') });
  await press('Create Project');
  await fill(field(/name|title/i), 'Memory');
  await press(one('dialog button', 'Create Project'));
  expect(page()).toContain('That name is taken.');
  expect(field(/name|title/i).value).toBe('Memory');
});

it('moves through a picker with the keyboard and closes it with Escape', async () => {
  await openLab('/projects');
  await press('Create Project');
  await press(/^Planned/);
  const items = allOf('.project-picker-menu button');
  expect(document.activeElement).toBe(items[0]);
  await key(items[0]!, 'ArrowDown');
  expect(document.activeElement).toBe(items[1]);
  await key(items[1]!, 'End');
  expect(document.activeElement).toBe(items.at(-1));
  await key(items.at(-1)!, 'ArrowDown');
  expect(document.activeElement).toBe(items[0]);
  await key(items[0]!, 'Escape');
  expect(allOf('.project-picker-menu')).toHaveLength(0);
  expect(document.activeElement).toBe(button(/^Planned/));
});

it('changes a project from its properties and offers to retry what failed', async () => {
  await openLab('/projects/p1', {
    'GET /api/researches': [project()],
    'GET /api/researches/p1': detail(),
    'PATCH /api/researches/p1': refuse(500, 'Not saved'),
  });
  await fill(one('select', 'Project status'), 'paused');
  expect(page()).toContain('Not saved');
  answer({ 'PATCH /api/researches/p1': project({ status: 'paused' }) });
  await press('Retry saving');
  expect(sent('PATCH', '/api/researches/p1').map((r) => r.body)).toEqual([
    { status: 'paused' },
    { status: 'paused' },
  ]);
  await fill(one('select', 'Project lead'), 'agent:a1');
  await fill(one('select', 'Project priority'), 'low');
  await fill(one('select', 'Project lead'), '');
  expect(
    sent('PATCH', '/api/researches/p1')
      .slice(2)
      .map((r) => r.body),
  ).toEqual([
    { lead_type: 'agent', lead_id: 'a1' },
    { priority: 'low' },
    { lead_type: null, lead_id: null },
  ]);
});

it('keeps a description being written when someone else changes it', async () => {
  let saved = 'How memories settle.';
  const { queryClient } = await openLab('/projects/p1', {
    'GET /api/researches/p1': () => detail({ description: saved }),
    'PATCH /api/researches/p1': undefined,
  });
  await fill('Project description', 'My draft');
  saved = 'Their version';
  await queryClient.invalidateQueries();
  await settle();
  expect(page()).toContain('Your draft has been kept.');
  expect(field('Project description').value).toBe('My draft');
  await press('Use saved description');
  expect(field('Project description').value).toBe('Their version');
  expect(sent('PATCH', '/api/researches/p1')).toHaveLength(0);
});

it('switches views with the arrow keys and hides the properties', async () => {
  await openLab('/projects/p1', {
    'GET /api/researches/p1': detail(),
    'GET /api/researches/p1/coresearch': [],
  });
  await key(one('[role="tablist"]', 'Project views'), 'ArrowRight');
  expect(one('[role="tab"]', /Coresearches/).getAttribute('aria-selected')).toBe('true');
  expect(page()).toContain('No Coresearches linked');
  await press('Toggle project properties');
  expect(allOf('aside', 'Project properties')).toHaveLength(0);
});

const chat = (over = {}) => ({
  id: 'k1',
  title: 'Reading list',
  mode: 'experiment',
  updated_at: '2026-12-02T00:00:00Z',
  pinned_at: null,
  archived_at: null,
  is_owner: false,
  ...over,
});
async function openChats(more = {}) {
  await openLab('/projects/p1', {
    'GET /api/researches/p1': detail(),
    'GET /api/researches/p1/coresearch': [
      chat(),
      chat({
        id: 'k2',
        title: 'Paper draft',
        mode: 'cowrite',
        is_owner: true,
        project_id: 'q1',
        chat_id: 'h1',
        pinned_at: '2026-12-01T00:00:00Z',
      }),
      chat({ id: 'k3', title: 'Old notes', archived_at: '2026-12-01T00:00:00Z' }),
    ],
    ...more,
  });
  await press(/^Coresearches/);
}

it('lists linked chats, pinned first, and filters them', async () => {
  await openChats();
  const names = () =>
    allOf('.project-coresearch-table .coresearch-row-link').map((el) => el.textContent?.trim());
  expect(names()).toEqual(['Paper draft', 'Reading list']);
  expect(one<HTMLAnchorElement>('a.coresearch-row-link', /Paper draft/).getAttribute('href')).toBe(
    '#/coresearch/q1/h1',
  );
  await press(one('.project-coresearch button', 'Display'));
  await press(one('[role="menuitemcheckbox"]', 'cowrite'));
  expect(names()).toEqual(['Paper draft']);
  await press(one('.project-coresearch button', 'Display'));
  await press(one('[role="menuitemcheckbox"]', 'cowrite'));
  await press(one('.project-coresearch button', 'Filter'));
  await key(document.activeElement as HTMLElement, 'ArrowDown');
  await press(document.activeElement as HTMLElement);
  expect(names()).toEqual(['Old notes']);
});

it("opens a colleague's chat to read, and never offers to change it", async () => {
  await openChats({
    'GET /api/researches/p1/coresearch/k1': {
      title: 'Reading list',
      mode: 'experiment',
      messages: [
        { id: 'm1', kind: 'turn', body: 'What do we know?', created_at: '' },
        { id: 'm2', kind: 'reply', body: 'A **lot**.', created_at: '' },
      ],
      artifacts: [{ id: 'f1', path: 'notes.csv', kind: 'file' }],
      cells: [{ id: 'x1', code: 'print(1)', language: 'python', position: 1, outputs: [] }],
    },
  });
  expect(
    allOf('.project-coresearch-table tbody tr', /Reading list/)[0]!.querySelectorAll(
      'td:last-child button',
    ),
  ).toHaveLength(0);
  await press('Reading list');
  expect(page()).toContain('Read only');
  expect(page()).toContain('What do we know?');
  expect(page()).toContain('print(1)');
  expect(hasButton('notes.csv')).toBe(true);
  await press('Back to chats');
  expect(document.activeElement?.id).toBe('project-coresearch-open-k1');
});

it('offers to try again when a chat or the list cannot be read', async () => {
  await openChats({ 'GET /api/researches/p1/coresearch/k1': refuse(500, 'down') });
  await press('Reading list');
  expect(page()).toContain('This chat could not be opened.');
  answer({
    'GET /api/researches/p1/coresearch/k1': {
      title: 'Reading list',
      mode: 'experiment',
      messages: [],
      artifacts: [],
      cells: [],
    },
  });
  await press('Try again');
  expect(page()).toContain('No messages yet.');
  expect(page()).toContain('No saved artifacts.');
});
