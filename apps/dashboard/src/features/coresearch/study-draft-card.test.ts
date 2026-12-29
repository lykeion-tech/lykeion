// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import { button, closeLab, hasButton, page, press, settle, show, team } from '../../../../../tests/lab';
import { useStudyComposer } from '../../state/study-composer';
import StudyDraftCard from './StudyDraftCard.vue';

const { composer, closeComposer } = useStudyComposer();
afterEach(() => {
  closeComposer();
  closeLab();
});
const draft = {
  id: 'd1',
  projectId: 'p1',
  chatId: 'c1',
  title: 'Naps',
  description: 'Do naps help recall?',
  stage: 'grounding' as const,
};
const shipped = (more = {}) =>
  team({ id: 'b1', name: 'Grounding Team', source: 'shipped', added: false, ...more });
const open = (teams: unknown) =>
  show(StudyDraftCard, { draft }, { 'GET /api/teams': teams as never });

it('starts with the built-in Team of its stage, or opens with it chosen', async () => {
  await open([shipped()]);
  expect(button('Start study').disabled).toBe(false);
  await press('Edit draft');
  expect(composer).toMatchObject({
    open: true,
    assignee: { type: 'team', teams: { grounding: 'b1' } },
  });
});

it('only opens New study, with nobody chosen, when that Team is off', async () => {
  await open([shipped({ turned_off: true })]);
  expect(hasButton('Start study')).toBe(false);
  expect(page()).not.toContain('Grounding Team');
  await press('Edit draft');
  expect(composer.open).toBe(true);
  expect(composer.assignee).toBeUndefined();
  expect(composer.coresearchDraft).toMatchObject({ id: 'd1' });
});

it('shows Start disabled until the Teams are known', async () => {
  let load!: (teams: unknown) => void;
  await open(() => new Promise((resolve) => (load = resolve)));
  expect(button('Start study').disabled).toBe(true);
  load([shipped()]);
  await settle();
  expect(button('Start study').disabled).toBe(false);
});
