import { describe, expect, it } from 'vitest';
import type { AgentRun } from '../../api/types';
import { firstSentence, headline, showsSummary } from './run-summary';

const run = (o: Partial<AgentRun> & Record<string, unknown> = {}) =>
  ({
    status: 'completed',
    role: 'agent',
    hand_in: { status: 'done' },
    answer: '',
    ...o,
  }) as AgentRun;

describe('headline', () => {
  it('could_not_do', () =>
    expect(headline(run({ hand_in: { status: 'could_not_do', reason: 'no data' } }))).toEqual({
      kind: 'could_not_do',
      text: 'Could not complete: no data',
    }));
  it('could_not_do without a reason', () => {
    for (const reason of [undefined, '', '  '])
      expect(headline(run({ hand_in: { status: 'could_not_do', reason } }))).toEqual({
        kind: 'could_not_do',
        text: 'Could not complete',
      });
  });
  it('ask', () =>
    expect(
      headline(run({ hand_in: { status: 'ask', decision: { title: 'Which cohort?' } } })),
    ).toEqual({
      kind: 'ask',
      text: 'Which cohort?',
    }));
  it('ask without a title gives null', () => {
    expect(headline(run({ hand_in: { status: 'ask', decision: { title: '' } } }))).toBeNull();
    expect(headline(run({ hand_in: { status: 'ask', decision: null } }))).toBeNull();
  });
  it('finding', () =>
    expect(headline(run({ hand_in: { status: 'done', finding: 'It works.' } }))).toEqual({
      kind: 'finding',
      text: 'It works.',
    }));
  it('empty finding gives null', () =>
    expect(
      headline(run({ hand_in: { status: 'done', finding: '' }, answer: 'Hi there.' })),
    ).toBeNull());
  it('no finding key falls back to the answer', () => {
    expect(headline(run({ answer: 'Two papers. More.' }))).toEqual({
      kind: 'fallback',
      text: 'Two papers.',
    });
    expect(headline(run({ answer: '' }))).toBeNull();
  });
});

describe('firstSentence', () => {
  it('strips markdown', () =>
    expect(firstSentence('## Summary\n\nI found **two** [papers](https://x.org). Then more.')).toBe(
      'I found two papers.',
    ));
  it('list item', () => expect(firstSentence('- first item\n- second')).toBe('first item'));
  it('caps long sentences', () => {
    const s = firstSentence('a'.repeat(400) + '.');
    expect(s.length).toBeLessThanOrEqual(300);
    expect(s.endsWith('…')).toBe(true);
  });
});

describe('showsSummary', () => {
  it('true for a completed stage run', () => {
    expect(showsSummary(run())).toBe(true);
    expect(showsSummary(run({ kind: 'role', role: 'leader' }))).toBe(true);
  });
  it.each([
    { kind: 'report' },
    { kind: 'rerun' },
    { kind: 'reply' },
    { role: 'member' },
    { role: 'auditor' },
    { status: 'running' },
    { hand_in: null },
  ])('false for %o', (o) => expect(showsSummary(run(o as Partial<AgentRun>))).toBe(false));
});
