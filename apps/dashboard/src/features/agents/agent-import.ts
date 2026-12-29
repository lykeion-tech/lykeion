import type { AgentFile, RuntimeModel } from '../../api/types';
import { backendLabel } from '../../lib/backends';

/** An agent read from a file. runtime is '' when the person chose the file. */
export interface ImportedAgent {
  file: AgentFile;
  harness: string;
  source: string;
  runtime: string;
}

/** The stage of an import before the person chooses; '' means No stage. */
export const STAGE_UNSET = 'unset';

/** The provider a file name gives away, or '' when the person must say. */
export function providerOf(filename: string): string {
  const name = filename.toLowerCase();
  if (name.endsWith('.toml')) return 'codex';
  if (name.endsWith('.json')) return 'kiro';
  return name.endsWith('.agent.md') ? 'copilot' : '';
}

export function matchSkills(
  names: string[],
  lab: string[],
): { found: string[]; missing: string[] } {
  const inLab = (name: string) => lab.find((s) => s.toLowerCase() === name.toLowerCase());
  return {
    found: names.map(inLab).filter((name) => name !== undefined),
    missing: names.filter((name) => !inLab(name)),
  };
}

export const matchModel = (model: string, offered: RuntimeModel[]): string =>
  offered.some((m) => m.value === model) ? model : '';

/** What the person must know about an import; model is the one the form can use. */
export function importNotes(
  { file, harness }: ImportedAgent,
  connected: boolean,
  model: string,
): string[] {
  return [
    file.prompt_missing && 'Its prompt is in another file. Paste it into Instructions.',
    !connected &&
      `${backendLabel(harness)} is not connected on your computer. Connect it, or choose another harness.`,
    file.model &&
      !model &&
      `This agent used ${file.model}, which is not offered here. It will use the default model.`,
    file.connectors.length > 0 && `To set up again: ${file.connectors.join(', ')}.`,
    file.left_out.length > 0 && `Not imported: ${file.left_out.join(', ')}.`,
  ].filter((note) => typeof note === 'string' && note !== '') as string[];
}

type Draft = { name: string; description: string; instructions: string; stage: string };

/** The server's limits, so that nothing is imported for an agent it would refuse. */
export function draftProblems(draft: Draft, taken: string[]): Partial<Record<keyof Draft, string>> {
  const out: Partial<Record<keyof Draft, string>> = {};
  const name = draft.name.trim();
  if ([...name].length > 64) out.name = 'Use 64 characters or fewer.';
  else if (taken.some((other) => other.toLowerCase() === name.toLowerCase()))
    out.name = 'An agent with this name already exists.';
  if ([...draft.description].length > 1000) out.description = 'Use 1,000 characters or fewer.';
  if (new TextEncoder().encode(draft.instructions).length > 65536)
    out.instructions = 'Use 64 KB or less.';
  if (draft.stage === STAGE_UNSET) out.stage = 'Choose a stage, or No stage.';
  return out;
}
