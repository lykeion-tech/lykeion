import { expect, it } from 'vitest';
import { deliveryLine, composerAvailability } from './comment-delivery';

it('explains when saved file messages still need an eligible run', () => {
  expect(deliveryLine(null, { working: true, files: true })).toBe(
    'Saved · files are pending delivery in an eligible run',
  );
  expect(deliveryLine({ how: 'next_run', role: 'leader' }, { working: true, files: true })).toBe(
    'Delivered to the leader',
  );
});

it('waits for acknowledged input rather than treating queued work as delivered', () => {
  expect(deliveryLine(null, { working: true })).toBe('');
  expect(deliveryLine(null, { working: true, unavailable: 'Agent runtime is offline' })).toBe(
    'Pending · Agent runtime is offline',
  );
  expect(deliveryLine({ how: 'next_run', role: 'leader' }, { working: true, who: 'Codex' })).toBe(
    'Delivered to Codex',
  );
});
it('makes closed, cancelled, and run-reply behavior explicit', () => {
  expect(deliveryLine(null, { working: false })).toBe(
    "Comment saved · only the study owner's messages get an agent reply",
  );
  expect(deliveryLine(null, { working: true, cancelled: true })).toBe(
    'Cancelled · will not be delivered',
  );
  expect(deliveryLine({ how: 'running_turn', role: 'leader' }, { working: true })).toBe(
    "Delivered to the leader's running turn",
  );
  expect(deliveryLine({ how: 'member_result', role: 'leader' }, { working: true })).toBe(
    'Given to the leader while it waited on a member',
  );
});
it('reports known queued-runtime and start failures without guessing availability', () => {
  expect(
    composerAvailability(
      'working',
      [{ status: 'queued', runtime_id: 'r' }],
      [{ id: 'r', status: 'offline' }],
    ),
  ).toBe('Agent runtime is offline');
  expect(composerAvailability('working', [{ status: 'failed', runtime_id: null }], [])).toBe(
    'The last agent run failed; waiting for recovery',
  );
  expect(composerAvailability('blocked', [], [])).toBe('');
  expect(composerAvailability('working', [{ status: 'queued', runtime_id: null }], [])).toBe('');
});

it('reports the server offline reason before a queued run is bound to a runtime', () => {
  expect(
    composerAvailability(
      'working',
      [{ status: 'queued', runtime_id: null, queue_reason: 'runtime_offline' }],
      [],
    ),
  ).toBe('Agent runtime is offline');
});

it('prioritizes an active lead over a newer member failure without claiming delivery', () => {
  const unavailable = composerAvailability(
    'working',
    [
      { status: 'running', runtime_id: 'leader-runtime' },
      { status: 'failed', runtime_id: 'member-runtime' },
    ],
    [],
  );
  expect(unavailable).toBe('');
  expect(deliveryLine(null, { working: true, unavailable })).toBe('');
});

it('shows the server upgrade message for a queued frozen comparison', () => {
  const waiting =
    'Waiting for a daemon with output attestation. Upgrade if the daemon does not support frozen comparisons.';
  const run = { status: 'queued', runtime_id: null, requires_output_attestation: true, waiting };
  expect(composerAvailability('working', [run], [])).toBe(waiting);
  expect(
    composerAvailability('working', [{ ...run, requires_output_attestation: false }], []),
  ).toBe('');
});

it('shows why a queued Lean check waits', () => {
  const waiting =
    'Waiting for a machine that can check Lean files. Update Lykeion on this machine.';
  const run = { status: 'queued', runtime_id: null, requires_lean_check: true, waiting };
  expect(composerAvailability('working', [run], [])).toBe(waiting);
  // An older server sends neither field.
  expect(composerAvailability('working', [{ status: 'queued', runtime_id: null }], [])).toBe('');
});

it('reports an agent reply while it is pending, failed or answered', () => {
  const reply = (status: 'queued' | 'running' | 'answered' | 'failed', waiting?: string) => ({
    agent_run_id: 'r1',
    status,
    ...(waiting ? { waiting } : {}),
  });
  expect(deliveryLine(null, { working: false, reply: reply('queued') })).toBe('Agent is replying…');
  expect(deliveryLine(null, { working: false, reply: reply('running') })).toBe(
    'Agent is replying…',
  );
  expect(
    deliveryLine(null, { working: false, reply: reply('queued', 'Agent runtime is offline') }),
  ).toBe('Pending · Agent runtime is offline');
  expect(deliveryLine(null, { working: false, reply: reply('failed') })).toBe(
    'The agent could not reply',
  );
  expect(deliveryLine(null, { working: false, reply: reply('answered') })).toBe('');
  // cancelled and delivered come first
  expect(deliveryLine(null, { working: false, cancelled: true, reply: reply('queued') })).toBe(
    'Cancelled · will not be delivered',
  );
  expect(
    deliveryLine({ how: 'next_run', role: 'leader' }, { working: true, reply: reply('queued') }),
  ).toBe('Delivered to the leader');
});

it('explains an unanswered comment by who sent it', () => {
  expect(deliveryLine(null, { working: false, fromOwner: true })).toBe(
    'Comment saved · no agent has worked on this study yet',
  );
  expect(deliveryLine(null, { working: false, fromOwner: true, agentsRan: true })).toBe(
    'Comment saved',
  );
  expect(deliveryLine(null, { working: false, fromOwner: false, agentsRan: true })).toBe(
    "Comment saved · only the study owner's messages get an agent reply",
  );
  expect(deliveryLine(null, { working: false, fromOwner: false })).toBe(
    "Comment saved · only the study owner's messages get an agent reply",
  );
  expect(deliveryLine(null, { working: true, fromOwner: false })).toBe('');
  expect(deliveryLine(null, { working: false, fromOwner: true, files: true })).toBe(
    'Saved · files are pending delivery in an eligible run',
  );
});

it('says what becomes of a comment on a study and on a proof', () => {
  expect(deliveryLine(null, { working: false, noun: 'study' })).toContain('study owner');
  expect(deliveryLine(null, { working: false, noun: 'proof' })).toBe('Comment saved');
  for (const noun of ['study', 'proof'] as const)
    expect(deliveryLine(null, { working: false, fromOwner: true, noun })).toBe(
      `Comment saved · no agent has worked on this ${noun} yet`,
    );
});
