// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import {
  agent,
  allOf,
  answer,
  card,
  closeLab,
  fill,
  one,
  openLab,
  project,
  sent,
  settle,
} from '../../../../../tests/lab';
import type { Card } from '../../api/types';
import { boardColumnOf, isStudyDone } from '../../lib/studies';

afterEach(closeLab);

const finished = () => [
  card({ id: 'c1', number: 1, research_id: 'p1', state: 'done', board_column: 'grounding' }),
  card({ id: 'c2', number: 2, research_id: 'p1', state: 'done', board_column: 'grounding' }),
];

it.each<Card['board_column']>(['grounding', 'hypotheses', 'experimentation', 'validation', 'done'])(
  'treats a study finished in %s as done, as the board does',
  (column) => {
    const c = card({ state: 'done', board_column: column });
    expect(isStudyDone(c)).toBe(true);
    expect(isStudyDone(c)).toBe(boardColumnOf(c) === 'done');
  },
);

it('keeps studies in the legacy Done column done and unfinished studies open', () => {
  expect(isStudyDone(card({ state: 'stopped', board_column: 'done', ending: 'stopped' }))).toBe(
    true,
  );
  for (const state of ['working', 'blocked', 'stopped'] as const)
    expect(isStudyDone(card({ state, board_column: 'grounding' }))).toBe(false);
});

it('counts studies finished in any scope in the projects list', async () => {
  await openLab('/projects', {
    'GET /api/researches': [project(), project({ id: 'p2', name: 'Vision' })],
    'GET /api/cards': [
      ...finished(),
      card({ id: 'c3', number: 3, research_id: 'p2', state: 'done', board_column: 'validation' }),
      card({ id: 'c4', number: 4, research_id: 'p2', state: 'done', board_column: 'done' }),
      card({ id: 'c5', number: 5, research_id: 'p2', state: 'working', board_column: 'grounding' }),
      card({ id: 'c6', number: 6, research_id: 'p2', state: 'blocked', board_column: 'grounding' }),
      card({ id: 'c7', number: 7, state: 'done', board_column: 'grounding' }),
    ],
  });
  expect(allOf('.table-progress').map((el) => el.textContent!.trim())).toEqual(['2/2', '2/4']);
  const progress = one<HTMLProgressElement>('[aria-label="Memory completed studies"]');
  expect(progress.value).toBe(2);
});

it('shows finished studies in project progress and lets the user complete the project', async () => {
  let studies = [
    card({ id: 'c1', number: 1, research_id: 'p1', state: 'working', board_column: 'grounding' }),
    card({ id: 'c2', number: 2, research_id: 'p1', state: 'working', board_column: 'grounding' }),
  ];
  let current = project({ name: 'AUV SLAM & Acoustic Localization' });
  const { queryClient } = await openLab('/projects/p1', {
    'GET /api/researches/p1': () => ({ ...current, studies }),
    'PATCH /api/researches/p1': () => {
      current = { ...current, status: 'completed' };
      return current;
    },
  });
  const progress = () => one<HTMLProgressElement>('[aria-label="Completed studies"]');
  expect(progress().value).toBe(0);
  expect(one<HTMLSelectElement>('select', 'Project status').value).toBe('planned');

  studies = finished();
  answer({ 'GET /api/researches/p1': () => ({ ...current, studies }) });
  await queryClient.invalidateQueries();
  await settle();
  expect(one('.project-progress').textContent!.trim()).toBe('2/2');
  expect(progress().value).toBe(2);

  // Project status is set by the user; finishing studies does not change it.
  expect(one<HTMLSelectElement>('select', 'Project status').value).toBe('planned');
  expect(sent('PATCH', '/api/researches/p1')).toHaveLength(0);
  await fill(one('select', 'Project status'), 'completed');
  expect(sent('PATCH', '/api/researches/p1').map((r) => r.body)).toEqual([{ status: 'completed' }]);
  await queryClient.invalidateQueries();
  await settle();
  expect(one<HTMLSelectElement>('select', 'Project status').value).toBe('completed');
});

it('counts finished agent studies as done and excludes them from active work', async () => {
  const a = agent();
  const aristotle = agent({ id: 'ari', name: 'Aristotle', built_in_key: 'aristotle' });
  const assigned = { assignee_type: 'agent' as const, assignee_id: 'a1', role: 'leader' };
  await openLab('/agents/a1', {
    'GET /api/agents': [aristotle, a],
    'GET /api/agents/a1': a,
    'GET /api/agents/*/work': [{ card_id: 'c5', active_role: 'leader' }],
    'POST /api/coresearch/bootstrap': {
      agent: aristotle,
      conversation: { id: 'w', project_id: 'cp', chat_id: 'ch', agent_id: 'ari', is_welcome: true },
    },
    'GET /api/cards': [
      card({ ...assigned, id: 'c1', number: 1, state: 'done', board_column: 'grounding' }),
      card({ ...assigned, id: 'c2', number: 2, state: 'done', board_column: 'done' }),
      card({
        ...assigned,
        id: 'c3',
        number: 3,
        title: 'Unfinished study',
        state: 'working',
        board_column: 'grounding',
      }),
      card({
        ...assigned,
        id: 'c4',
        number: 4,
        role: '',
        state: 'blocked',
        board_column: 'grounding',
      }),
      card({ id: 'c5', number: 5, state: 'done', board_column: 'hypotheses' }),
      card({ id: 'c6', number: 6, state: 'done', board_column: 'grounding' }),
    ],
  });
  const stats = Object.fromEntries(
    allOf('.agent-stats > div').map((el) => [
      el.querySelector('small')!.textContent!.trim(),
      el.querySelector('b')!.textContent!.trim(),
    ]),
  );
  expect(stats).toEqual({ 'in progress': '1', blocked: '1', done: '3' });
});
