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
  one,
  openLab,
  page,
  press,
  refuse,
  sent,
  workspace,
} from '../../../../../tests/lab';

afterEach(closeLab);
const at = '2026-12-01T09:00:00Z';
const server = (over = {}) => ({
  id: 'm1',
  workspace_id: 'w1',
  name: 'lab-search',
  transport: 'url',
  created_by: 'u2',
  created_at: at,
  updated_at: at,
  enabled: true,
  revision: 3,
  ...over,
});
const catalogue = [
  {
    name: 'ChEMBL',
    domain: 'Chemistry',
    purpose: 'Bioactive molecules.',
    tier: 'Open',
    terms: 'https://terms.test/',
  },
];
const open = (more = {}) =>
  openLab('/settings/connectors', {
    'GET /api/connectors': catalogue,
    'GET /api/mcp-servers': [server()],
    ...more,
  });
const save = (name = 'Add connector') =>
  one<HTMLButtonElement>('.add-connector footer .primary', name);
const why = () => save().title;
const rows = () => allOf('.connector-row').map((el) => el.getAttribute('aria-label'));

it('lists built-in and custom connectors, but not those a plugin manages', async () => {
  await open({
    'GET /api/mcp-servers': [server(), server({ id: 'm2', name: 'slack', plugin_slug: 'slack' })],
  });
  expect(rows()).toEqual(['ChEMBL', 'lab-search', 'OpenAlex']);
  await fill('Search connectors', 'molecules');
  expect(rows()).toEqual(['ChEMBL']);
  await press('ChEMBL');
  expect(page()).toContain('Lykeion scientific catalogue');
  expect(one<HTMLAnchorElement>('a', /View source terms/).href).toBe('https://terms.test/');
  expect(hasButton('Edit connector')).toBe(false);
});

it('adds a remote server only once its address and headers are sound', async () => {
  await open({ 'POST /api/mcp-servers': refuse(409, 'That name is taken.') });
  await press('Add connector');
  expect(save().disabled).toBe(true);
  await fill('Name', 'my server');
  expect(why()).toMatch(/letters, digits/);
  await fill('Name', 'my-server');
  for (const address of ['', 'nonsense', 'http://mcp.test/mcp']) {
    await fill('MCP URL', address);
    expect(why()).toBe('An https MCP URL is required.');
  }
  await fill('MCP URL', 'https://mcp.test/mcp');
  await press('Add HTTP header');
  expect(why()).toBe('Name each row.');
  await fill('Header name 1', 'X-Lab');
  await fill('Header value 1', 'one');
  expect(field('Header value 1').type).toBe('password');
  await press('Add HTTP header');
  await fill('Header name 2', 'x-lab');
  expect(why()).toBe('Each row needs a unique name.');
  expect(save().disabled).toBe(true);
  await press('Remove header 2');
  await press(save());
  expect(sent('POST', '/api/mcp-servers')[0]!.body).toEqual({
    name: 'my-server',
    config: { url: 'https://mcp.test/mcp', headers: { 'X-Lab': 'one' } },
  });
  expect(one('.add-connector [role="alert"]').textContent).toBe('That name is taken.');
  expect(field('MCP URL').value).toBe('https://mcp.test/mcp');

  const made = server({ id: 'm3', name: 'my-server', created_by: 'u1' });
  answer({ 'POST /api/mcp-servers': made, 'GET /api/mcp-servers': [server(), made] });
  await press(save());
  expect(allOf('.add-connector')).toHaveLength(0);
  expect(one('.connector-detail').textContent).toMatch(/my-server.*Added byYou.*Remote URL/);
});

it('adds a command without letting a path or a secret through', async () => {
  const made = server({ id: 'm3', name: 'local', transport: 'command' });
  await open({ 'POST /api/mcp-servers': made });
  await press('Add connector');
  await fill('Name', 'local');
  await press('Command');
  for (const program of ['', '/bin/sh', '..']) {
    await fill(one('input', 'Command'), program);
    expect(why()).toBe('Name a program, not a path.');
  }
  await fill(one('input', 'Command'), 'npx');
  await press('Add argument');
  await fill('Argument 1', '-y');
  await press('Add argument');
  await fill('Argument 2', 'extra');
  await press('Remove argument 2');
  await press('Add environment variable');
  await fill('Variable name 1', 'API_TOKEN');
  expect(why()).toBe('An environment name looks like a secret.');
  await fill('Variable name 1', 'REGION');
  await fill('Variable value 1', 'eu');
  await press('Add environment variable');
  await press('Remove variable 2');
  await press(one('.confirmation input'));
  await press(save());
  expect(sent('POST', '/api/mcp-servers')[0]!.body).toEqual({
    name: 'local',
    config: { command: 'npx', args: ['-y'], env: { REGION: 'eu' }, keyless: true },
  });
});

it('edits against the revision on screen, asking for the private values again', async () => {
  await open({ 'PUT /api/mcp-servers/m1': server({ revision: 4 }) });
  await press('lab-search');
  expect(one('.connector-detail').textContent).toContain('Added byBen');
  await press('Edit connector');
  expect(page()).toContain('Enter the full configuration again; saved values are private.');
  expect(field('Name').value).toBe('lab-search');
  expect(field('MCP URL').value).toBe('');
  await fill('MCP URL', 'https://new.test/mcp');
  await press(save('Save connector'));
  expect(sent('PUT', '/api/mcp-servers/m1')[0]!.body).toEqual({
    name: 'lab-search',
    config: { url: 'https://new.test/mcp', headers: {} },
    revision: 3,
  });
});

it('lets a member read connectors but not add or edit them', async () => {
  await open({ 'GET /api/workspaces': [{ ...workspace, role: 'member' }] });
  expect(hasButton('Add connector')).toBe(false);
  await press('lab-search');
  expect(page()).toContain('Added to this workspace');
  expect(hasButton('Edit connector')).toBe(false);
});

it('keeps the draft but stops the save when access is lost halfway', async () => {
  await open({ 'POST /api/mcp-servers': refuse(403, 'Only an admin can do that.') });
  await press('Add connector');
  await fill('Name', 'mine');
  await fill('MCP URL', 'https://mcp.test/mcp');
  answer({ 'GET /api/workspaces': [{ ...workspace, role: 'member' }] });
  await press(save());
  expect(page()).toContain('Only workspace owners and admins can add custom connectors.');
  expect(field('MCP URL').value).toBe('https://mcp.test/mcp');
  expect(save().disabled).toBe(true);
});

it('says when connectors cannot be loaded, and tries again', async () => {
  await open({ 'GET /api/connectors': refuse(500, 'Database is busy') });
  expect(page()).toContain('Database is busy');
  answer({ 'GET /api/connectors': catalogue });
  await press('Try again');
  await vi.waitFor(() => expect(button('ChEMBL')).toBeTruthy());
});
