import type { ProofDetail, ProofRow, ProofVersion } from '../../api/types';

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
