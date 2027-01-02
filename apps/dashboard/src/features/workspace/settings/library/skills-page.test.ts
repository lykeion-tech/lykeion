// @vitest-environment happy-dom
import { createHash } from 'node:crypto';
import { afterEach, expect, it } from 'vitest';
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
  runtime,
  sent,
  settle,
} from '../../../../../../../tests/lab';

afterEach(closeLab);
const sha = (text: string) => createHash('sha256').update(text).digest('hex');
const skill = (over = {}) => ({
  policy_enabled: true,
  policy_revision: 1,
  id: 's1',
  name: 'review-helper',
  domain: 'general',
  description: 'Reviews a paper',
  origin: 'imported',
  revision: 3,
  created_by: 'u1',
  source: { kind: 'upload', location: '' },
  contains_scripts: true,
  editable: true,
  ...over,
});
const detail = (over = {}) => ({
  ...skill(),
  content: '---\nname: review-helper\n---\n# How to review',
  licence: 'MIT',
  files: [
    { path: 'scripts/check.py', size: 16, sha256: sha('print("checked")'), binary: false },
    { path: 'SKILL.md', size: 20, sha256: 'bb', binary: false },
    { path: 'data/model.bin', size: 16, sha256: sha('print("checked")'), binary: true },
  ],
  ...over,
});
const open = (more = {}) =>
  openLab('/settings/skills', {
    'GET /api/skills': [skill()],
    'GET /api/skills/s1': detail(),
    'GET /api/skills/s1/files': new Response('print("checked")'),
    ...more,
  });

it('shows where a skill came from and lets its files be read', async () => {
  await open();
  await press(/review-helper/);
  expect(page()).toContain('Contains scripts');
  expect(page()).toContain('MIT');
  expect(page()).toContain('How to review');
  expect(page()).not.toContain('name: review-helper');
  await press('Files');
  expect(allOf('[aria-label="Skill files"] > *').map((el) => el.textContent!.trim())).toEqual([
    'SKILL.md',
    'data/',
    'model.bin',
    'scripts/',
    'check.py',
  ]);
  await press('scripts/check.py');
  expect(sent('GET', '/api/skills/s1/files').at(-1)!.query.get('path')).toBe('scripts/check.py');
  await expect.poll(page, { timeout: 8000 }).toContain('checked');
  await press('data/model.bin');
  expect(page()).toContain(`16 bytes · SHA256 ${sha('print("checked")')}`);
});

it('edits a skill against the revision it was read at', async () => {
  await open({ 'PATCH /api/skills/s1': detail({ revision: 4, content: 'New text' }) });
  await press(/review-helper/);
  await press('Edit');
  expect(button('Save changes').disabled).toBe(true);
  await fill('SKILL.md', 'New text');
  answer({ 'GET /api/skills/s1': detail({ revision: 4, content: 'New text' }) });
  await press('Save changes');
  expect(sent('PATCH', '/api/skills/s1')[0]!.body).toEqual({ revision: 3, content: 'New text' });
  expect(allOf('textarea')).toHaveLength(0);
});

it('keeps the draft when someone else saved first', async () => {
  await open({ 'PATCH /api/skills/s1': refuse(409, 'The skill changed. Reload it.') });
  await press(/review-helper/);
  await press('Edit');
  await fill('SKILL.md', 'My text');
  answer({ 'GET /api/skills/s1': detail({ revision: 5, content: 'Their text' }) });
  await press('Save changes');
  expect(page()).toContain('The skill changed. Reload it.');
  expect(page()).toContain('Your draft is preserved.');
  expect(field('SKILL.md').value).toBe('My text');
});

it('deletes a skill only after asking, and says when it could not', async () => {
  await open({ 'DELETE /api/skills/s1': refuse(403, 'Only its importer may delete it.') });
  await press(/review-helper/);
  await press('Delete skill');
  expect(page()).toContain('Delete review-helper?');
  await press('Keep skill');
  expect(sent('DELETE', '/api/skills/s1')).toHaveLength(0);
  await press('Delete skill');
  await press(one('.delete-actions button', 'Delete skill'));
  expect(sent('DELETE', '/api/skills/s1')[0]!.body).toEqual({ revision: 3 });
  expect(page()).toContain('Only its importer may delete it.');
});

