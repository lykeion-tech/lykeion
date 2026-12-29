// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import {
  agent,
  answer,
  button,
  closeLab,
  field,
  fill,
  openLab,
  page,
  press,
  refuse,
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
  expect(request!.body).toMatchObject({ name: 'Scout', harness: 'claude', visibility: 'workspace' });
  expect(request!.body).not.toHaveProperty('skills');
  expect(request!.body).not.toHaveProperty('connectors');
});

it('sends both choices when one changes', async () => {
  await open();
  await press('Skills None yet');
  expect(button('Skills None yet').getAttribute('aria-expanded')).toBe('true');
  await press(field('paper-search'));
  button('Skills paper-search');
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
