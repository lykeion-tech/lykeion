// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import type { TeamDetail } from '../../api/types';
import {
  agent,
  allOf,
  answer,
  button,
  card,
  closeLab,
  field,
  fill,
  key,
  manifest,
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
const detail = (over: Partial<TeamDetail> = {}): TeamDetail => ({
  id: 't1',
  manifest: manifest(),
  visibility: 'workspace',
  uploaded_by: 'u1',
  avatar_url: '',
  my_agents: { Lead: agent() },
  ...over,
});
const open = (more = {}) => openLab('/teams/t1', { 'GET /api/teams/t1': detail(), ...more });
const skill = (name: string) => ({
  id: name,
  name,
  domain: 'general',
  description: '',
  policy_enabled: true,
});

it('shows who is in a Team and what each of them does', async () => {
  await open();
  expect(allOf('.canvas-agent').map((el) => el.querySelector('small')!.textContent)).toEqual([
    'Leader',
    'Auditor',
    'Member',
  ]);
  expect(one<HTMLAnchorElement>('.details-link').getAttribute('href')).toBe('#/agents/a1');
  await press(one('.canvas-agent', /Scout/));
  expect(document.querySelector('.details-link')).toBeNull();
  expect(one('.team-inspector').textContent).toContain('Scout');
});

it('adds a Team and says how many agents it made', async () => {
  await open({
    'GET /api/teams': [team({ added: false })],
    'POST /api/teams/t1/add': refuse(500, 'No room'),
  });
  await press('Add Team');
  expect(page()).toContain('No room');
  answer({ 'POST /api/teams/t1/add': [agent()], 'GET /api/teams': [team()] });
  await press('Retry adding Team');
  expect(page()).toContain('Created 1 agent in your');
  expect(button('New study')).toBeTruthy();
});

it('changes the skills one member may use', async () => {
  await open({
    'GET /api/skills': [skill('review'), skill('stats')],
    'POST /api/teams/t1/skills': refuse(409, 'A study uses this Team'),
  });
  await press(one('.team-inspector button', /[Ss]kill/));
  const save = () => one<HTMLButtonElement>('dialog button', 'Save');
  expect(save().disabled).toBe(true);
  await fill('Search skills', 'sta');
  expect(allOf('.skill-options label').map((el) => el.textContent)).toEqual(['stats']);
  await press(one('.skill-options input'));
  await press(save());
  expect(sent('POST', '/api/teams/t1/skills')[0]!.body).toEqual({
    member: 'Lead',
    skills: ['stats'],
  });
  expect(page()).toContain('A study uses this Team');
  answer({ 'POST /api/teams/t1/skills': undefined });
  await press(save());
  expect(document.querySelector('.skill-options')).toBeNull();
});

it('lists the studies a Team works on by stage', async () => {
  const uses = { teams: { grounding: { pack_id: 't1', name: 'Readers' } } } as never;
  await open({
    'GET /api/cards': [
      card(uses),
      card({ id: 'c2', title: 'Someone else’s' }),
      card({
        id: 'c3',
        title: 'Old',
        state: 'done',
        assignee_type: 'team',
        assignee_id: 't1',
      } as never),
    ],
  });
  const work = one('[role="tab"]', 'Overview');
  await key(work, 'ArrowRight');
  expect(allOf('.agent-study')).toHaveLength(2);
  await fill('Search studies', 'old');
  expect(allOf('.agent-study').map((el) => el.getAttribute('href'))).toEqual(['#/studies/c3']);
  await press(one('.agent-group-head', /^Done/));
  expect(allOf('.agent-study')).toHaveLength(0);
});

it('lets its owner rename it, share it and delete it', async () => {
  const { router } = await open({
    'PATCH /api/teams/t1': undefined,
    'DELETE /api/teams/t1': refuse(409, 'In use'),
  });
  await press(one('[role="tab"]', 'Settings'));
  await fill('Team name', ' Better readers ');
  await press('Save changes');
  await press('Access');
  await press(one('input[value="private"]'));
  await press('Save changes');
  expect(sent('PATCH', '/api/teams/t1').map((r) => r.body)).toEqual([
    { name: 'Better readers', description: 'Reads the literature.' },
    { visibility: 'private' },
  ]);
  const confirm = vi.fn(() => false);
  vi.stubGlobal('confirm', confirm);
  await press('Delete Team');
  expect(sent('DELETE', '/api/teams/t1')).toHaveLength(0);
  confirm.mockReturnValue(true);
  await press('Delete Team');
  expect(page()).toContain('In use');
  answer({ 'DELETE /api/teams/t1': undefined });
  await press('Delete Team');
  expect(router.currentRoute.value.path).toBe('/teams');
});

it('does not let anyone else change it, nor anyone a built-in Team', async () => {
  await open({ 'GET /api/teams/t1': detail({ uploaded_by: 'u2' }) });
  await press(one('[role="tab"]', 'Settings'));
  expect(field('Team name').readOnly).toBe(true);
  expect(page()).toContain('Shared by a workspace member');
  expect(allOf('button', /Delete Team|Save changes/)).toHaveLength(0);
  closeLab();
  await open({ 'GET /api/teams': [team({ source: 'shipped', added: false })] });
  expect(allOf('button', /Delete Team|Add Team/)).toHaveLength(0);
  expect(page()).toContain('All built-in teams start with Claude Code');
});

it('leaves a turned-off Team out of the list and still opens its page', async () => {
  const off = team({ id: 't2', name: 'Grounding Team', source: 'shipped', turned_off: true });
  const { router } = await openLab('/teams', {
    'GET /api/teams': [team(), off],
    'GET /api/teams/t2': detail({ id: 't2', uploaded_by: null }),
  });
  expect(allOf('.team-table tbody tr').map((el) => el.textContent)).toEqual([
    expect.stringContaining('Readers'),
  ]);
  await router.push('/teams/t2');
  await settle();
  expect(one('h1').textContent).toBeTruthy();
  expect(allOf('button', /New study|Add Team|Delete Team/)).toHaveLength(0);
});

it('counts every Team as on when the server does not say', async () => {
  await openLab('/teams', {
    'GET /api/teams': [team(), team({ id: 't2', name: 'Grounding Team', source: 'shipped' })],
  });
  expect(allOf('.team-table tbody tr')).toHaveLength(2);
});

it('says when a Team cannot be read', async () => {
  await open({ 'GET /api/teams/t1': refuse(404, 'No such Team') });
  expect(page()).toContain('No such Team');
  answer({ 'GET /api/teams/t1': detail() });
  await press('Retry Team');
  expect(one('h1').textContent).toContain('Readers');
});

const fresh = async (more = {}) => {
  const lab = await openLab('/teams/new', {
    'GET /api/agents': [
      agent(),
      agent({ id: 'a2', name: 'Private', visibility: 'private', owner_id: 'u2' }),
    ],
    'GET /api/skills': [skill('review')],
    'GET /api/teams/t1': detail(),
    'GET /api/connectors': [{ name: 'pubmed', title: 'PubMed' }],
    'GET /api/mcp-servers': [{ id: 'm1', name: 'lims' }],
    'GET /api/agents/a1/customize': { skills: [], connectors: [], teams: [], team_member: false },
    'POST /api/teams': { id: 't1' },
    ...more,
  });
  await fill('Team name', 'Sleepers');
  await fill('Leader agent', 'a1');
  await fill('Leader role', 'Decides');
  await fill('Auditor agent', 'a1');
  await fill('Auditor role', 'Checks');
  await fill('Member name', 'scout');
  await fill('Member agent', 'a1');
  await fill('Member role', 'Looks');
  return lab;
};
const create = () => one<HTMLButtonElement>('.team-form footer button', 'Create Team');

it('creates a Team from its leader, auditor and members', async () => {
  const { router } = await fresh();
  // Someone else's private agent is not offered.
  expect(allOf('[aria-label="Leader agent"] option').map((el) => el.textContent)).toEqual([
    'Choose an agent',
    'Reader',
  ]);
  await fill('Add skill', 'review');
  await fill('Add connector', 'url');
  await fill('Connector name', 'papers');
  await fill('Connector URL', 'http://papers.test');
  expect(page()).toContain('An https URL is required');
  expect(create().title).toBe("Check scout's connectors.");
  await fill('Connector URL', 'https://papers.test/mcp');
  await press("+ This Team's own criterion");
  await fill('Criterion 1', ' Cites a trial ');
  await press(create());
  expect(sent('POST', '/api/teams')[0]!.body).toEqual({
    name: 'Sleepers',
    description: '',
    domain: '',
    stage: '',
    steps: 12,
    criteria: ['Cites a trial'],
    leader: { name: 'leader', role: 'Decides', agent_id: 'a1', skills: [], connectors: [] },
    auditor: { name: 'auditor', role: 'Checks', agent_id: 'a1', skills: [], connectors: [] },
    members: [
      {
        name: 'scout',
        role: 'Looks',
        agent_id: 'a1',
        skills: ['review'],
        connectors: [{ name: 'papers', url: 'https://papers.test/mcp' }],
      },
    ],
  });
  expect(router.currentRoute.value.path).toBe('/teams/t1');
});

it('refuses a command given as a path and an environment that holds a secret', async () => {
  await fresh();
  await fill('Add connector', 'command');
  await fill('Connector name', 'tool');
  await fill('Connector command', '/usr/bin/tool');
  expect(page()).toContain('Name a program, not a path');
  await fill('Connector command', 'tool --stdio');
  await fill('Connector environment', 'API_TOKEN=abc');
  expect(page()).toContain('An environment name looks like a secret');
  expect(create().disabled).toBe(true);
  await fill('Connector environment', 'MODE=fast=1');
  await press(create());
  expect(sent('POST', '/api/teams')[0]!.body.members[0].connectors).toEqual([
    { name: 'tool', command: ['tool', '--stdio'], env: { MODE: 'fast=1' } },
  ]);
});

it.each([
  ['Scout One', 'A member name is lowercase letters, digits and hyphens.'],
  ['leader', 'The member name leader is used twice.'],
])('refuses the member name %s', async (name, problem) => {
  await fresh();
  await fill('Member name', name);
  expect(create().title).toBe(problem);
  expect(create().disabled).toBe(true);
});

it('has no auditor or criteria in a proof Team, and keeps the form when refused', async () => {
  await fresh({ 'POST /api/teams': refuse(400, 'Name taken') });
  await fill('Built for', 'proof');
  expect(page()).toContain('Lean checks a proof, so this Team has no auditor.');
  await press(create());
  const { body } = sent('POST', '/api/teams')[0]!;
  expect(body.auditor).toBeUndefined();
  expect(body.criteria).toEqual([]);
  expect(page()).toContain('Name taken');
  expect(field('Team name').value).toBe('Sleepers');
});

const owned = (skills: string[]) => ({ skills, connectors: [], teams: [], team_member: false });
const chips = () => allOf('[aria-label^="Remove skill"]').map((el) => el.textContent!.trim());
const twoAgents = {
  'GET /api/agents': [agent(), agent({ id: 'a3', name: 'Counter' })],
  'GET /api/skills': [skill('review'), skill('stats'), skill('plots')],
  'GET /api/agents/a1/customize': owned(['review']),
  'GET /api/agents/a3/customize': owned(['stats']),
};

it('gives a member the skills of the agent chosen for it', async () => {
  await fresh(twoAgents);
  expect(chips()).toEqual(['review ×']);
  await press(create());
  expect(sent('POST', '/api/teams')[0]!.body.members[0].skills).toEqual(['review']);
});

it('swaps the agent’s skills with the agent and keeps the ones added by hand', async () => {
  await fresh(twoAgents);
  await fill('Add skill', 'plots');
  await fill('Member agent', 'a3');
  expect(chips()).toEqual(['plots ×', 'stats ×']);
});

it('takes a Team agent’s skills from its Team and names those the library lacks', async () => {
  await fresh({
    ...twoAgents,
    'GET /api/agents/a1/customize': {
      ...owned([]),
      teams: [{ skills: ['review', 'evidence-brief'] }],
      team_member: true,
    },
  });
  expect(chips()).toEqual(['review ×']);
  expect(one('.team-member [role="status"]').textContent).toContain(
    'Not in the skill library, so not added: evidence-brief',
  );
  expect(create().disabled).toBe(false);
});

it('waits for the skills of the agent chosen last', async () => {
  let late!: (value: unknown) => void;
  await fresh({
    ...twoAgents,
    'GET /api/agents/a1/customize': () => new Promise((resolve) => (late = resolve)),
  });
  expect(create().title).toBe("Loading scout's skills…");
  await fill('Member agent', 'a3');
  late(owned(['review']));
  await settle();
  expect(chips()).toEqual(['stats ×']);
  expect(create().disabled).toBe(false);
});

it('says when the agent’s skills cannot be read and still lets the Team be created', async () => {
  await fresh({ ...twoAgents, 'GET /api/agents/a1/customize': refuse(500, 'Down') });
  expect(one('.team-member [role="status"]').textContent).toContain(
    "Could not load this agent's skills",
  );
  expect(chips()).toEqual([]);
  expect(create().disabled).toBe(false);
});

it('copies the skills once when an agent is chosen again before they load', async () => {
  const late: ((value: unknown) => void)[] = [];
  await fresh({
    ...twoAgents,
    'GET /api/agents/a1/customize': () => new Promise((resolve) => late.push(resolve)),
  });
  await fill('Member agent', 'a3');
  await fill('Member agent', 'a1');
  expect(late).toHaveLength(2);
  for (const done of late) {
    done(owned(['review']));
    await settle();
  }
  expect(chips()).toEqual(['review ×']);
  await fill('Member agent', 'a3');
  expect(chips()).toEqual(['stats ×']);
});
