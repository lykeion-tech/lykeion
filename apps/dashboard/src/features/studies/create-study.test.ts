// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import {
  agent,
  allOf,
  button,
  card,
  closeLab,
  field,
  fill,
  key,
  one,
  openLab,
  page,
  press,
  project,
  refuse,
  requests,
  runtime,
  sent,
  settle,
  team,
} from '../../../../../tests/lab';
import { useStudyComposer } from '../../state/study-composer';

afterEach(closeLab);
const open = async (more = {}) => {
  const lab = await openLab('/studies', {
    'GET /api/researches': [project()],
    'POST /api/cards': card(),
    'POST /api/study-drafts': undefined,
    'GET /api/teams': [
      team({ leader_cli: 'claude' } as never),
      team({ id: 't2', name: 'Thinkers', stage: 'hypotheses' }),
      team({ id: 't3', name: 'Anywhere', stage: '' }),
    ],
    'GET /api/agents': [
      agent(),
      agent({ id: 'a2', name: 'Aristotle', stage: '', built_in_key: 'aristotle' } as never),
    ],
    ...more,
  });
  await press(one('button', /^New( ?C)?$/));
  await fill('Describe your study', ' Does sleep help? ');
  return lab;
};
const assign = async (name: RegExp) => {
  await press(one('.assignee-pill'));
  await press(one('.assignee-menu [role="menuitem"]', name));
};
const submit = () => one<HTMLButtonElement>('.study-composer button[type="submit"]');

it('creates a study with its priority, project, dates and no paper', async () => {
  await open();
  expect(submit().disabled).toBe(true);
  await assign(/Reader$/);
  await press('Study priority');
  await press(one('[role="menuitemradio"]', /Urgent/));
  await press('Draft');
  await press(one('[role="menuitemradio"]', /^No paper/));
  await press(one('.project-pill'));
  await press(one('.project-menu button', 'Memory'));
  await press('More study properties');
  await press(one('[role="menuitem"]', 'Set due date…'));
  const day = document.querySelector<HTMLElement>('[data-date][tabindex="0"]')!;
  const next = await key(day, 'ArrowRight');
  expect(next.defaultPrevented).toBe(true);
  const due = (document.activeElement as HTMLElement).dataset.date!;
  expect(due > day.dataset.date!).toBe(true);
  await press(document.activeElement as HTMLElement);
  await fill('Study title', ' Sleep ');
  await press(submit());
  expect(sent('POST', '/api/cards')[0]!.body).toMatchObject({
    title: 'Sleep',
    question: 'Does sleep help?',
    priority: 'urgent',
    research_id: 'p1',
    report: false,
    start_date: null,
    deadline: new Date(`${due}T23:59:59`).toISOString(),
    assignee: { type: 'agent', id: 'a1' },
  });
  expect(document.querySelector('.study-composer')).toBeNull();
});

it('refuses a start date after the due date', async () => {
  await open();
  await assign(/Reader$/);
  await press('More study properties');
  await press(one('[role="menuitem"]', 'Set due date…'));
  await press('Next month');
  await press(allOf('.composer-calendar [data-date]')[10]!);
  await press('More study properties');
  await press(one('[role="menuitem"]', 'Set start date…'));
  await press('Next month');
  await press('Next month');
  await press(allOf('.composer-calendar [data-date]')[20]!);
  expect(page()).toContain('Start date must be on or before the due date.');
  expect(submit().disabled).toBe(true);
  await press('More study properties');
  await press(one('[role="menuitem"]', /^Start date:/));
  await press('No start date');
  expect(submit().disabled).toBe(false);
});

it('names the study that already asks the question', async () => {
  await open({
    'GET /api/cards': [card()],
    'POST /api/cards': refuse(409, 'duplicate', { card_id: 'c1', number: 1 }),
  });
  await assign(/Reader$/);
  await press(submit());
  expect(page()).toContain('An active study already asks this: LAB-1 “Sleep and memory”');
});

it('sends a single Team without a stage range', async () => {
  await open();
  await assign(/^Thinkers/);
  await press(submit());
  const { body } = sent('POST', '/api/cards')[0]!;
  expect(body.assignee).toEqual({ type: 'team', teams: { hypotheses: 't2' } });
  expect(body.scope).toBeUndefined();
});

