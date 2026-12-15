import type { AgentRun } from '../../api/types';

export type Headline = { kind: 'finding' | 'fallback' | 'could_not_do' | 'ask'; text: string };

export const listHeading = {
  grounding: 'Sources',
  hypotheses: 'Sources',
  experimentation: 'Files and values',
  validation: 'Sources',
} as const satisfies Record<'grounding' | 'hypotheses' | 'experimentation' | 'validation', string>;

const MAX = 300;

// The first sentence of the first prose paragraph, as plain text.
export function firstSentence(markdown: string): string {
  const line = markdown.split('\n').find((l) => l.trim() && !/^\s*(#|```|---)/.test(l)) ?? '';
  const text = line
    .replace(/^\s*(?:[-*+]|\d+[.)]|>)\s+/, '')
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/[*_`~]+/g, '')
    .replace(/\s+/g, ' ')
    .trim();
  const sentence = text.match(/^.*?[.!?](?=\s|$)/)?.[0] ?? text;
  return sentence.length > MAX ? sentence.slice(0, MAX - 1).trimEnd() + '…' : sentence;
}

export function showsSummary(run: AgentRun): boolean {
  return (
    run.status === 'completed' &&
    (run.kind === undefined || run.kind === 'role') &&
    (run.role === 'agent' || run.role === 'leader') &&
    Boolean(run.hand_in)
  );
}

export function headline(run: AgentRun): Headline | null {
  const h = run.hand_in;
  if (!h) return null;
  if (h.status === 'could_not_do') return { kind: 'could_not_do', text: `Could not complete: ${h.reason}` };
  if (h.status === 'ask') {
    return { kind: 'ask', text: String((h.decision as { title?: string } | null)?.title ?? '') };
  }
  if (typeof h.finding === 'string' && h.finding) return { kind: 'finding', text: h.finding };
  if ('finding' in h) return null;
  const text = firstSentence(run.answer ?? '');
  return text ? { kind: 'fallback', text } : null;
}
