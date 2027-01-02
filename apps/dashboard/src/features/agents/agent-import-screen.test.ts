// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { nextTick } from 'vue';
import {
  agent,
  allOf,
  answer,
  button,
  closeLab,
  field,
  fill,
  hasButton,
  key,
  openLab,
  page,
  press,
  refuse,
  runtime,
  sent,
  settle,
  type Answers,
  type LabRequest,
} from '../../../../../tests/lab';
import type { AgentFile } from '../../api/types';

afterEach(closeLab);

const scout: AgentFile = {
  name: 'scout',
  description: 'Reads papers.\nThen reports.',
  instructions: 'Read closely.',
  model: '',
  skills: [],
  connectors: [],
  left_out: [],
  prompt_missing: false,
};
const listed = [
  {
    key: '0/broken.md',
    name: 'broken.md',
    description: '',
    source_path: '~/.claude/agents/broken.md',
    error: 'This file could not be read (line 2).',
  },
  {
    key: '0/scout.md',
    name: 'scout',
    description: 'Reads papers.',
    source_path: '~/.claude/agents/scout.md',
  },
];
const done = (operation: string, result: object) => ({
  id: operation,
  runtime_id: 'r1',
  operation,
  status: 'completed',
  error: '',
  result,
});
const mac = (more = {}) => runtime({ agent_import: true, ...more });
const base: Answers = {
  'GET /api/runtimes': [mac()],
  'GET /api/skills': [{ id: 's1', name: 'paper-search' }],
  'GET /api/connectors': [{ name: 'ensembl' }],
  'GET /api/mcp-servers': [],
  'POST /api/runtimes/r1/local-agents': done('agents', {
    agents: listed,
    folders: ['~/.claude/agents'],
  }),
  'POST /api/runtimes/r1/local-agents/read': done('agent', { agent: scout }),
  'POST /api/agents': agent({ id: 'a9' }),
  'GET /api/agents/a9': agent({ id: 'a9' }),
};
const dialog = () => document.querySelector('dialog')?.getAttribute('aria-label') ?? null;
const newAgent = () => button('New agent');
async function openImport(more: Answers = {}) {
  await openLab('/agents', { ...base, ...more });
  await press('New agent');
  await press(/^Import agent/);
}
const computer = (id = 'r1') => fill('Import from', id);
async function chooseFile(name: string, content: BlobPart = 'text') {
  const input = document.querySelector<HTMLInputElement>('input[type="file"]')!;
  Object.defineProperty(input, 'files', { value: [new File([content], name)], configurable: true });
  input.dispatchEvent(new Event('change', { bubbles: true }));
  await settle();
}
async function openForm(file: Partial<AgentFile> = {}, more: Answers = {}) {
  await openImport({
    'POST /api/runtimes/r1/local-agents/read': done('agent', { agent: { ...scout, ...file } }),
    ...more,
  });
  await computer();
  await press(field(/^scout/));
  await press('Continue');
}
async function chooseStage(name = 'Grounding') {
  await press(/^Stage: /);
  await press(name);
}

describe('New agent menu', () => {
  it('works from the keyboard and closes like the Filter menu', async () => {
    await openLab('/agents', base);
    expect(newAgent().getAttribute('aria-haspopup')).toBe('menu');
    expect(newAgent().getAttribute('aria-expanded')).toBe('false');
    await press('New agent');
    expect(newAgent().getAttribute('aria-expanded')).toBe('true');
    const items = () => allOf('[role="menuitem"]');
    expect(items().map((i) => i.textContent)).toEqual([
      'Create agentStart from an empty form',
      'Import agentFrom Claude Code, Codex and others',
    ]);
    expect(document.activeElement).toBe(items()[0]);
    for (const [name, at] of [
      ['ArrowDown', 1],
      ['ArrowDown', 0],
      ['ArrowUp', 1],
      ['Home', 0],
      ['End', 1],
    ] as const) {
      await key(document.activeElement as HTMLElement, name);
      expect(document.activeElement).toBe(items()[at]);
    }
    await key(document.activeElement as HTMLElement, 'Escape');
    expect(items()).toEqual([]);
    expect(document.activeElement).toBe(newAgent());
    await press('New agent');
    document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }));
    await settle();
    expect(items()).toEqual([]);
  });

  it('opens either screen and gives focus back when it closes', async () => {
    await openLab('/agents', base);
    for (const [item, title] of [
      [/^Create agent/, 'Create Agent'],
      [/^Import agent/, 'Import Agent'],
    ] as const) {
      await press('New agent');
      await press(item);
      expect(dialog()).toBe(title);
      expect(allOf('[role="menuitem"]')).toEqual([]);
      await press('Close');
      expect(dialog()).toBeNull();
      expect(document.activeElement).toBe(newAgent());
    }
  });

  it('shows both choices on the empty page', async () => {
    await openLab('/agents', { ...base, 'GET /api/agents': [] });
    await press('Import agent');
    expect(dialog()).toBe('Import Agent');
    await press('Close');
    await press('Create agent');
    expect(dialog()).toBe('Create Agent');
  });
});

