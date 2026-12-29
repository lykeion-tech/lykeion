import { expect, it } from 'vitest';
import type { StoreTeam, TeamManifest, TeamMember } from '../api/types';
import {
  builtInCount,
  builtInTeams,
  teamAgentLabels,
  teamSummary,
  turnedOffNote,
} from './built-in-teams';

const member = (name: string) => ({ name }) as TeamMember;
const manifest = (over: Partial<TeamManifest> = {}): TeamManifest => ({
  name: 'Grounding Team',
  description: 'From the manifest',
  domain: '',
  stage: 'grounding',
  leader: member('leader'),
  auditor: member('auditor'),
  members: [member('searcher'), member('literature-checker')],
  criteria: [],
  steps: 1,
  ...over,
});
const team = (stage: string, over: Partial<StoreTeam> = {}) =>
  ({
    id: stage,
    name: `${stage} Team`,
    stage,
    source: 'shipped',
    manifest: manifest(),
    ...over,
  }) as StoreTeam;

it('lists the built-in Teams in the order of the stages, Proof last', () => {
  const rows = [
    team('proof'),
    team('validation'),
    team('grounding', { id: 'own', source: 'uploaded' }),
    team('grounding'),
    team('hypotheses'),
  ];
  expect(builtInTeams(rows).map((row) => row.id)).toEqual([
    'grounding',
    'hypotheses',
    'validation',
    'proof',
  ]);
});

it('names the agents of a Team, without an auditor where it has none', () => {
  expect(teamAgentLabels(manifest())).toEqual([
    'Leader',
    'Searcher',
    'Literature checker',
    'Auditor',
  ]);
  expect(teamAgentLabels(manifest({ auditor: member('') }))).toEqual([
    'Leader',
    'Searcher',
    'Literature checker',
  ]);
});

it('describes a Team by its stage, or in its own words', () => {
  expect(teamSummary(team('grounding'))).toBe(
    'Finds and reads the sources a study needs, with citations.',
  );
  expect(teamSummary(team('outreach'))).toBe('From the manifest');
});

it('counts the Teams and agents that are on', () => {
  const teams = [team('grounding'), team('validation')];
  expect(builtInCount(teams, new Set())).toBe('2 of 2 Teams · 8 agents');
  expect(builtInCount(teams, new Set(['validation']))).toBe('1 of 2 Teams · 4 agents');
  expect(builtInCount(teams, new Set(['grounding', 'validation']))).toBe('No built-in Teams');
});

it('says what turning a Team off means', () => {
  expect(turnedOffNote(team('grounding'))).toBe(
    'You’ll choose your own agent or Team for Grounding.',
  );
  expect(turnedOffNote(team('proof'))).toBe('You’ll choose your own agent or Team for each proof.');
});
