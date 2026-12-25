import type { Column, ProofDetail, ProofEntry, ProofRow, ProofVersion } from '../../api/types';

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
export function proofTone(proof: Proof | ProofDetail, me: string) {
  switch (proof.status) {
    case 'proved':
    case 'disproved':
      // A row of the list brings no recheck to look at.
      return 'recheck' in proof && !settled(proof) ? '' : proof.status;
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

// A result that an accepted recheck stands behind: only then has Lean checked it.
export const settled = (proof: ProofDetail) =>
  ['proved', 'disproved'].includes(proof.status) && proof.recheck?.verdict === 'accepted';

// The open question is about one check: no other statement can be approved with it.
export const asksThis = ({ check, open_decision: asked }: ProofDetail) =>
  !!check?.accepted &&
  asked?.statement_check === check.key &&
  asked.statement_sha256 === check.statement_sha256;

export const approver = (proof: ProofDetail, me: string) =>
  proof.approval?.approved_by === me ? 'you' : proof.approval?.approved_by_name || 'its owner';

// Why the daemon's recheck rejected a proof (server/internal/daemon/proof_check.go).
// Its reason "kernel" is every other rejection, and so reads like an unknown one.
const rejections: Record<string, string> = {
  different_statement: 'It has no final theorem that states exactly what was approved.',
  unfinished: 'A part of it isn’t proved, or doesn’t compile.',
  axiom: 'It rests on an axiom that isn’t allowed.',
};
// What the last recheck said, while the proof goes on without a result. It is of
// the solution it checked, and says nothing of a newer one.
export function recheckNotice(proof: ProofDetail): string {
  const { status, stage, recheck } = proof;
  if (!recheck || !['proving', 'rechecking', 'parked', 'waiting'].includes(status)) return '';
  const older = recheck.solution_sha256 !== proof.solution_sha256;
  if (older && (stage === 'validation' || recheck.verdict !== 'rejected')) return '';
  if (recheck.verdict === 'timeout')
    return 'The last recheck ran out of time. That says nothing against the proof.';
  if (status === 'rechecking') return '';
  if (recheck.verdict === 'unreplayable')
    return 'The last proof could not be rechecked: Lean’s extra checker can’t read it.';
  if (recheck.verdict !== 'rejected') return '';
  return `The last recheck rejected ${older ? 'an earlier version' : 'the proof'}. ${rejections[recheck.reason] ?? 'Lean’s checkers didn’t accept it.'}`;
}

// context marks a line such as open or variable: its words say what it does here.
export type Row = {
  words: string;
  lean: string;
  note?: string;
  goals?: string[];
  context?: boolean;
};
const declares = ['def', 'abbrev', 'structure', 'inductive', 'instance', 'theorem'];

export type RowGroup = { title?: string; about?: string; rows: Row[] };

export function rowGroups(proof: ProofDetail, me: string, working: boolean): RowGroup[] {
  const rows = statementRows(proof, me);
  const written = !!(proof.approval ?? proof.check);
  const worded = written && rows.some((r) => r.words && !r.context);
  const statement: RowGroup = {
    title: written ? 'Statement' : undefined,
    about: worded ? 'An agent wrote these words. Only the Lean counts.' : undefined,
    rows,
  };
  if (proof.status === 'approval') return [statement, ...evidence(proof)];
  const steps = stepRows(proof, working);
  if (settled(proof))
    return [statement, { title: 'Steps', about: usedSteps(proof, me), rows: steps }];
  if (!steps.length) return [statement];
  const over = ['not_settled', 'stopped'].includes(proof.status);
  const about = `An agent wrote these steps.${over ? ' They don’t settle the statement.' : ''}`;
  return [statement, { title: 'Steps', about, rows: steps }];
}

function usedSteps(proof: ProofDetail, me: string): string {
  const all = proof.steps.length;
  const used = proof.steps.filter((s) => s.used).length;
  const rest = all - used;
  let counts = '';
  if (all && !used)
    counts = 'The final proof uses none of the agent’s steps. They are in the Lean files. ';
  else if (rest)
    counts = `The final proof uses ${used} of the ${all} steps. The other ${rest === 1 ? 'step is' : `${rest} are`} in the Lean files. `;
  else if (all)
    counts = `The final proof uses ${all === 1 ? 'the one step below' : `all ${all} steps`}. `;
  return `${counts}The final theorem was compared with the statement ${approver(proof, me)} approved. The steps are shown as the agent wrote them.`;
}

// What a statement brings to its approval besides itself.
function evidence({ check }: ProofDetail): RowGroup[] {
  if (!check?.accepted) return [];
  const { examples, close, assumptions } = check;
  const shows =
    assumptions === 'shown' &&
    examples.find(
      (e) => e.name && e.name === check.assumptions_example && declares.includes(e.kind),
    );
  const groups: RowGroup[] = [];
  if (examples.length)
    groups.push({
      title: 'Examples',
      about:
        'Lean checked these examples. They test the definitions and don’t prove the statement. An agent wrote these words.',
      rows: entryRows(examples),
    });
  if (close.length)
    groups.push({
      title: 'Close theorems',
      about: 'Mathlib already proves these. An agent chose them.',
      rows: close.map((m) => ({ words: m.name, lean: m.statement })),
    });
  groups.push({
    title: 'Assumptions',
    about: shows
      ? 'The agents say this example shows that the assumptions can all hold at once. Lean checked the example, not that claim.'
      : assumptions === 'none'
        ? 'The agents say this statement has no assumptions.'
        : 'Nobody showed that the assumptions can all hold at once.',
    rows: shows ? entryRows([shows]) : [],
  });
  return groups;
}

function entryRows(entries: ProofEntry[], note?: (e: ProofEntry) => string | undefined): Row[] {
  return entries.map((e) => {
    const context = !declares.includes(e.kind);
    // An end closes what came before it.
    const words = !context ? e.words : e.kind === 'end' ? '' : 'Applies to what follows';
    return { words, lean: e.lean, context, note: context ? undefined : note?.(e) };
  });
}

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
  return entryRows(
    entries,
    (e) => (e.name === 'Statement' ? by : approval && 'Approved with the statement') || undefined,
  );
}

// working: an agent runs now, not only waits for a machine.
export function stepRows(proof: ProofDetail, working: boolean): Row[] {
  if (settled(proof))
    return proof.steps
      .filter((s) => s.used)
      .map((s) => ({ words: s.words, lean: s.lean, note: 'Checked by Lean' }));
  const next = proof.steps.findIndex((s) => !s.done);
  return proof.steps.map((s, i) => ({
    words: s.words,
    lean: s.lean,
    goals: s.done ? [] : s.goals,
    note: s.done
      ? proof.status === 'not_settled'
        ? undefined
        : 'Builds in Lean'
      : proof.status !== 'proving'
        ? 'Not finished'
        : i === next || s.goals.length
          ? working
            ? 'Agent working on this'
            : 'Not finished'
          : 'Waiting for the step above',
  }));
}
