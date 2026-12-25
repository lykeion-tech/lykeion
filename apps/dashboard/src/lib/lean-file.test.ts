import { expect, it } from 'vitest';
import type { StudyRecord } from '../api/types';
import { leanFileStatus } from './lean-file';

const accepted = 'c6f767de8d8698126664417d4ee957f4fb7284abb673d921be429ac243577762';
const rejected = '3d0933db9aabab679384d52ee37d9d92c41a89e99e4f4a8e10d493646ac3aa19';
const record = (key: string, body: Record<string, unknown>) => ({ key, body }) as StudyRecord;
const run = (over: Record<string, unknown> = {}, key = 'x1') =>
  record(key, { tool: 'check_lean', script_sha256: 'bytes', exit_status: 0, ...over });
const rerun = (exit_status: number, output_sha256: string, of = 'x1') =>
  record('r', { steps: [{ of, exit_status, output_sha256, lean: true }] });

it('reads each status from the records', () => {
  expect(leanFileStatus('bytes', [run()], [])).toBe('builds');
  expect(leanFileStatus('bytes', [run()], [rerun(0, accepted)])).toBe('checked');
  expect(leanFileStatus('bytes', [run()], [rerun(1, rejected)])).toBe('rejected');
});

it('knows nothing of other bytes, a rejected check or a script', () => {
  expect(leanFileStatus('other', [run()], [rerun(0, accepted)])).toBeUndefined();
  expect(leanFileStatus('bytes', [run({ exit_status: 1 })], [])).toBeUndefined();
  expect(leanFileStatus('bytes', [run({ tool: 'run_script' })], [])).toBeUndefined();
  expect(
    leanFileStatus('bytes', [run({ tool: 'run_script' })], [rerun(0, accepted)]),
  ).toBeUndefined();
});

it('takes the newest verdict on these bytes', () => {
  const runs = [run(), run({ script_sha256: 'other' }, 'x2')];
  expect(leanFileStatus('bytes', runs, [rerun(0, accepted), rerun(1, rejected)])).toBe('rejected');
  expect(leanFileStatus('bytes', runs, [rerun(1, rejected), rerun(0, accepted)])).toBe('checked');
  expect(leanFileStatus('bytes', runs, [rerun(0, accepted), rerun(1, rejected, 'x2')])).toBe(
    'checked',
  );
});

it('says rejected when one rerun accepts and rejects the same bytes', () => {
  const both = record('r', {
    steps: [
      { of: 'x1', exit_status: 1, output_sha256: rejected },
      { of: 'x2', exit_status: 0, output_sha256: accepted },
    ],
  });
  expect(leanFileStatus('bytes', [run(), run({}, 'x2')], [both])).toBe('rejected');
});

it('changes nothing for a rerun without a verdict', () => {
  const none = [
    record('r', {}),
    record('r', { steps: null }),
    record('r', { steps: [null] }),
    rerun(124, 'empty'),
    rerun(1, 'timed out'),
    rerun(0, rejected),
    rerun(1, accepted),
  ];
  for (const r of none) {
    expect(leanFileStatus('bytes', [run()], [r])).toBe('builds');
    expect(leanFileStatus('bytes', [run()], [rerun(0, accepted), r])).toBe('checked');
  }
});