it('does not offer to change a bundled skill', async () => {
  await open({
    'GET /api/skills': [skill({ origin: 'bundled', editable: false })],
    'GET /api/skills/s1': detail({ origin: 'bundled', editable: false }),
  });
  if (!hasButton(/review-helper/))
    await press(allOf('button, summary', /general|bundled|k-dense/i)[0]!);
  await press(/review-helper/);
  expect(page()).toContain('Bundled skills are read-only.');
  expect(hasButton('Edit')).toBe(false);
  expect(hasButton('Delete skill')).toBe(false);
});

const add = async (method: RegExp, more = {}) => {
  await open(more);
  await press(/^(Add|New) ?skill|^Add$/i);
  await press(method);
};

it('creates a skill by hand', async () => {
  await add(/^Create manually/, {
    'POST /api/skills': detail({ id: 's2' }),
    'GET /api/skills/s2': detail({ id: 's2' }),
  });
  expect(button('Create skill').disabled).toBe(true);
  await fill(one('dialog input', 'Name'), ' stats ');
  await fill('Description', 'Checks statistics');
  await press('Create skill');
  expect(sent('POST', '/api/skills')[0]!.body).toEqual({
    name: 'stats',
    description: 'Checks statistics',
  });
});

it('imports from an address and keeps it when the server refuses', async () => {
  await add(/^Import from URL/, { 'POST /api/skills/import': refuse(422, 'No SKILL.md there.') });
  await fill('Skill URL', ' https://example.test/skill ');
  await press('Import');
  expect(sent('POST', '/api/skills/import')[0]!.body).toEqual({
    url: 'https://example.test/skill',
  });
  expect(page()).toContain('No SKILL.md there.');
  expect(field('Skill URL').value).toContain('https://example.test/skill');
  await press('Back to methods');
  expect(page()).toContain('Choose how to add a skill.');
});

it('imports an archive or a folder from the computer', async () => {
  await add(/^Import from local/, {
    'POST /api/skills/import': detail({ id: 's2' }),
    'GET /api/skills/s2': detail({ id: 's2' }),
  });
  const choose = async (selector: string, files: File[]) => {
    const input = one<HTMLInputElement>(selector);
    Object.defineProperty(input, 'files', { value: files, configurable: true });
    input.dispatchEvent(new Event('change'));
    await settle();
  };
  await choose('[data-archive]', [new File(['zip'], 'stats.skill')]);
  expect(page()).toContain('1 archive selected');
  const script = new File(['x'], 'run.py');
  Object.defineProperty(script, 'webkitRelativePath', { value: 'stats/scripts/run.py' });
  const text = new File(['x'], 'SKILL.md');
  Object.defineProperty(text, 'webkitRelativePath', { value: 'stats/SKILL.md' });
  await choose('[data-folder]', [text, script]);
  expect(page()).toContain('2 files selected');
  expect(page()).toContain('Contains scripts');
  await press('Import');
  expect(sent('POST', '/api/skills/import')[0]!.body).toBeInstanceOf(FormData);
});

const request = (over = {}) => ({
  workspace_id: 'w1',
  id: 'q1',
  runtime_id: 'r1',
  owner_id: 'u1',
  daemon_id: 'd1',
  operation: 'list',
  keys: [],
  status: 'completed',
  acquisition_id: null,
  expires_at: '',
  acquired_at: null,
  completed_at: null,
  result_blob_key: '',
  error: '',
  created_at: '',
  result: {
    skills: [
      {
        key: 'one',
        name: 'alpha',
        description: 'First',
        source_path: '~/.claude/skills/alpha',
        provider: 'claude',
        root: 'provider',
        file_count: 2,
      },
      {
        key: 'two',
        name: 'beta',
        description: 'Second',
        source_path: '~/.claude/skills/beta',
        provider: 'claude',
        root: 'provider',
        file_count: 1,
      },
    ],
  },
  ...over,
});

