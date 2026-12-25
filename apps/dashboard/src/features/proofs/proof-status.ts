import type { Column, ProofDetail, ProofRow, ProofVersion } from '../../api/types';

type Proof = Pick<ProofRow, 'status' | 'owner_id' | 'owner_name'> & {
  steps: ProofRow['steps'] | ProofDetail['steps'];
  may_approve?: boolean;
};

const labels: Record<string, string> = {
  background: 'Looking for background',
  statement: 'Writing the statement',
  rechecking: 'Rechecking',
  parked: 'Parked',
  waiting: 'Waiting',
  proved: 'Proved',
  disproved: 'Disproved',
  not_settled: 'Not settled',
  stopped: 'Stopped',
};

const asksMe = (proof: Proof, me: string) => proof.may_approve ?? proof.owner_id === me;

export function proofStatusLabel(proof: Proof, me: string): string {
  if (proof.status === 'approval')
    return asksMe(proof, me) ? 'Needs your approval' : `Waiting for ${proof.owner_name}`;
  if (proof.status === 'proving') {
    const { done, total } = Array.isArray(proof.steps)
      ? { done: proof.steps.filter((s) => s.done).length, total: proof.steps.length }
      : proof.steps;
    return total ? `Proving (${done} of ${total} steps)` : 'Proving';
  }
  return labels[proof.status] ?? 'Status unknown';
}

// Green belongs to Proved alone; Disproved is a result too, so it is no error.
export function proofTone(proof: Proof, me: string) {
  switch (proof.status) {
    case 'proved':
    case 'disproved':
      return proof.status;
    case 'approval':
      return asksMe(proof, me) ? 'needed' : '';
    case 'background':
    case 'statement':
    case 'proving':
    case 'rechecking':
      return 'running';
  }
  return '';
}

export const leanName = (toolchain: string) =>
  `Lean ${toolchain.split(':').pop()!.replace(/^v/, '')}`;

export const mathlibName = (v: Pick<ProofVersion, 'mathlib_revision' | 'mathlib_commit'>) =>
  `Mathlib ${
    v.mathlib_revision === v.mathlib_commit
      ? v.mathlib_commit.slice(0, 7)
      : v.mathlib_revision.replace(/^v(?=\d)/, '')
  }`;

export const proofStages: Column[] = ['grounding', 'hypotheses', 'experimentation', 'validation'];
export const proofStageName = (stage: string) =>
  ({
    grounding: 'Background',
    hypotheses: 'Statement',
    experimentation: 'Proof',
    validation: 'Recheck',
  })[stage] ?? stage;

type Row = { words: string; lean: string; note?: string; goals?: string[]; context?: boolean };
const declares = ['def', 'abbrev', 'structure', 'inductive', 'instance', 'theorem'];

// The statement in force, else its latest draft, else what was asked.
export function statementRows(proof: ProofDetail, me: string): Row[] {
  const { approval, check } = proof;
  const text = approval?.statement ?? check?.statement;
  if (!text)
    return [
      proof.asked_in === 'lean'
        ? { words: '', lean: proof.asked }
        : { words: proof.asked, lean: '' },
    ];
  const by =
    approval &&
    (approval.approved_by === me
      ? 'You approved this statement'
      : `Approved by ${approval.approved_by_name}`);
  // The words are the check's, so a check of another text explains nothing.
  const entries = !approval || approval.check === check?.key ? (check?.entries ?? []) : [];
  if (!entries.length) return [{ words: '', lean: text, note: by || undefined }];
  return entries.map((e) => {
    const context = !declares.includes(e.kind);
    const note = e.name === 'Statement' ? by : approval && 'Approved with the statement';
    // An end closes what came before it.
    const words = !context ? e.words : e.kind === 'end' ? '' : 'Applies to what follows';
    return { words, lean: e.lean, context, note: context ? undefined : note || undefined };
  });
}

// working: an agent runs now, not only waits for a machine.
export function stepRows(proof: ProofDetail, working: boolean): Row[] {
  if (['proved', 'disproved'].includes(proof.status))
    return proof.steps
      .filter((s) => s.used)
      .map((s) => ({ words: s.words, lean: s.lean, note: 'Checked by Lean' }));
  const next = proof.steps.findIndex((s) => !s.done);
  return proof.steps.map((s, i) => ({
    words: s.words,
    lean: s.lean,
    goals: s.done ? [] : s.goals,
    note: s.done
      ? 'Builds in Lean'
      : proof.status !== 'proving'
        ? 'Not finished'
        : i === next || s.goals.length
          ? working
            ? 'Agent working on this'
            : 'Not finished'
          : 'Waiting for the step above',
  }));
}