it('needs a stage for a Team that has none', async () => {
  await open();
  await assign(/^Anywhere/);
  expect(submit().disabled).toBe(true);
  await press(one('.stages-pill'));
  await press(one('.stages-menu [role="menuitemcheckbox"]', 'Experimentation'));
  await press(submit());
  expect(sent('POST', '/api/cards')[0]!.body.assignee).toEqual({
    type: 'team',
    teams: { experimentation: 't3' },
  });
});

it('queues a study as a to-do, which carries no dates', async () => {
  await open({ 'PUT /api/study-proposals/*': undefined });
  await assign(/Reader$/);
  await press(one('.stages-pill'));
  await press(one('.stages-menu [role="menuitemcheckbox"]', 'To-do'));
  await press('More study properties');
  await press(one('[role="menuitem"]', 'Set due date…'));
  await press(allOf('.composer-calendar [data-date]')[10]!);
  expect(page()).toContain('Remove attachments and dates to save this study to To-do.');
  await press('More study properties');
  await press(one('[role="menuitem"]', /^Due date:/));
  await press('No due date');
  await press(submit());
  const [put] = (await import('../../../../../tests/lab')).requests.filter(
    (r) => r.method === 'PUT',
  );
  expect(put!.path).toMatch(/^\/api\/study-proposals\/[0-9a-f-]{36}$/);
  expect(put!.body).toEqual({
    revision: 0,
    title: '',
    description: 'Does sleep help?',
    priority: 'none',
    stage: 'grounding',
    project_id: null,
    assignee: { type: 'agent', agent_id: 'a1' },
  });
  expect(sent('POST', '/api/cards')).toHaveLength(0);
});

it('asks an agent to draft the study, but never Aristotle', async () => {
  await open();
  const swap = () => button(/^Switch to/);
  expect(swap().disabled).toBe(true);
  await assign(/Reader$/);
  await press(swap());
  await fill('Describe the study for the agent', 'Plan a sleep study');
  await press(submit());
  expect(sent('POST', '/api/study-drafts')[0]!.body).toEqual({
    agent_id: 'a1',
    prompt: 'Plan a sleep study',
    start_date: null,
    deadline: null,
    priority: 'none',
  });
});

it('attaches files, and names the one that failed', async () => {
  let ok = true;
  await open({
    'POST /api/attachments': () =>
      ok ? { id: 'f1', name: 'data.csv', size: 3 } : refuse(413, 'Too large'),
  });
  await assign(/Reader$/);
  const input = one<HTMLInputElement>('#composer-files-input');
  const add = async (name: string) => {
    Object.defineProperty(input, 'files', { value: [new File(['abc'], name)], configurable: true });
    input.dispatchEvent(new Event('change', { bubbles: true }));
    await settle(20);
  };
  await add('data.csv');
  expect(page()).toContain('data.csv');
  ok = false;
  await add('huge.bin');
  expect(submit().disabled).toBe(true);
  await press('Remove huge.bin');
  await press(submit());
  expect(sent('POST', '/api/cards')[0]!.body.attachment_ids).toEqual(['f1']);
});

it('keeps the text when the server refuses', async () => {
  await open({ 'POST /api/cards': refuse(500, 'Something broke') });
  await assign(/Reader$/);
  await key(field('Describe your study'), 'Enter', { metaKey: true });
  expect(page()).toContain('Something broke');
  expect(field('Describe your study').value).toBe(' Does sleep help? ');
});

const stageTeam = (stage: string, more = {}) =>
  team({
    id: `b-${stage}`,
    name: `${stage[0]!.toUpperCase()}${stage.slice(1)} Team`,
    source: 'shipped',
    added: false,
    stage,
    ...more,
  });
const builtIn = (...off: string[]) =>
  ['grounding', 'hypotheses', 'experimentation', 'validation'].map((stage) =>
    stageTeam(stage, { turned_off: off.includes(stage) }),
  );
const groundingNote = 'Choose an agent or Team for Grounding, or leave that stage out.';
const stagesMenu = (name: string) => one<HTMLButtonElement>('.stages-menu button', name);
const slot = async (stage: string, option: string | RegExp) => {
  await press(one('.set-menu button', new RegExp(`^${stage} Team`)));
  await press(one('.compact-select-menu [role="option"]', option));
};