describe('import screen', () => {
  it("lists the person's own computers, without Hermes or Grok Build", async () => {
    await openImport({
      'GET /api/runtimes': [
        mac(),
        mac({ id: 'r2', harness: 'codex', status: 'offline' }),
        mac({ id: 'r3', harness: 'hermes' }),
        mac({ id: 'r5', harness: 'grok' }),
        mac({ id: 'r4', harness: 'codex', owner_id: 'u2', device_name: 'Other Mac' }),
      ],
    });
    const options = [...document.querySelectorAll<HTMLOptionElement>('dialog select option')];
    expect(options.map((o) => [o.text.trim(), o.disabled])).toEqual([
      ['Choose a computer', false],
      ['Lab Mac · Claude Code', false],
      ['Lab Mac · Codex · Offline', true],
    ]);
  });

  it.each([{ agent_import: false }, { agent_import: undefined }])(
    'asks for an update when the computer cannot list agents: %o',
    async (more) => {
      await openImport({ 'GET /api/runtimes': [mac(more)] });
      await computer();
      expect(page()).toContain('Update Lykeion on this computer to find its agents');
      expect(sent('POST', '/api/runtimes/r1/local-agents')).toEqual([]);
    },
  );

  it('still takes a file without a computer', async () => {
    await openImport({ 'GET /api/runtimes': [mac({ harness: 'hermes' })] });
    expect(page()).toContain('Connect a computer to find its agents');
    button('Choose an agent file');
  });

  it('says which agents need a file until one is chosen', async () => {
    await openImport();
    const shown = () => document.querySelector('.import-file small')?.textContent;
    expect(shown()).toBe('For agents kept in a project folder');
    await chooseFile('scout.md');
    expect(shown()).toBe('scout.md');
  });

  it('opens a menu only as wide as the computers in it', async () => {
    await openImport();
    document
      .querySelector<HTMLButtonElement>('[role="combobox"][aria-label="Import from"]')!
      .dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
    await nextTick();
    expect(document.querySelector<HTMLElement>('.select-picker-popup')!.style.width).toBe(
      'max-content',
    );
  });

  it('lists agents with their paths, and a broken one with its reason', async () => {
    await openImport();
    await computer();
    expect(page()).toContain('~/.claude/agents/scout.md');
    expect(page()).toContain('This file could not be read (line 2).');
    expect(field(/^broken/).disabled).toBe(true);
    expect(button('Continue').disabled).toBe(true);
    await press(field(/^scout/));
    await press('Continue');
    expect(sent('POST', '/api/runtimes/r1/local-agents/read')[0]!.body).toEqual({
      key: '0/scout.md',
    });
    expect(page()).toContain('From Claude Code: ~/.claude/agents/scout.md');
  });

  it('waits for the computer, names the folders it searched, and offers Retry on a timeout', async () => {
    await openImport({
      'POST /api/runtimes/r1/local-agents': { ...done('agents', {}), status: 'pending' },
      'GET /api/runtimes/r1/local-agents/agents': {
        ...done('agents', {}),
        status: 'timeout',
        error: 'runtime request timed out',
      },
    });
    await computer();
    expect(page()).toContain('Looking for agents');
    await vi.waitFor(() => expect(page()).toContain('This computer did not answer in time.'), 2000);
    answer({
      'POST /api/runtimes/r1/local-agents': done('agents', {
        folders: ['~/.kimi-code/agents', '~/.agents/agents'],
      }),
    });
    await press('Retry');
    expect(page()).toContain('No agents found in ~/.kimi-code/agents or ~/.agents/agents');
  });

  it('shows why the computer could not answer', async () => {
    await openImport({
      'POST /api/runtimes/r1/local-agents': {
        ...done('agents', {}),
        status: 'failed',
        error: 'This folder could not be read.',
      },
    });
    await computer();
    expect(page()).toContain('This folder could not be read.');
    answer({ 'POST /api/runtimes/r1/local-agents': refuse(503, 'runtime is offline') });
    await press('Retry');
    expect(page()).toContain('runtime is offline');
  });

  it('asks where a Markdown file came from, and knows the others', async () => {
    await openImport({ 'POST /api/agent-files/read': scout });
    await chooseFile('scout.md', 'a file');
    expect(button('Continue').disabled).toBe(true);
    await fill('Which provider is it from?', 'qwen');
    await press('Continue');
    expect(sent('POST', '/api/agent-files/read')[0]!.body).toEqual({
      provider: 'qwen',
      filename: 'scout.md',
      content: 'a file',
    });
    expect(page()).toContain('From Qwen Code: scout.md');
    await press('Choose another agent');
    expect(button('Continue').disabled).toBe(true);
    await chooseFile('scout.toml');
    expect(allOf('select', 'Which provider is it from?')).toEqual([]);
    answer({ 'POST /api/agent-files/read': refuse(400, 'This file has no agent details.') });
    await press('Continue');
    expect(page()).toContain('This file has no agent details.');
    expect(dialog()).toBe('Import Agent');
  });

  it('refuses a file that is too large or not text before sending it', async () => {
    await openImport();
    await chooseFile('big.toml', 'x'.repeat(256 * 1024 + 1));
    expect(page()).toContain('This file is larger than 256 KB.');
    expect(button('Continue').disabled).toBe(true);
    await chooseFile('photo.toml', new Uint8Array([0xff, 0xfe, 0]));
    await press('Continue');
    expect(page()).toContain('This file is not plain text.');
    expect(sent('POST', '/api/agent-files/read')).toEqual([]);
  });

  it('reads a chosen file while a computer is still silent', async () => {
    await openImport({
      'POST /api/runtimes/r1/local-agents': () => new Promise(() => {}),
      'POST /api/agent-files/read': scout,
    });
    await computer();
    expect(page()).toContain('Looking for agents…');
    await chooseFile('scout.toml');
    await press('Continue');
    expect(page()).toContain('From Codex: scout.toml');
  });

  it('ignores an answer for a computer no longer chosen, or after leaving', async () => {
    let first!: (value: unknown) => void;
    await openImport({
      'GET /api/runtimes': [mac(), mac({ id: 'r2', harness: 'codex' })],
      'POST /api/runtimes/r1/local-agents': () => new Promise((resolve) => (first = resolve)),
      'POST /api/runtimes/r2/local-agents': done('agents', { folders: ['~/.codex/agents'] }),
    });
    await computer();
    await computer('r2');
    first(done('agents', { agents: listed }));
    await settle();
    expect(page()).toContain('No agents found in ~/.codex/agents');
    expect(page()).not.toContain('scout');

    let read!: (value: unknown) => void;
    answer({
      'POST /api/runtimes/r1/local-agents': done('agents', { agents: listed }),
      'POST /api/runtimes/r1/local-agents/read': () => new Promise((resolve) => (read = resolve)),
    });
    await computer();
    await press(field(/^scout/));
    await press('Continue');
    await press('Close');
    read(done('agent', { agent: scout }));
    await settle();
    expect(dialog()).toBeNull();
  });
});

