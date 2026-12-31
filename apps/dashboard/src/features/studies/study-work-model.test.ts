// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import {
  allOf,
  answer,
  button,
  card,
  closeLab,
  field,
  fill,
  me,
  one,
  openLab,
  page,
  press,
  refuse,
  runtime,
  sent,
  settle,
} from '../../../../../tests/lab';
import type { Card } from '../../api/types';

afterEach(closeLab);
const deepseek = {
  value: 'openrouter/deepseek/deepseek-v4.1-flash',
  label: 'OpenRouter/DeepSeek V4.1 Flash',
};
const glm = { value: 'openrouter/z-ai/glm-5.3', label: 'OpenRouter/GLM-5.3' };
const openCode = (more = {}) => runtime({ harness: 'opencode', models: [deepseek, glm], ...more });

async function openStudy(over: Partial<Card> = {}, more = {}) {
  const study = card({ work_model: '', ...over });
  const lab = await openLab('/studies/c1', {
    'GET /api/cards': [study],
    'GET /api/cards/c1': study,
    'GET /api/cards/c1/*': [],
    'GET /api/runtimes': [openCode()],
    ...more,
  });
  await press('Toggle details');
  await press('Properties');
  return { ...lab, study };
}
/** The server saves the change, as the study's next reads show. */
const saves = (study: Card) => ({
  'PATCH /api/cards/c1/work-model': ({ body }: { body: { work_model: string } }) => {
    const saved = { ...study, ...body };
    answer({ 'GET /api/cards/c1': saved });
    return saved;
  },
});
const row = () =>
  allOf('.property-row').find((r) => r.querySelector('small')?.textContent === 'Work model');
const pill = () => button(/^Work model:/);
const shown = () => pill().getAttribute('aria-label');
const choose = (name: string) =>
  press(one('.model-browser [role="option"]', new RegExp(`^${name}`)));

it("changes the work model, and goes back to the agents' own", async () => {
  const { study } = await openStudy();
  answer(saves(study));
  expect(row()!.previousElementSibling!.textContent).toContain('Runs on');
  expect(shown()).toBe("Work model: Agents' own models");
  const reads = ['/api/cards', '/api/cards/c1/runs'].map((path) => [
    path,
    sent('GET', path).length,
  ]);
  await press(pill());
  await choose('DeepSeek');
  expect(sent('PATCH', '/api/cards/c1/work-model').map((r) => r.body)).toEqual([
    { work_model: deepseek.value },
  ]);
  expect(shown()).toBe('Work model: DeepSeek V4.1 Flash');
  expect(document.activeElement).toBe(pill());
  for (const [path, before] of reads)
    expect(sent('GET', path as string).length).toBeGreaterThan(before as number);
  await press(pill());
  await choose("Agents' own models");
  expect(sent('PATCH', '/api/cards/c1/work-model')[1]!.body).toEqual({ work_model: '' });
  expect(shown()).toBe("Work model: Agents' own models");
});

it('says who pays, with an auditor only where there is a Team', async () => {
  await openStudy();
  expect(row()!.textContent).not.toContain('OpenRouter key');
  closeLab();
  await openStudy({ work_model: glm.value });
  expect(row()!.textContent).toContain('The auditor keeps its own model.');
  closeLab();
  await openStudy({ work_model: glm.value, assignee_type: 'agent', assignee_id: 'a1' });
  expect(row()!.textContent).toContain('The agent runs on your computer with your OpenRouter key.');
  expect(row()!.textContent).not.toContain('auditor');
});

it('shows a colleague the name alone, and only when a model is set', async () => {
  // The owner's computer went away: the model is named by its id.
  for (const [runtimes, name] of [
    [[openCode({ owner_id: 'u2' })], 'GLM-5.3'],
    [[], 'z-ai/glm-5.3'],
  ] as const) {
    await openStudy({ owner_id: 'u2', work_model: glm.value }, { 'GET /api/runtimes': runtimes });
    expect(row()!.querySelector('.v')!.textContent!.trim()).toBe(name);
    expect(row()!.querySelector('button')).toBeNull();
    expect(row()!.textContent).not.toContain('OpenRouter key');
    closeLab();
  }
  await openStudy({ owner_id: 'u2' });
  expect(row()).toBeUndefined();
});

