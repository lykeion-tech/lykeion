import type { Column } from '../api/types';
import { columnName } from './studies';

const listed = new Intl.ListFormat('en-GB');

// What to do about the stages nobody works because their built-in Team is off.
export function stageGapNote(stages: Column[]): string {
  if (!stages.length) return '';
  const leave = stages.length === 1 ? 'that stage' : 'those stages';
  return `Choose an agent or Team for ${listed.format(stages.map(columnName))}, or leave ${leave} out.`;
}
