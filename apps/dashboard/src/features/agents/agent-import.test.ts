import { expect, it } from 'vitest';
import type { AgentFile } from '../../api/types';
import {
  STAGE_UNSET,
  draftProblems,
  importNotes,
  matchModel,
  matchSkills,
  providerOf,
} from './agent-import';

const file = (more: Partial<AgentFile> = {}): AgentFile => ({
  name: 'scout',
  description: '',
  instructions: 'Read closely.',
  model: '',
  skills: [],
  connectors: [],
  left_out: [],
  prompt_missing: false,
  ...more,
});
const from = (harness: string, more: Partial<AgentFile> = {}) => ({
  file: file(more),
  harness,
  source: '~/x',
  runtime: '',
});

it('knows a provider by its file ending, or asks', () => {
  expect(['a.toml', 'A.TOML', 'a.json', 'a.agent.md', 'a.md', 'a.txt'].map(providerOf)).toEqual([
    'codex',
    'codex',
    'kiro',
    'copilot',
    '',
    '',
  ]);
});

it('keeps only a model the provider offers', () => {
  const offered = [{ value: 'opus', label: 'Opus' }];
  expect(matchModel('opus', offered)).toBe('opus');
  expect(matchModel('gpt-5.6-codex', offered)).toBe('');
  expect(matchModel('', offered)).toBe('');
});

it('splits skills into the ones the lab has and the rest', () => {
  expect(matchSkills(['Paper-Search', 'stats'], ['paper-search', 'other'])).toEqual({
    found: ['paper-search'],
    missing: ['stats'],
  });
});

it('finds what must be fixed before saving', () => {
  const draft = { name: 'Scout', description: '', instructions: '', stage: '' };
  expect(draftProblems(draft, ['Referee'])).toEqual({});
  expect(
    draftProblems({ ...draft, name: 'é'.repeat(64), description: 'é'.repeat(1000) }, []),
  ).toEqual({});
  expect(draftProblems({ ...draft, name: 'x'.repeat(65) }, []).name).toBe(
    'Use 64 characters or fewer.',
  );
  expect(draftProblems({ ...draft, name: ' SCOUT ' }, ['scout']).name).toBe(
    'An agent with this name already exists.',
  );
  expect(draftProblems({ ...draft, description: 'x'.repeat(1001) }, []).description).toBe(
    'Use 1,000 characters or fewer.',
  );
  expect(draftProblems({ ...draft, instructions: 'é'.repeat(32768) }, [])).toEqual({});
  expect(draftProblems({ ...draft, instructions: 'é'.repeat(32769) }, []).instructions).toBe(
    'Use 64 KB or less.',
  );
  expect(draftProblems({ ...draft, stage: STAGE_UNSET }, [])).toEqual({
    stage: 'Choose a stage, or No stage.',
  });
});

it('says what did not come over', () => {
  expect(importNotes(from('claude', { model: 'opus' }), true, 'opus')).toEqual([]);
  expect(
    importNotes(
      from('codex', {
        prompt_missing: true,
        model: 'gpt-5.6-codex',
        connectors: ['github', 'notion'],
        left_out: ['hooks', 'tools'],
      }),
      false,
      '',
    ),
  ).toEqual([
    'Its prompt is in another file. Paste it into Instructions.',
    'Codex is not connected on your computer. Connect it, or choose another harness.',
    'This agent used gpt-5.6-codex, which is not offered here. It will use the default model.',
    'To set up again: github, notion.',
    'Not imported: hooks, tools.',
  ]);
});