it('asks who works a stage whose built-in Team is off, or lets it be left out', async () => {
  await open({ 'GET /api/teams': builtIn('grounding') });
  await press(one('.assignee-pill'));
  expect(allOf('.assignee-menu [role="menuitem"]', /^Grounding/)).toHaveLength(0);
  expect(page()).not.toContain(groundingNote);
  await press(one('.assignee-menu [role="menuitem"]', /^All built-in Teams/));
  expect(one('.composer-warning', groundingNote).getAttribute('role')).toBe('status');
  expect(submit().disabled).toBe(true);
  await press(one('.stages-pill'));
  // The first stage pressed replaces the whole range, and the next extends it.
  await press(stagesMenu('Hypotheses'));
  await press(stagesMenu('Validation'));
  expect(page()).not.toContain(groundingNote);
  await press(submit());
  const { body } = sent('POST', '/api/cards')[0]!;
  expect(body.scope).toEqual({ from: 'hypotheses', to: 'validation' });
  expect(body.assignee).toBeUndefined();
});

it('counts a stage nobody in the Team set works as a gap', async () => {
  await open({
    'GET /api/teams': [
      ...builtIn('grounding'),
      team({ id: 't1', name: 'Readers' }),
      team({ id: 't2', name: 'Thinkers', stage: 'hypotheses' }),
    ],
  });
  await assign(/New set/);
  await press(one('.set-menu button', /^Grounding Team/));
  expect(allOf('.compact-select-menu [role="option"]', 'Built-in Team')).toHaveLength(0);
  await press(one('.compact-select-menu [role="option"]', 'No Team'));
  await slot('Hypotheses', /^Thinkers/);
  await press('Use this set');
  expect(page()).toContain(groundingNote);
  expect(submit().disabled).toBe(true);
  // Only the uncovered stage can be left out; the set's own stages stay.
  await press(one('.stages-pill'));
  expect(stagesMenu('Validation').disabled).toBe(true);
  await press(stagesMenu('Grounding'));
  expect(page()).not.toContain(groundingNote);
  expect(submit().disabled).toBe(false);
  await press(stagesMenu('Grounding'));
  expect(submit().disabled).toBe(true);

  await assign(/New set/);
  await slot('Grounding', /^Readers/);
  await press('Use this set');
  expect(page()).not.toContain(groundingNote);
  await press(submit());
  const { body } = sent('POST', '/api/cards')[0]!;
  expect(body.scope).toEqual({ from: 'grounding', to: 'validation' });
  expect(body.assignee).toEqual({ type: 'team', teams: { grounding: 't1', hypotheses: 't2' } });
});

it('does not offer the built-in Teams when every one is off', async () => {
  await open({
    'GET /api/teams': [
      ...builtIn('grounding', 'hypotheses', 'experimentation', 'validation'),
      team({ id: 't1', name: 'Readers' }),
    ],
  });
  await press(one('.assignee-pill'));
  expect(page()).not.toContain('All built-in Teams');
  expect(one('.assignee-menu [role="menuitem"]', /^Readers/)).toBeTruthy();
});

const lastStudy = (stages: string[]) => {
  const teams = Object.fromEntries(
    stages.map((stage) => [stage, { pack_id: `b-${stage}`, name: `${stage} Team` }]),
  );
  const study = card({ id: 'c9', assignee_type: 'team', teams } as never);
  return { 'GET /api/cards': [study], 'GET /api/cards/c9': study };
};

it('leaves a Team turned off since then out of the last set', async () => {
  await open({
    ...lastStudy(['grounding', 'hypotheses', 'experimentation', 'validation']),
    'GET /api/teams': builtIn('grounding'),
  });
  await press(one('.assignee-pill'));
  expect(one('.assignee-menu [role="menuitem"]', /^Your last set/).textContent).toContain('3 Teams');
  await press(one('.assignee-menu [role="menuitem"]', /^Your last set/));
  expect(page()).toContain(groundingNote);
  expect(submit().disabled).toBe(true);
});

it('offers no last set when every Team in it is off', async () => {
  await open({ ...lastStudy(['grounding']), 'GET /api/teams': builtIn('grounding') });
  await press(one('.assignee-pill'));
  expect(allOf('.assignee-menu [role="menuitem"]', /^New set/)).toHaveLength(1);
  expect(allOf('.assignee-menu [role="menuitem"]', /^Your last set/)).toHaveLength(0);
});

