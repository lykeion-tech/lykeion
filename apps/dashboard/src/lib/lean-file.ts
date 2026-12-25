import type { StudyRecord } from '../api/types';

export type LeanFileStatus = 'builds' | 'checked' | 'rejected';

// The sha256 of the only two outputs that are a verdict, as the server reads
// them (recheckedLean in flow/rerun.go): "Lean check: accepted\n", exit 0, and
// "Lean check: rejected\n", exit 1. Any other step could not be rechecked.
const ACCEPTED = 'c6f767de8d8698126664417d4ee957f4fb7284abb673d921be429ac243577762';
const REJECTED = '3d0933db9aabab679384d52ee37d9d92c41a89e99e4f4a8e10d493646ac3aa19';

/** What Lean said of a file with these bytes. Records come oldest first, as the server lists them. */
export function leanFileStatus(
  sha256: string,
  runs: StudyRecord[],
  reruns: StudyRecord[],
): LeanFileStatus | undefined {
  const checks = runs.filter(
    (r) => r.body.tool === 'check_lean' && r.body.script_sha256 === sha256,
  );
  const keys = new Set<unknown>(checks.map((r) => r.key));
  for (const rerun of [...reruns].reverse()) {
    const steps: unknown[] = Array.isArray(rerun.body.steps) ? rerun.body.steps : [];
    const ended = (exit: number, output: string) =>
      steps.some((step) => {
        const s = step as Record<string, unknown> | null;
        return keys.has(s?.of) && s?.exit_status === exit && s.output_sha256 === output;
      });
    if (ended(1, REJECTED)) return 'rejected';
    if (ended(0, ACCEPTED)) return 'checked';
  }
  return checks.some((r) => r.body.exit_status === 0) ? 'builds' : undefined;
}