it('only names the model of a finished study', async () => {
  for (const over of [
    { state: 'done' },
    { state: 'stopped', ending: 'stopped' },
    { state: 'done', ending: 'released' },
  ] as const) {
    await openStudy({ ...over, work_model: glm.value });
    expect(row()!.querySelector('.v')!.textContent!.trim()).toBe('GLM-5.3');
    expect(row()!.querySelector('button')).toBeNull();
    closeLab();
    await openStudy(over);
    expect(row()).toBeUndefined();
    closeLab();
  }
});

it('lets the owner of a finished study change a model its reply waits for', async () => {
  const reply = {
    id: 'n1',
    kind: 'reply',
    created_at: me.created_at,
    role: 'leader',
    status: 'queued',
  };
  const done = { state: 'done', work_model: glm.value } as const;
  const waiting = 'Waiting for OpenCode with z-ai/glm-5.3 on one of your computers.';
  await openStudy(done, { 'GET /api/cards/c1/runs': [{ ...reply, waiting }] });
  expect(shown()).toBe('Work model: GLM-5.3');
  closeLab();
  await openStudy(done, { 'GET /api/cards/c1/runs': [reply] });
  expect(row()!.querySelector('button')).toBeNull();
});

it('lets the owner of a blocked study choose another model', async () => {
  await openStudy({ state: 'blocked', block_kind: 'low_score', work_model: glm.value });
  expect(shown()).toBe('Work model: GLM-5.3');
});

it('has no work model on a proof, nor from a server that sends none', async () => {
  await openStudy({ kind: 'proof' });
  expect(row()).toBeUndefined();
  closeLab();
  await openStudy({ work_model: undefined });
  expect(page()).toContain('Runs on');
  expect(row()).toBeUndefined();
});

it("shows the server's refusal and keeps the old model", async () => {
  await openStudy(
    { work_model: glm.value },
    {
      'PATCH /api/cards/c1/work-model': refuse(
        400,
        'A work model runs on your own computers. Choose one of yours.',
      ),
    },
  );
  await press(pill());
  await choose('DeepSeek');
  expect(one('[role="alert"]').textContent).toBe(
    'A work model runs on your own computers. Choose one of yours.',
  );
  expect(shown()).toBe('Work model: GLM-5.3');
});

it('takes one change at a time', async () => {
  const { study } = await openStudy();
  let finish = (_: unknown) => {};
  answer({
    'PATCH /api/cards/c1/work-model': () => new Promise((resolve) => (finish = resolve)),
  });
  await press(pill());
  await choose('DeepSeek');
  expect(shown()).toBe("Work model: Agents' own models");
  await press(pill());
  expect(allOf('.work-model-menu')).toHaveLength(0);
  expect(field('Project').disabled).toBe(true);
  answer(saves(study));
  finish({ ...study, work_model: deepseek.value });
  await settle();
  expect(shown()).toBe('Work model: DeepSeek V4.1 Flash');
  await press(pill());
  await choose('GLM-5.3');
  expect(sent('PATCH', '/api/cards/c1/work-model')).toHaveLength(2);
});

it('says a running agent finishes on its current model', async () => {
  const running = 'A running agent finishes on its current model.';
  const run = (status: string) => ({ id: 'n1', status, created_at: me.created_at, role: 'leader' });
  await openStudy({}, { 'GET /api/cards/c1/runs': [run('queued')] });
  expect(page()).not.toContain(running);
  closeLab();
  await openStudy({}, { 'GET /api/cards/c1/runs': [run('running')] });
  expect(row()!.textContent).toContain(running);
  closeLab();
  await openStudy(
    { owner_id: 'u2', work_model: glm.value },
    { 'GET /api/cards/c1/runs': [run('running')] },
  );
  expect(page()).not.toContain(running);
});

it('closes on a press outside, not on one inside', async () => {
  await openStudy();
  await press(pill());
  const down = async (el: Element) => {
    el.dispatchEvent(new Event('pointerdown', { bubbles: true }));
    await settle();
  };
  await down(field('Search models'));
  expect(allOf('.work-model-menu')).toHaveLength(1);
  await down(one('.study-title'));
  expect(allOf('.work-model-menu')).toHaveLength(0);
});

it('offers the key without losing the comment or the open pane', async () => {
  await openStudy({}, { 'GET /api/runtimes': [openCode({ models: [] })] });
  await fill('Comment', 'Half a thought');
  await press(pill());
  await press('Add an OpenRouter key…');
  expect(field('OpenRouter key')).toBeTruthy();
  await press('Cancel');
  expect(allOf('dialog', 'Add an OpenRouter key')).toHaveLength(0);
  expect(field('Comment').value).toBe('Half a thought');
  expect(document.activeElement).toBe(pill());
});