describe('imported form', () => {
  it('is filled in, and saves nothing until a stage is chosen', async () => {
    await openForm();
    expect(dialog()).toBe('Import Agent');
    expect(field('Agent name').value).toBe('scout');
    expect(field('Agent description').value).toBe('Reads papers.\nThen reports.');
    expect(field('Agent instructions').value).toBe('Read closely.');
    expect(field(/^Workspace/).checked).toBe(true);
    await press('Create');
    expect(page()).toContain('Choose a stage, or No stage.');
    expect(document.activeElement).toBe(button('Stage: Choose a stage'));
    expect(sent('POST', '/api/agents')).toEqual([]);
    await fill('Agent name', 'Reader');
    await chooseStage('No stage');
    await press('Create');
    expect(page()).toContain('An agent with this name already exists.');
    expect(document.activeElement).toBe(field('Agent name'));
    await fill('Agent name', 'Scout');
    await press('Create');
    const [request] = sent('POST', '/api/agents');
    expect(request!.body).toMatchObject({
      name: 'Scout',
      description: 'Reads papers.\nThen reports.',
      instructions: 'Read closely.',
      harness: 'claude',
      stage: '',
      visibility: 'workspace',
    });
    expect(request!.body).not.toHaveProperty('skills');
  });

  it('says what did not come over, and keeps the rest when the harness changes', async () => {
    await openForm(
      { model: 'opus', connectors: ['github'], left_out: ['tools'] },
      {
        'GET /api/runtimes': [
          mac({ models: [{ value: 'opus', label: 'Opus' }] }),
          mac({ id: 'r2', harness: 'codex' }),
        ],
      },
    );
    button('Model: Opus');
    expect(page()).toContain('To set up again: github.');
    expect(page()).toContain('Not imported: tools.');
    expect(page()).not.toContain('is not offered here');
    await fill('Agent instructions', 'Edited.');
    await press('Harness: Claude Code');
    await press('Codex');
    button('Model: Default');
    expect(page()).toContain('This agent used opus, which is not offered here.');
    expect(field('Agent instructions').value).toBe('Edited.');
  });

  const missing: Answers = {
    'POST /api/runtimes/r1/local-skills': done('list', {
      skills: ['stats', 'plots'].map((name) => ({
        key: `my/${name}`,
        name,
        description: '',
        source_path: `~/.claude/skills/my/${name}`,
        provider: 'claude',
        root: 'provider',
        file_count: 1,
      })),
    }),
  };
  const skills = ['Paper-Search', 'Stats', 'plots', 'gone'];

  it("uses the lab's skills and offers the ones on the computer", async () => {
    await openForm({ skills }, missing);
    expect(page()).toContain("paper-search the lab's version");
    expect(field(/^Stats/).checked).toBe(true);
    expect(field(/^plots/).checked).toBe(true);
    expect(page()).toContain('gone not in this lab');
    const warning = 'Everyone in this lab will be able to see these skills.';
    expect(page()).not.toContain(warning);
    await press(field(/^Private/));
    expect(page()).toContain(warning);
    await press(field(/^Stats/));
    await press(field(/^plots/));
    expect(page()).not.toContain(warning);
    await chooseStage();
    await press('Create');
    expect(sent('POST', '/api/runtimes/r1/local-skills/import')).toEqual([]);
    expect(sent('POST', '/api/agents')[0]!.body).toMatchObject({ skills: ['paper-search'] });
  });

  it('waits for the search for skills, or goes on without them when told to', async () => {
    let found = (_: object) => {};
    await openForm(
      { skills },
      {
        ...missing,
        'POST /api/runtimes/r1/local-skills': () =>
          new Promise<object>((resolve) => (found = resolve)),
      },
    );
    await chooseStage();
    expect(button('Create').disabled).toBe(true);
    await press('Continue without them');
    expect(page()).toContain('Stats not in this lab');
    found(missing['POST /api/runtimes/r1/local-skills'] as object);
    await settle();
    expect(page()).not.toContain('Import this skill too');
    await press('Create');
    expect(sent('POST', '/api/agents')[0]!.body).toMatchObject({ skills: ['paper-search'] });
  });

  it('says it is importing skills, and can be closed meanwhile', async () => {
    await openForm(
      { skills },
      { ...missing, 'POST /api/runtimes/r1/local-skills/import': () => new Promise(() => {}) },
    );
    await chooseStage();
    await press('Create');
    expect(page()).toContain('Importing skills from your computer…');
    await press('Cancel');
    expect(dialog()).toBeNull();
    expect(sent('POST', '/api/agents')).toEqual([]);
  });

  it('stops asking for a stage once one is chosen', async () => {
    await openForm();
    await press('Create');
    expect(page()).toContain('Choose a stage, or No stage.');
    await chooseStage();
    expect(page()).not.toContain('Choose a stage, or No stage.');
  });

  it('only names missing skills for a chosen file', async () => {
    await openImport({ ...missing, 'POST /api/agent-files/read': { ...scout, skills } });
    await chooseFile('scout.toml');
    await press('Continue');
    expect(page()).toContain('Stats not in this lab');
    expect(sent('POST', '/api/runtimes/r1/local-skills')).toEqual([]);
  });

  it('imports the ticked skills, then the agent; trying again imports only what is left', async () => {
    const lab = [{ id: 's1', name: 'paper-search' }];
    await openForm(
      { skills },
      {
        ...missing,
        'GET /api/skills': () => lab,
        'POST /api/runtimes/r1/local-skills/import': () => {
          lab.push({ id: 's2', name: 'stats' });
          return done('import', {
            items: [
              { key: 'my/stats', status: 'imported', skill_id: 's2' },
              { key: 'my/plots', status: 'failed', error: 'skill exceeds supporting file limits' },
            ],
          });
        },
      },
    );
    await chooseStage();
    await press('Create');
    expect(sent('POST', '/api/runtimes/r1/local-skills/import')[0]!.body).toEqual({
      keys: ['my/stats', 'my/plots'],
    });
    expect(page()).toContain('skill exceeds supporting file limits');
    expect(page()).toContain('Now in the lab: Stats.');
    expect(page()).toContain('The agent was not created, because a skill did not arrive.');
    expect(sent('POST', '/api/agents')).toEqual([]);
    answer({
      'POST /api/runtimes/r1/local-skills/import': () => {
        lab.push({ id: 's3', name: 'plots' });
        return done('import', { items: [{ key: 'my/plots', status: 'imported', skill_id: 's3' }] });
      },
      'POST /api/agents': refuse(409, 'a live agent already has this name'),
    });
    await press('Create');
    expect(sent('POST', '/api/runtimes/r1/local-skills/import')[1]!.body).toEqual({
      keys: ['my/plots'],
    });
    expect(page()).toContain('a live agent already has this name');
    expect(page()).toContain('Now in the lab: Stats, plots.');
    answer({ 'POST /api/agents': agent({ id: 'a9' }) });
    await press('Create');
    expect(sent('POST', '/api/runtimes/r1/local-skills/import')).toHaveLength(2);
    expect(sent('POST', '/api/agents')[1]!.body).toMatchObject({
      skills: ['paper-search', 'stats', 'plots'],
      connectors: [{ name: 'ensembl', catalogue: 'ensembl' }],
    });
    expect(dialog()).toBeNull();
  });

  it('imports more than ten skills in groups of ten', async () => {
    const many = Array.from({ length: 12 }, (_, i) => `skill-${i}`);
    await openForm(
      { skills: many },
      {
        'POST /api/runtimes/r1/local-skills': done('list', {
          skills: many.map((name) => ({ key: name, name })),
        }),
        'POST /api/runtimes/r1/local-skills/import': ({ body }: LabRequest) =>
          done('import', {
            items: body.keys.map((k: string) => ({ key: k, status: 'imported', skill_id: k })),
          }),
      },
    );
    await chooseStage();
    await press('Create');
    expect(
      sent('POST', '/api/runtimes/r1/local-skills/import').map((r) => r.body.keys.length),
    ).toEqual([10, 2]);
    expect(sent('POST', '/api/agents')[0]!.body.skills).toEqual(many);
  });

  it('says when the computer cannot be searched for skills', async () => {
    await openForm({ skills }, { 'POST /api/runtimes/r1/local-skills': refuse(503, 'offline') });
    expect(page()).toContain('Could not look for its skills on your computer.');
    answer(missing);
    await press('Retry');
    expect(field(/^Stats/).checked).toBe(true);
    expect(hasButton('Retry')).toBe(false);
  });
});
