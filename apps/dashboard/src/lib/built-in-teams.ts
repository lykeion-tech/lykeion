import type { StoreTeam, TeamManifest } from '../api/types';
import { columnName, teamStages } from './studies';

const summaries: Record<string, string> = {
  grounding: 'Finds and reads the sources a study needs, with citations.',
  hypotheses: 'Proposes testable hypotheses, each with what would prove it wrong.',
  experimentation: 'Plans and runs the analysis on your data or public data.',
  validation: 'Checks results and claims against the evidence and points to errors.',
  proof: 'Writes a Lean statement for you to approve, then proves or disproves it.',
};

export const builtInTeams = (rows: StoreTeam[]) =>
  rows
    .filter((team) => team.source === 'shipped')
    .sort((a, b) => teamStages.indexOf(a.stage) - teamStages.indexOf(b.stage));

export const teamSummary = (team: StoreTeam) => summaries[team.stage] ?? team.manifest.description;

const members = ({ leader, members, auditor }: TeamManifest) =>
  [leader, ...members, auditor].filter((member) => member.name);

// "literature-checker" reads "Literature checker".
export const teamAgentLabels = (manifest: TeamManifest) =>
  members(manifest).map(({ name }) => {
    const words = name.replaceAll('-', ' ');
    return words[0]!.toUpperCase() + words.slice(1);
  });

export const turnedOffNote = (team: StoreTeam) =>
  `You’ll choose your own agent or Team for ${team.stage === 'proof' ? 'each proof' : columnName(team.stage)}.`;

export function builtInCount(teams: StoreTeam[], off: ReadonlySet<string>): string {
  const on = teams.filter((team) => !off.has(team.id));
  const agents = on.reduce((sum, team) => sum + members(team.manifest).length, 0);
  return on.length
    ? `${on.length} of ${teams.length} Teams · ${agents} agents`
    : 'No built-in Teams';
}
