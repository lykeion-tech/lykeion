// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import ReportGraph from './ReportGraph.vue';
import type { ReportNode, StudyReport } from '../../api/types';
import {
  allOf,
  answer,
  button,
  closeLab,
  hasButton,
  one,
  openLab,
  page,
  press,
  refuse,
  settle,
  show,
} from '../../../../../tests/lab';

let resized: ((entries: unknown[]) => void)[] = [];
// Vue Flow draws a graph only once its frame has a size, which happy-dom never gives.
function layOut(height = 100) {
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(800);
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(height);
  resized = [];
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(changed: (entries: unknown[]) => void) {
        resized.push(changed);
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
}
afterEach(() => {
  closeLab();
  vi.restoreAllMocks();
  window.innerWidth = 1024;
});

const node = (n: Partial<ReportNode> & Pick<ReportNode, 'id' | 'kind' | 'label'>): ReportNode => ({
  status: '',
  reasons: [],
  quote: '',
  checks: [],
  run_id: null,
  agent: '',
  column: '',
  ...n,
});
const text = 'Recall improved after sleep, as **predicted**.';
const report = (over: Partial<StudyReport> = {}): StudyReport => ({
  card_id: 'c1',
  number: 1,
  title: 'Sleep and memory',
  question: 'Does sleep help memory?',
  stages: [],
  finished_at: '2026-12-01T09:00:00Z',
  hand_in: { text, agent_name: 'Lead · Validators', run_id: 'n1', at: '2026-12-01T09:00:00Z' },
  nodes: [
    node({ id: 'q', kind: 'question', label: 'Does sleep help memory?' }),
    node({ id: 'h', kind: 'hypothesis', label: 'Sleep helps', status: 'kept' }),
    node({ id: 'f', kind: 'finding', label: 'Recall rose', status: 'supported', quote: 'By 12%.' }),
  ],
  edges: [
    { from: 'q', to: 'h', kind: 'tests' },
    { from: 'h', to: 'f', kind: 'tests' },
    { from: 'h', to: 'gone', kind: 'tests' },
  ],
  steering: [],
  links: [{ start: 0, end: 15, node: 'f', p: 0.9 }],
  extras: 'none',
  checks: 'none',
  machine: '',
  ...over,
});
const open = (value: unknown) =>
  openLab('/decisions/report/c1', { 'GET /api/cards/c1/report': value });
const linked = () => one('.hand-in button.ref');

it('ties the words of the hand-in, the graph and the evidence pane together', async () => {
  layOut();
  await open(report());
  await vi.waitFor(() => expect(linked().textContent).toBe('Recall improved'));
  expect(one('.report-heading').textContent).toContain('Validation · Supported');
  expect(one('.hand-in-by').textContent).toMatch(/^Validators · /);
  // Linking must never change what the agent wrote.
  expect(one('.hand-in-text').textContent!.trim()).toBe(
    'Recall improved after sleep, as predicted.',
  );

  expect(allOf('.report-node').map((el) => el.getAttribute('aria-label'))).toEqual([
    'Question: Does sleep help memory?',
    'Hypothesis: Sleep helps',
    'Finding: Recall rose',
  ]);
  expect(allOf('.report-legend li').length).toBeGreaterThan(3);

  await press(linked());
  expect(linked().getAttribute('aria-pressed')).toBe('true');
  expect(one('.report-node', 'Finding: Recall rose').getAttribute('aria-pressed')).toBe('true');
  expect(one('[aria-label="Report section"]').textContent).toContain('By 12%.');

  await press(one('.report-node', 'Hypothesis: Sleep helps'));
  expect(linked().getAttribute('aria-pressed')).toBe('false');
  expect(one('[aria-label="Report section"] [role="status"]').textContent).toContain(
    'Hypothesis: Sleep helps',
  );
});

it('draws only the connections whose two ends are in the report', async () => {
  layOut();
  await show(ReportGraph, { report: report(), selected: 'h' });
  const drawn = allOf('.vue-flow__edge').map((el) => el.getAttribute('data-id'));
  expect(drawn).toEqual(['q>h:tests', 'h>f:tests']);
  expect(allOf('.report-node')).toHaveLength(3);
});

it('folds a long hand-in until asked for all of it', async () => {
  layOut(900);
  await open(report());
  resized.forEach((changed) => changed([]));
  await settle();
  expect(one('.hand-in-text').classList.contains('folded')).toBe(true);
  await press('Show the full hand-in');
  expect(one('.hand-in-text').classList.contains('folded')).toBe(false);
  expect(button('Show less').getAttribute('aria-expanded')).toBe('true');
});

it.each([
  [{ failure: 'environment', steps: null }, ['The replay environment could not be rebuilt.']],
  [{ failure: null, steps: null }, ['No scripts were recorded as replayed.']],
  [
    {
      failure: null,
      steps: [
        { of: 'fit.py', exit_status: 1, stderr: 'No module named x' },
        { of: 'proof.lean', exit_status: 0, lean: true },
      ],
    },
    ['Script fit.py · Exit status 1', 'No module named x', 'Lean check proof.lean · Exit status 0'],
  ],
])('says how the replay went, failures included', async (replay, lines) => {
  layOut();
  await open(report({ replay }));
  for (const line of lines) expect(one('.report-replay').textContent).toContain(line);
});

it('says what is missing: a hand-in, checks still waiting, findings that disagree', async () => {
  layOut();
  await open(
    report({
      hand_in: null,
      links: [],
      extras: 'pending',
      checks: 'unavailable',
      machine: 'Lab Mac',
      supplementary_validation: { text: 'Checked again.', agent_name: 'A', run_id: 'n2', at: '' },
      nodes: [
        node({ id: 'f', kind: 'finding', label: 'One', status: 'supported' }),
        node({ id: 'g', kind: 'finding', label: 'Two', status: 'refuted' }),
      ],
      edges: [],
    }),
  );
  expect(page()).toContain('The agents left no hand-in report.');
  expect(page()).toContain('Concepts and links are waiting for Lab Mac.');
  expect(page()).toContain('Jev could not judge this report');
  expect(page()).toContain('Validation · 1 supported · 1 refuted');
  await vi.waitFor(() =>
    expect(one('[aria-label="Supplementary Validation"]').textContent).toContain('Checked again.'),
  );
});

it('steps the pane button aside where the open pane covers the page', async () => {
  layOut();
  await open(report());
  await press('Toggle report pane');
  expect(button('Toggle report pane').getAttribute('aria-pressed')).toBe('true');
  window.innerWidth = 600;
  window.dispatchEvent(new Event('resize'));
  await settle();
  expect(hasButton('Toggle report pane')).toBe(false);
});

it('tells a study without a report from one that could not be loaded', async () => {
  layOut();
  await open(refuse(409, 'no report'));
  expect(page()).toContain('This study has no report.');
  expect(hasButton('Retry')).toBe(false);
  closeLab();
  layOut();
  await open(refuse(500, 'Database is busy'));
  expect(one('.study-report [role="alert"]').textContent).toContain('Database is busy');
  answer({ 'GET /api/cards/c1/report': report() });
  await press('Retry');
  expect(one('h1', 'Sleep and memory')).toBeTruthy();
});
