// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import {
  agent,
  answer,
  button,
  closeLab,
  field,
  fill,
  hasButton,
  me,
  one,
  openLab,
  page,
  press,
  refuse,
  runtime,
  sent,
} from '../../../../../tests/lab';

afterEach(closeLab);

const libraries = {
  'GET /api/skills': [
    { id: 's1', name: 'paper-search' },
    { id: 's2', name: 'citation-check' },
  ],
  'GET /api/connectors': [{ name: 'ensembl' }, { name: 'uniprot' }],
  'GET /api/mcp-servers': [{ id: 'm1', name: 'lab-notes' }],
};
const every = [
  { name: 'ensembl', catalogue: 'ensembl' },
  { name: 'lab-notes', workspace: 'm1' },
  { name: 'uniprot', catalogue: 'uniprot' },
];
const open = async (more = {}) => {
  await openLab('/agents/new', {
    ...libraries,
    'POST /api/agents': agent({ id: 'new' }),
    'GET /api/agents/new': agent({ id: 'new' }),
    ...more,
  });
  await fill('Agent name', 'Scout');
};

it('creates an agent as before when Customize is left alone', async () => {
  await open();
  button('Skills None yet');
  button('Connectors All connectors');
  await press('Create');
  const [request] = sent('POST', '/api/agents');
  expect(request!.body).toMatchObject({
    name: 'Scout',
    harness: 'claude',
    visibility: 'workspace',
  });
  expect(request!.body).not.toHaveProperty('skills');
  expect(request!.body).not.toHaveProperty('connectors');
});

it('sends both choices when one changes', async () => {
  await open();
  await press('Skills None yet');
  expect(button('Skills None yet').getAttribute('aria-expanded')).toBe('true');
  await press(field('paper-search'));
  button('Skills paper-search');
  button('Connectors All 3 current connectors');
  expect(page()).toContain('Connectors added later are not included.');
  await press('Create');
  expect(sent('POST', '/api/agents')[0]!.body).toMatchObject({
    skills: ['paper-search'],
    connectors: every,
  });
});

it('removes a connector', async () => {
  await open();
  await press('Connectors All connectors');
  await press(field('uniprot'));
  button('Connectors ensembl, lab-notes');
  await press('Create');
  expect(sent('POST', '/api/agents')[0]!.body).toMatchObject({
    skills: [],
    connectors: every.slice(0, 2),
  });
});

it('offers Retry when a library cannot load, and still creates the agent', async () => {
  await open({ 'GET /api/skills': refuse(500, 'down') });
  expect(page()).toContain('Could not load skills and connectors.');
  expect(button(/^Skills/).disabled).toBe(true);
  expect(button(/^Connectors/).disabled).toBe(true);
  answer(libraries);
  await press('Retry');
  expect(page()).not.toContain('Could not load skills and connectors.');
  expect(button('Skills None yet').disabled).toBe(false);
  answer({ 'GET /api/skills': refuse(500, 'down') });
  await press('Create');
  expect(sent('POST', '/api/agents')[0]!.body).not.toHaveProperty('skills');
});

it('keeps the draft when the server refuses', async () => {
  await open({ 'POST /api/agents': refuse(409, 'a live agent already has this name') });
  await press('Skills None yet');
  await press(field('citation-check'));
  await press('Create');
  expect(page()).toContain('a live agent already has this name');
  expect(field('Agent name').value).toBe('Scout');
  button('Skills citation-check');
});

it('counts every connector as no choice once all are ticked again', async () => {
  await open();
  await press('Connectors All connectors');
  await press(field('uniprot'));
  await press(field('uniprot'));
  button('Connectors All connectors');
  await press('Create');
  expect(sent('POST', '/api/agents')[0]!.body).not.toHaveProperty('connectors');
});

it('names the lab connectors it leaves out because their name is in use', async () => {
  await open({
    'GET /api/mcp-servers': [
      { id: 'm1', name: 'lab-notes' },
      { id: 'm2', name: 'UniProt' },
      { id: 'm3', name: 'Sources' },
    ],
  });
  expect(page()).not.toContain('Not included');
  await press('Skills None yet');
  await press(field('paper-search'));
  button('Connectors All 3 current connectors');
  expect(page()).toContain('Not included, because their name is already in use: UniProt, Sources.');
  await press('Create');
  expect(sent('POST', '/api/agents')[0]!.body).toMatchObject({ connectors: every });
});

it('opens the new agent without waiting for the list to reload', async () => {
  await open();
  answer({ 'GET /api/agents': () => new Promise(() => {}) });
  await press('Create');
  expect(page()).not.toContain('Create a new AI agent for your workspace.');
});

it('refuses the name of an agent that is turned off, before sending', async () => {
  await open({ 'GET /api/agents': [agent({ name: 'Scout', turned_off: true })] });
  await press('Create');
  expect(page()).toContain('An agent with this name already exists.');
  expect(sent('POST', '/api/agents')).toEqual([]);
});

const openCode = (models: { value: string; label: string }[]) => ({
  'GET /api/runtimes': [runtime({ harness: 'opencode', status: 'online', models })],
});
const zen = { value: 'opencode/big-pickle', label: 'OpenCode Zen/Big Pickle' };

it('adds an OpenRouter key from the model list and keeps the agent being written', async () => {
  await open({ ...openCode([zen]), 'PUT /api/me/openrouter-key': refuse(400, 'not a key') });
  await press(/^Model:/);
  expect(page()).not.toContain('OpenRouter');
  await press(/^Model:/);
  await press(/^Harness:/);
  await press('OpenCode');
  await press(/^Model:/);
  await press(/^Add an OpenRouter key/);
  await fill('OpenRouter key', ' sk-or-secret ');
  await press(one('[aria-label="Add an OpenRouter key"] button', 'Save key'));
  expect(page()).toContain('not a key');
  answer({
    'PUT /api/me/openrouter-key': undefined,
    'GET /api/me': { ...me, openrouter_key_set: true },
  });
  await press(one('[aria-label="Add an OpenRouter key"] button', 'Save key'));
  expect(sent('PUT', '/api/me/openrouter-key').at(-1)!.body).toEqual({ key: 'sk-or-secret' });
  expect(document.querySelector('[aria-label="Add an OpenRouter key"]')).toBeNull();
  expect((field('Agent name') as HTMLInputElement).value).toBe('Scout');
  await press(/^Model:/);
  expect(page()).toContain('Big Pickle');
  expect(hasButton(/^Add an OpenRouter key/)).toBe(false);
});

it.each([
  ['OpenRouter models are there already', [{ value: 'openrouter/a/b', label: 'B' }], false],
  ['the server keeps no OpenRouter key', [zen], undefined],
])('offers no OpenRouter key when %s', async (_, models, openrouter_key_set) => {
  await open({ ...openCode(models), 'GET /api/me': { ...me, openrouter_key_set } });
  await press(/^Harness:/);
  await press('OpenCode');
  await press(/^Model:/);
  expect(page()).toContain(models[0]!.label.split('/').at(-1));
  expect(hasButton(/^Add an OpenRouter key/)).toBe(false);
});