const twoModels = {
  'GET /api/runtimes': [
    runtime({
      harness: 'opencode',
      models: [
        { value: 'openrouter/z-ai/glm-5.3', label: 'OpenRouter/GLM-5.3' },
        { value: 'openrouter/deepseek/deepseek-v4.1-flash', label: 'OpenRouter/DeepSeek V4.1 Flash' },
      ],
    }),
  ],
};
const work = async (name: string) => {
  await press(button(/^Work model:/));
  await press(one('.model-browser [role="option"]', new RegExp(`^${name}`)));
};
const sentStudies = () => sent('POST', '/api/cards').map((r) => r.body);

it('sends the work model picked, and none when none is', async () => {
  await open(twoModels);
  await assign(/Reader$/);
  await work('DeepSeek V4.1 Flash');
  await press(submit());
  expect(sentStudies()[0].work_model).toBe('openrouter/deepseek/deepseek-v4.1-flash');
  closeLab();
  await open(twoModels);
  await assign(/Reader$/);
  await work('DeepSeek V4.1 Flash');
  await work("Agents' own models");
  await press(submit());
  expect(sentStudies()).toHaveLength(1);
  expect(sentStudies()[0]).not.toHaveProperty('work_model');
});

it('neither shows nor sends a work model for a to-do', async () => {
  await open({ ...twoModels, 'PUT /api/study-proposals/*': undefined });
  await assign(/Reader$/);
  await work('GLM-5.3');
  expect(page()).toContain('with your OpenRouter key');
  await press(one('.stages-pill'));
  await press(one('.stages-menu [role="menuitemcheckbox"]', 'To-do'));
  expect(allOf('.model-pill')).toHaveLength(0);
  expect(page()).not.toContain('with your OpenRouter key');
  await press(submit());
  const put = requests.find((r) => r.method === 'PUT')!;
  expect(put.path).toMatch(/^\/api\/study-proposals\//);
  expect(put.body).not.toHaveProperty('work_model');
});

it('neither shows nor sends a work model when an agent drafts the study', async () => {
  await open(twoModels);
  await assign(/Reader$/);
  await work('GLM-5.3');
  await press(/^Switch to Agent/);
  expect(allOf('.model-pill')).toHaveLength(0);
  expect(page()).not.toContain('with your OpenRouter key');
  await fill('Describe the study for the agent', 'Plan a sleep study');
  await press(submit());
  expect(sent('POST', '/api/study-drafts')[0]!.body).not.toHaveProperty('work_model');
});

it('offers no work model for a study drafted in Coresearch', async () => {
  await openLab('/studies', twoModels);
  const { composer, openComposer, closeComposer } = useStudyComposer();
  openComposer(undefined, undefined, {
    title: 'Sleep',
    description: 'Does sleep help?',
    stage: 'grounding',
  } as never);
  await settle();
  expect(composer.open).toBe(true);
  expect(one('.assignee-pill')).toBeTruthy();
  expect(allOf('.model-pill')).toHaveLength(0);
  closeComposer();
});

it('keeps the form when the server refuses the work model, and sends another', async () => {
  const refusal = "OpenCode on your computers doesn't list this model. Choose another.";
  await open({
    ...twoModels,
    'POST /api/cards': (r: { body: { work_model?: string } }) =>
      r.body.work_model?.includes('deepseek') ? refuse(400, refusal) : card(),
  });
  await assign(/Reader$/);
  await fill('Study title', 'Sleep');
  await work('DeepSeek V4.1 Flash');
  await press(submit());
  expect(one('.composer-error', refusal).getAttribute('role')).toBe('alert');
  expect(field('Study title').value).toBe('Sleep');
  expect(field('Describe your study').value).toBe(' Does sleep help? ');
  expect(button('Work model: DeepSeek V4.1 Flash')).toBeTruthy();
  await work('GLM-5.3');
  await press(submit());
  expect(sentStudies().map((body) => body.work_model)).toEqual([
    'openrouter/deepseek/deepseek-v4.1-flash',
    'openrouter/z-ai/glm-5.3',
  ]);
  expect(sentStudies()[1]).toMatchObject({ title: 'Sleep', question: 'Does sleep help?' });
  expect(document.querySelector('.study-composer')).toBeNull();
});