it("copies chosen skills from the person's own machine", async () => {
  await add(/^Copy from runtime/, {
    'GET /api/runtimes': [
      runtime(),
      runtime({ id: 'r2', device_name: "Ben's PC", owner_id: 'u2' }),
    ],
    'POST /api/runtimes/r1/local-skills': request({ status: 'pending' }),
    'GET /api/runtimes/r1/local-skills/q1': request(),
    'POST /api/runtimes/r1/local-skills/import': request({
      id: 'q2',
      operation: 'import',
      status: 'pending',
    }),
    'GET /api/runtimes/r1/local-skills/import/q2': request({
      id: 'q2',
      operation: 'import',
      keys: ['one', 'two'],
      result: {
        items: [
          { key: 'one', status: 'imported', skill_id: 's9' },
          { key: 'two', status: 'conflict', error: 'Already here' },
        ],
      },
    }),
  });
  expect(one('select', 'Runtime').textContent).not.toContain("Ben's PC");
  await fill(one('select', 'Runtime'), 'r1');
  await fill('Search local skills', 'bet');
  expect(page()).toContain('beta');
  expect(allOf('.runtime-row strong').map((el) => el.textContent)).toEqual(['beta']);
  await fill('Search local skills', '');
  await press(one('input[type="checkbox"]', /Select all/));
  await press('Import to workspace');
  expect(sent('POST', '/api/runtimes/r1/local-skills/import')[0]!.body).toEqual({
    keys: ['one', 'two'],
  });
  expect(page()).toContain('alpha · Imported');
  expect(page()).toContain('beta · conflict · Already here');
  await press('Done');
  expect(allOf('dialog.add-skill-modal')).toHaveLength(0);
});

it('explains why a machine could not list its skills', async () => {
  await add(/^Copy from runtime/, {
    'POST /api/runtimes/r1/local-skills': request({ status: 'pending' }),
    'GET /api/runtimes/r1/local-skills/q1': request({ status: 'timeout', result: {} }),
  });
  await fill(one('select', 'Runtime'), 'r1');
  expect(page()).toContain('Runtime request timeout.');
});

it('limits the manual skill description and counts Unicode characters', async () => {
  await add(/^Create manually/, {
    'POST /api/skills': detail({ id: 's2' }),
    'GET /api/skills/s2': detail({ id: 's2' }),
  });
  expect(field('Description').hasAttribute('maxlength')).toBe(false);
  expect(page()).toContain('0 / 1024 characters');
  await fill(one('dialog input', 'Name'), 'stats');
  const exact = '😀'.repeat(1024);
  await fill('Description', exact);
  expect(page()).toContain('1024 / 1024 characters');
  expect(field('Description').getAttribute('aria-describedby')).toBe('skill-description-count');
  await press('Create skill');
  expect(sent('POST', '/api/skills')[0]!.body).toEqual({ name: 'stats', description: exact });
});

it.each(['😀', '𠮷'])(
  'blocks a manual skill description over 1024 astral characters (%s)',
  async (char) => {
    const exact = char.repeat(1024);
    await add(/^Create manually/, {
      'POST /api/skills': detail({ id: 's2' }),
      'GET /api/skills/s2': detail({ id: 's2' }),
    });
    await fill(one('dialog input', 'Name'), 'stats');
    await fill('Description', exact + char);
    expect(field('Description').hasAttribute('maxlength')).toBe(false);
    expect(field('Description').value).toBe(exact + char);
    expect(page()).toContain('1025 / 1024 characters');
    expect(one('[role="alert"]').textContent).toContain(
      'Description must be at most 1024 characters.',
    );
    expect(field('Description').getAttribute('aria-invalid')).toBe('true');
    expect(button('Create skill').disabled).toBe(true);
    button('Create skill').click();
    await settle();
    expect(sent('POST', '/api/skills')).toHaveLength(0);

    await fill('Description', exact);
    expect(page()).toContain('1024 / 1024 characters');
    expect(page()).not.toContain('Description must be at most 1024 characters.');
    expect(field('Description').getAttribute('aria-invalid')).toBe('false');
    expect(button('Create skill').disabled).toBe(false);
    await press('Create skill');
    expect(sent('POST', '/api/skills')[0]!.body).toEqual({ name: 'stats', description: exact });
  },
);

it.each([
  [
    'hidden\u202etext',
    'invalid skill: description contains a Unicode format or bidirectional control character (U+202E)',
  ],
])('shows why the server refused a skill description (%#)', async (description, message) => {
  await add(/^Create manually/, { 'POST /api/skills': refuse(400, message) });
  await fill(one('dialog input', 'Name'), 'stats');
  await fill('Description', description);
  await press('Create skill');
  expect(page()).toContain(message);
  expect(one('[role="alert"]').textContent).toContain(message);
  expect(field('Description').value).toBe(description);
  expect(button('Create skill').disabled).toBe(false);
});
