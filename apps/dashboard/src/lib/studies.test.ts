import { describe, expect, it } from 'vitest';
import * as studies from './studies';
import { notebookCells } from './notebook';
import { prefixFromSlug, randomWorkspaceName, slugFrom } from './studies';

describe('removed features', () => {
  it('removed features are gone', () => {
    for (const name of ['focusLabel', 'focusPlaceholder', 'gateLabel', 'unblockActions'])
      expect(Object.keys(studies)).not.toContain(name);
  });
});

describe('workspace naming', () => {
  it('makes a slug the server accepts', () => {
    expect(slugFrom('Beta-cell lab')).toBe('beta-cell-lab');
    expect(slugFrom('  Ünïcode & Co. 2026 ')).toBe('n-code-co-2026');
    expect(slugFrom('x')).toBe('');
    expect(slugFrom('a'.repeat(60))).toHaveLength(39);
    expect(slugFrom('--Lab--')).toBe('lab');
  });
  it('derives the card prefix from the slug as the server does', () => {
    expect(prefixFromSlug('beta-cell-lab')).toBe('BETA');
    expect(prefixFromSlug('ab-12')).toBe('AB');
    expect(prefixFromSlug('a1')).toBe('LYK');
    expect(prefixFromSlug('')).toBe('LYK');
  });
  it('suggests a name whose slug is valid', () => {
    const name = randomWorkspaceName(() => 0);
    expect(name).toBeTruthy();
    expect(slugFrom(name)).toMatch(/^[a-z0-9][a-z0-9-]{1,38}$/);
    expect(randomWorkspaceName(() => 0.999)).not.toBe(name);
  });
});

import { boardColumnOf, boardColumns, endLabel, stopReason, stoppedReason, groupByColumn, matchesFilters, roleLabel, stateLabel, studyNumber, timeAgo } from './studies';
import type { Card } from '../api/types';

function card(extra: Partial<Card> = {}): Card {
  return {
    id: 'c',
    workspace_id: 'w',
    number: 1,
    title: 't',
    question: 'q',
    research_id: null,
    assignee_type: null,
    assignee_id: null,
    owner_id: 'u1',
    deadline: null,
    spent_usd: 0,
    board_column: 'grounding',
    state: 'working',
    flag: '',
    ending: '',
    end_reason: '',
    rounds: 0,
    version: 1,
    created_at: '2026-10-15T10:00:00Z',
    updated_at: '2026-10-15T10:00:00Z',
    round: 1,
    handoff_note: '',
    gating_until: null,
    position: 1,
    queued: false,
    role: '',
    pack_id: null,
    block_kind: '',
    hold_text: '',
    scope_from: 'grounding',
    scope_to: 'validation',
    teams: {},
    redos: 0,
    off_label: [],
    attachments: [],
    services: [],
    ...extra,
  };
}

describe('board columns', () => {
  it('orders the six columns with Blocked after Done', () => {
    expect(boardColumns.map((c) => c.name)).toEqual([
      'Grounding',
      'Hypotheses',
      'Experimentation',
      'Validation',
      'Done',
      'Blocked',
    ]);
  });
  it('shows a flagged active study in Blocked, and back in its column once the flag clears', () => {
    expect(boardColumnOf(card({ flag: 'escalated' }))).toBe('blocked');
    expect(boardColumnOf(card({ flag: '' }))).toBe('grounding');
    expect(boardColumnOf(card({ state: 'blocked', block_kind: 'low_score' }))).toBe('blocked');
    expect(boardColumnOf(card({ state: 'done' }))).toBe('done');
    expect(boardColumnOf(card({ state: 'working', board_column: 'grounding' }))).toBe('grounding');
    expect(
      boardColumnOf(card({ flag: 'escalated', ending: 'stopped', board_column: 'done' })),
    ).toBe('done');
  });
  it('groups completed studies in Done without moving active or blocked studies', () => {
    const completed = studies.stages.map((stage) =>
      card({ id: `done-${stage}`, board_column: stage, state: 'done' }),
    );
    const active = card({ id: 'active', state: 'working', board_column: 'grounding' });
    const blocked = card({ id: 'blocked', state: 'blocked', board_column: 'validation' });
    const grouped = groupByColumn([...completed, active, blocked]);
    expect(grouped.done.map((item) => item.id).sort()).toEqual(
      completed.map((item) => item.id).sort(),
    );
    expect(grouped.grounding.map((item) => item.id)).toEqual(['active']);
    expect(grouped.blocked.map((item) => item.id)).toEqual(['blocked']);
  });
  it('orders every column by creation time, newest first', () => {
    const g = groupByColumn([
      card({
        id: 'b',
        board_column: 'hypotheses',
        position: 2,
        number: 1,
        created_at: '2026-10-16T10:00:00Z',
      }),
      card({
        id: 'a',
        board_column: 'hypotheses',
        position: -1,
        number: 5,
        created_at: '2026-10-15T10:00:00Z',
      }),
      card({
        id: 'c',
        board_column: 'hypotheses',
        position: 2,
        number: 0,
        created_at: '2026-10-17T10:00:00Z',
      }),
      card({ id: 'old-done', board_column: 'done', created_at: '2026-10-15T10:00:00Z' }),
      card({ id: 'new-done', board_column: 'done', created_at: '2026-10-17T10:00:00Z' }),
      card({ id: 'x', flag: 'escalated' }),
    ]);
    expect(g.hypotheses.map((c) => c.id)).toEqual(['c', 'b', 'a']);
    expect(g.blocked.map((c) => c.id)).toEqual(['x']);
    expect(g.done.map((c) => c.id)).toEqual(['new-done', 'old-done']);
  });
});

describe('study labels', () => {
  it('numbers studies with the workspace prefix', () => {
    expect(studyNumber({ display_prefix: 'BETA' }, { number: 38 })).toBe('BETA-38');
    expect(studyNumber(undefined, { number: 2 })).toBe('LYK-2');
  });
  it('names the state, the ending and the role', () => {
    expect(stateLabel(card({ state: 'done' }))).toBe('Done');
    expect(stateLabel(card({ ending: 'released' }))).toBe('');
    expect(endLabel(card({ ending: 'stopped', end_reason: 'no usable data' }))).toBe('Stopped');
    expect(endLabel(card({ ending: 'released' }))).toBe('Released');
    expect(stoppedReason(card({ ending: 'stopped', end_reason: 'no usable data' }))).toBe(
      'no usable data',
    );
    expect(stoppedReason(card({ ending: 'stopped', end_reason: 'Stopped by user' }))).toBe('');
    expect(stoppedReason(card({ ending: 'released', end_reason: 'done' }))).toBe('');
    expect(stoppedReason(card({ ending: '', end_reason: '' }))).toBe('');
    expect(stopReason('  too little data  ')).toBe('too little data');
    expect(stopReason('   ')).toBe('Stopped by user');
    expect(roleLabel('literature-scout')).toBe('Literature scout');
    expect(studies.runLabel({ kind: 'report', role: 'reporter', agent_name: 'Leader' })).toBe(
      'Report',
    );
    expect(studies.runLabel({ kind: 'role', role: 'leader', agent_name: 'Leader' })).toBe('Leader');
    expect(studies.runLabel({ kind: 'role', role: 'rerun', agent_name: null })).toBe('Rerun');
    expect(roleLabel('reporter')).toBe('Report');
    expect(roleLabel('replier')).toBe('Reply');
  });
  it('says how long ago', () => {
    const now = Date.parse('2026-10-15T12:00:00Z');
    expect(timeAgo('2026-10-15T11:59:30Z', now)).toBe('just now');
    expect(timeAgo('2026-10-15T11:56:00Z', now)).toBe('4m ago');
    expect(timeAgo('2026-10-15T10:00:00Z', now)).toBe('2h ago');
    expect(timeAgo('2026-10-13T12:00:00Z', now)).toBe('2d ago');
  });
});

describe('study filters', () => {
  it('filters by column, state, flag and owner', () => {
    const queued = card({ queued: true, role: 'scoper' });
    const blocked = card({ flag: 'escalated', owner_id: 'u2' });
    expect(matchesFilters(blocked, { Column: ['blocked'] })).toBe(true);
    expect(matchesFilters(blocked, { Column: ['grounding'] })).toBe(false);
    expect(matchesFilters(queued, { Flag: ['queued'] })).toBe(true);
    expect(matchesFilters(blocked, { Flag: ['queued'] })).toBe(false);
    expect(matchesFilters(blocked, { Owner: ['u2'], State: ['working'] })).toBe(true);
    expect(matchesFilters(blocked, { Owner: ['u1'] })).toBe(false);
    expect(matchesFilters(blocked, {})).toBe(true);
  });
});

import { blockLabel, eventText, transcript, studyActivity, groupStudyActivity } from './studies';
import type { AgentRun, BlockKind, Comment, LykEvent, StudyRecord } from '../api/types';

const rec = (kind: string, body: Record<string, unknown>, key = ''): StudyRecord => ({
  id: kind,
  card_id: 'c',
  board_column: 'grounding',
  round: 1,
  kind,
  role: 'literature-scout',
  key,
  body,
  blob_key: '',
  agent_run_id: null,
  superseded_at: null,
  created_at: '2026-10-15T10:00:00Z',
});
const lykEvent = (type: string, payload: Record<string, unknown>, at: string): LykEvent => ({
  id: 1,
  workspace_id: 'w',
  card_id: 'c',
  type,
  actor_type: 'system',
  actor_id: null,
  payload,
  created_at: at,
});

describe('study activity groups', () => {
  it('groups consecutive activity lines, preserving boundaries and chronological order', () => {
    const lines = [
      { kind: 'event' as const, id: 1, at: '2026-10-15T10:00:00Z', text: 'Created' },
      { kind: 'event' as const, id: 2, at: '2026-10-15T10:01:00Z', text: 'Delegated' },
      { kind: 'run' as const, at: '2026-10-15T10:02:00Z', run: { id: 'run' } as AgentRun },
      { kind: 'event' as const, id: 3, at: '2026-10-15T10:03:00Z', text: 'Completed' },
    ];
    const result = groupStudyActivity(lines);
    expect(result.map((item) => item.kind)).toEqual(['activity-group', 'run', 'activity-group']);
    expect(result[0]).toMatchObject({ items: [{ text: 'Created' }, { text: 'Delegated' }] });
    expect(result[2]).toMatchObject({ items: [{ text: 'Completed' }] });
  });
});

describe('study activity', () => {
  it('includes generated output records but not internal rerun files', () => {
    const output = { ...rec('output', { name: 'result.csv' }), id: 'out', agent_run_id: 'run' };
    const rerun = { ...rec('rerun_output', { name: 'internal.csv' }), id: 'rerun' };
    expect(studyActivity([], [output, rerun], () => 'Curie').map((item) => item.text)).toEqual([
      'Curie generated result.csv',
    ]);
  });
  it('records an auditor starting review only when the auditor run starts', () => {
    const queued = {
      ...lykEvent(
        'agent_run.queued',
        { role: 'auditor', agent_run_id: 'audit' },
        '2026-10-15T10:00:00Z',
      ),
      id: 1,
    };
    const started = {
      ...lykEvent(
        'agent_run.started',
        { role: 'auditor', agent_run_id: 'audit' },
        '2026-10-15T10:01:00Z',
      ),
      id: 2,
    };
    const member = {
      ...lykEvent(
        'agent_run.started',
        { role: 'member', agent_run_id: 'member' },
        '2026-10-15T10:02:00Z',
      ),
      id: 3,
    };
    expect(studyActivity([queued, member], [], () => '')).toEqual([]);
    expect(
      studyActivity([queued, started, member], [], () => 'Curie').map((item) => item.text),
    ).toEqual(['Curie started reviewing']);
  });
  it('shows creation, real stage changes, delegation and study completion without routine events', () => {
    const event = (
      id: number,
      type: string,
      payload: Record<string, unknown>,
      actor_type: LykEvent['actor_type'] = 'system',
      actor_id: string | null = null,
    ): LykEvent => ({
      ...lykEvent(type, payload, `2026-10-15T10:0${id}:00Z`),
      id,
      actor_type,
      actor_id,
    });
    const events = [
      event(1, 'card.created', {}, 'user', 'u1'),
      event(2, 'agent_run.queued', { column: 'grounding' }),
      event(3, 'card.steered', { column: 'grounding', state: 'blocked' }),
      event(4, 'card.steered', { column: 'hypotheses', state: 'working' }),
      event(5, 'card.steered', { column: 'hypotheses', state: 'working' }),
      event(6, 'card.steered', { column: 'hypotheses', state: 'done' }),
    ];
    const delegation = {
      ...rec('delegation', { member: 'Scout', step: 'Check sources' }),
      id: 'd',
      created_at: '2026-10-15T10:03:30Z',
    };
    expect(
      studyActivity(events, [delegation], (id) => (id === 'u1' ? 'Diego' : '')).map((x) => x.text),
    ).toEqual([
      'Diego created this study',
      'Leader delegated to Scout',
      'Moved from Grounding to Hypotheses',
      'Study completed',
    ]);
  });
  it('does not invent a source stage or a completion for stopped studies', () => {
    const events = [
      lykEvent('card.steered', { column: 'validation', state: 'working' }, '2026-10-15T10:00:00Z'),
      lykEvent(
        'card.steered',
        { column: 'done', state: 'stopped', ending: 'stopped' },
        '2026-10-15T10:01:00Z',
      ),
    ];
    expect(studyActivity(events, [], () => '')).toEqual([]);
  });
});

describe('stages and blocks', () => {
  it('names the block reason', () => {
    const kinds: BlockKind[] = ['', 'low_score', 'decision', 'parked'];
    expect(kinds.map(blockLabel)).toEqual(['', 'low score', 'Waiting on a decision', 'Parked']);
  });
});

describe('records and transcript', () => {
  it('shows runs a machine has taken or retained legacy history, never a queued one, in start order', () => {
    const run = (id: string, extra: object) =>
      ({
        id,
        created_at: '2026-11-01T10:00:00Z',
        started_at: null,
        status: 'queued',
        ...extra,
      }) as AgentRun;
    const entries = transcript(
      [],
      [
        run('queued', {}),
        run('retried', { first_started_at: '2026-11-01T10:02:00Z' }),
        run('running', { started_at: '2026-11-01T10:01:00Z', status: 'running' }),
        run('preparing', { dispatched_at: '2026-11-01T10:05:00Z', status: 'dispatched' }),
        run('legacy', {
          status: 'completed',
          legacy_unverified_started: true,
          completed_at: '2026-11-01T10:03:00Z',
        }),
        run('never-started-failure', {
          status: 'failed',
          dispatched_at: '2026-11-01T10:03:30Z',
          completed_at: '2026-11-01T10:04:00Z',
        }),
      ],
      [],
    );
    expect(entries.map((entry) => entry.kind === 'run' && entry.run.id)).toEqual([
      'running',
      'retried',
      'legacy',
      'preparing',
    ]);
  });

  it('merges Jev lines into the activity in time order', () => {
    const comment = {
      id: 'k',
      card_id: 'c',
      author_id: 'u',
      body: 'hi',
      created_at: '2026-11-03T10:01:00Z',
    } as Comment;
    const entries = transcript(
      [comment],
      [],
      [lykEvent('card.edited', {}, '2026-11-03T10:03:00Z')],
      [{ at: '2026-11-03T10:02:00Z', text: 'Jev reviewed Grounding', column: 'grounding' }],
    );
    expect(entries.map((entry) => entry.kind)).toEqual(['comment', 'jev', 'event']);
    expect(entries[1]).toEqual({
      kind: 'jev',
      at: '2026-11-03T10:02:00Z',
      text: 'Jev reviewed Grounding',
      column: 'grounding',
    });
  });
  it('names the events that become transcript lines', () => {
    expect(eventText(lykEvent('card.started', { column: 'grounding' }, ''))).toBe(
      'Started in Grounding',
    );
    expect(eventText(lykEvent('card.steered', { path: '/api/cards/c/resume' }, ''))).toBe(
      'Resumed',
    );
    expect(eventText(lykEvent('card.steered', { path: '/api/cards/c/stop' }, ''))).toBe('');
    expect(eventText(lykEvent('card.escalated', {}, ''))).toBe('Escalated: waiting for a person');
    expect(eventText(lykEvent('record.created', {}, ''))).toBe('');
  });
  it('merges comments, runs and events in time order', () => {
    const comment = {
      id: 'k',
      card_id: 'c',
      author_id: 'u',
      body: 'hi',
      created_at: '2026-10-15T10:02:00Z',
    } as Comment;
    const run = {
      id: 'r',
      status: 'completed',
      started_at: '2026-10-15T10:01:00Z',
      created_at: '2026-10-15T10:00:30Z',
    } as AgentRun;
    const events = [
      lykEvent('card.started', { column: 'grounding' }, '2026-10-15T10:00:00Z'),
      lykEvent('record.created', {}, '2026-10-15T10:01:30Z'),
    ];
    expect(transcript([comment], [run], events).map((e) => e.kind)).toEqual([
      'event',
      'run',
      'comment',
    ]);
  });
});

import { blockBadge, blockedActions, blockedMessage } from './studies';

describe('composer actions', () => {
  it('offers only Comment on a blocked study, and only to its owner', () => {
    const blocked = card({ state: 'blocked', block_kind: 'low_score', owner_id: 'u1' });
    expect(blockedActions(blocked, 'u1')).toEqual(['comment']);
    expect(blockedActions(blocked, 'u2')).toEqual([]);
    expect(blockedActions(card({ owner_id: 'u1' }), 'u1')).toEqual([]);
  });
  it('sends a question to Decisions and keeps a parked study owner-only', () => {
    const asked = card({ state: 'blocked', block_kind: 'decision', owner_id: 'u1' });
    expect(blockedActions(asked, 'u1')).toEqual([]);
    expect(blockedMessage(asked)).toBe('The agent asked you a question: answer it in Decisions.');
    const parked = card({ state: 'blocked', block_kind: 'parked', owner_id: 'u1' });
    expect(blockedActions(parked, 'u2')).toEqual([]);
    expect(blockedActions(parked, 'u1')).toEqual(['comment']);
    expect(blockedMessage(parked)).toBe('Parked. Redo this stage to continue.');
    expect(blockBadge(parked)).toBe('Parked');
  });
});

import { groupDaemons } from '../features/machines/machines';
import type { Runtime } from '../api/types';

describe('machines', () => {
  const rt = (extra: Partial<Runtime>): Runtime => ({
    id: 'r',
    workspace_id: 'w',
    owner_id: 'u',
    daemon_id: 'd1',
    harness: 'claude',
    device_name: 'Mac',
    custom_name: null,
    status: 'online',
    last_seen_at: '2026-10-15T10:00:00Z',
    max_concurrent: 1,
    created_at: '2026-10-15T09:00:00Z',
    active_runs: 0,
    cli_version: '',
    os: '',
    arch: '',
    kernel: '',
    language: '',
    bases: {},
    ...extra,
  });
  it('groups runtimes by daemon, names them, and lists online machines first', () => {
    const daemons = groupDaemons([
      rt({
        id: 'a',
        daemon_id: 'd2',
        device_name: 'ben-laptop',
        status: 'offline',
        last_seen_at: '2026-10-12T10:00:00Z',
      }),
      rt({ id: 'b', harness: 'codex', custom_name: 'Lab workstation', active_runs: 2 }),
      rt({ id: 'c', last_seen_at: '2026-10-15T11:00:00Z' }),
    ]);
    expect(daemons.map((d) => d.name)).toEqual(['Lab workstation', 'ben-laptop']);
    expect(daemons[0]!.runtimes.map((r) => r.harness)).toEqual(['claude', 'codex']);
    expect(daemons[0]!.online).toBe(true);
    expect(daemons[0]!.lastSeen).toBe('2026-10-15T11:00:00Z');
    expect(daemons[0]!.activeRuns).toBe(2);
    expect(daemons[1]!.activeRuns).toBe(0);
    expect(daemons[1]!.online).toBe(false);
  });
});

describe('flow records and Inbox sentences', () => {
  it('counts a study whose run waits on a machine as waiting, not working', () => {
    const card = (over: {
      role?: string;
      queued?: boolean;
      waiting?: string;
      ending?: string;
    }) => ({
      role: 'scoper',
      queued: false,
      waiting: '',
      ending: '',
      ...over,
    });
    expect(
      studies.boardActivity([
        card({}),
        card({ waiting: 'Waiting for laptop: it is offline.' }),
        card({ queued: true }),
        card({ role: '' }),
        card({ ending: 'stopped', waiting: 'Waiting for laptop: it is offline.' }),
      ]),
    ).toEqual({ working: 1, waiting: 1 });
  });
  it('titles an Inbox item by its study, or by what it is when it has none', () => {
    expect(studies.inboxTitle({ kind: 'blocked' }, 'Why?')).toBe('Why?');
    expect(studies.inboxTitle({ kind: 'waiting_for_machine' })).toBe('Waiting for machine');
    expect(studies.inboxTitle({ kind: 'blocked' })).toBe('Study');
  });
  it('labels the Validation decisions', () => {
    const at = (kind: any, cause?: string) => studies.inboxText({ kind, cause, text: 'x' }, 'S');
    expect(at('needs_decision', 'all_withdrawn')).toBe('S: Everything withdrawn');
    expect(at('needs_decision', 'validation_invalid')).toBe('S: Validation found invalid results');
    expect(at('needs_decision', 'could_not_do')).toBeNull();
  });
  it('leaves the server text alone when it does not fit', () => {
    expect(studies.inboxText({ kind: 'no_tool', text: 'found nothing' }, 'S')).toBeNull();
    expect(studies.inboxText({ kind: 'agent_decision', text: 'Asked a question' }, 'S')).toBeNull();
  });
  it('lifts the criterion and the need out of the server sentence', () => {
    expect(
      studies.inboxText(
        { kind: 'no_tool', text: 'found no skill or connector that fits what it needed: a parser' },
        'S',
      ),
    ).toBe("S's agent found no skill or connector for: a parser");
  });
});


describe('Grounding criteria and review blocks', () => {
  it('knows when the scope covers a stage', () => {
    const covers = studies.coversStage;
    expect(covers('grounding', { from: 'grounding', to: 'validation' }, [])).toBe(true);
    expect(covers('grounding', { from: 'hypotheses', to: 'validation' }, [])).toBe(false);
    expect(covers('experimentation', { from: 'grounding', to: 'hypotheses' }, [])).toBe(false);
    expect(covers('grounding', null, ['grounding'])).toBe(true);
    expect(covers('grounding', null, ['hypotheses'])).toBe(false);
  });
  it('words a review block', () => {
    expect(
      studies.inboxText(
        {
          kind: 'blocked',
          text: "Study #3's grounding column failed Jev's review again after its redo. Still failing: paper P1 (meets every criterion). Comment on the study to tell the Team what to fix.",
        },
        '#3',
      ),
    ).toBe("#3's Grounding column failed review again and is waiting for you");
    expect(
      studies.inboxText(
        {
          kind: 'blocked',
          text: "Study #3's grounding column failed Jev's review twice: paper P1. Comment on the study.",
        },
        '#3',
      ),
    ).toBe("#3's Grounding column failed review again and is waiting for you");
    expect(studies.inboxText({
      kind: 'blocked', text: "Study #3's Grounding column failed review again after its redo.",
    }, '#3')).toBe("#3's Grounding column failed review again and is waiting for you");
    expect(studies.inboxText({
      kind: 'scoring_unavailable', text: 'The server could not read your saved TypeSafe key.',
    }, '#3')).toBe("#3: Lykeion couldn't read your saved TypeSafe key and will retry");
    expect(studies.inboxText({
      kind: 'scoring_unavailable', text: 'Scoring is unavailable. Lykeion keeps retrying. The recall search could not finish.',
    }, '#3')).toBe('#3: The recall search could not finish. Lykeion will retry.');

    expect(studies.inboxText({ kind: 'blocked', text: 'Study #3 scored low twice.' }, '#3')).toBe(
      '#3 scored low twice and is waiting for you',
    );
  });
  it("leaves a failed run's block in the server's words", () => {
    expect(
      studies.inboxText(
        {
          kind: 'blocked',
          text: "Study #3's Hypotheses column stopped: the agent ran out of context, twice (context window full). Comment on the study to redo it.",
        },
        '#3',
      ),
    ).toBeNull();
  });
});

describe('a held study', () => {
  const held = card({
    state: 'blocked',
    block_kind: '',
    hold_text: 'Study #3: the agent could not do this column: GEO has no aged mice',
  });
  it('names the reason its agent gave, not a low score', () => {
    expect(blockedMessage(held)).toBe('The agent could not do this column: GEO has no aged mice');
    expect(blockBadge(held)).toBe('could not do');
    expect(blockedMessage(card({ state: 'blocked', block_kind: 'low_score' }))).toMatch(
      /^Scored low twice/,
    );
  });
  it('names a stopped column by its failure', () => {
    const stopped = card({
      state: 'blocked',
      hold_text:
        "Study #3's Hypotheses column stopped: the run failed, twice (x). Comment on the study to redo it.",
    });
    expect(blockedMessage(stopped)).toContain('Hypotheses column stopped');
    expect(blockBadge(stopped)).toBe('run failed');
  });
  it('renders a held card that came without its hold text', () => {
    const listed = card({ state: 'blocked', block_kind: '' });
    delete (listed as Partial<Card>).hold_text;
    expect(blockBadge(listed)).toBe('escalated');
    expect(blockedMessage(listed)).toBe('This study is waiting for you.');
  });
  it('decisionGroupOf maps every kind to its group', () => {
    const g = studies.decisionGroupOf;
    expect(g('study_report')).toBe('reports');
    expect(g('done')).toBe('reports');
    expect(g('agent_decision')).toBe('questions');
    expect(g('needs_decision')).toBe('questions');
    for (const k of [
      'blocked',
      'no_tool',
      'scoring_unavailable',
      'waiting_for_machine',
      'machine_offline',
      'autoresearch_failed',
    ] as const)
      expect(g(k)).toBe('problems');
    expect(g('manual_decision')).toBe('mine');
    expect(studies.decisionGroups.map((x) => x.label)).toEqual([
      'Reports',
      'Questions for you',
      'Problems',
      'My decisions',
    ]);
  });
});

it('keeps the notebook to run records when server checks and an owner outcome sit beside them', () => {
  const record = (kind: string, key: string, body: StudyRecord['body']): StudyRecord => ({
    id: key, key, card_id: 'c', board_column: 'grounding', round: 1, kind, role: 'server',
    body, blob_key: '', agent_run_id: null, superseded_at: null, created_at: '2026-11-25T08:00:00Z',
  });
  const records = JSON.parse(JSON.stringify([
    record('summary', 'r1', { text: 'Source evidence collected.' }),
    record('server_checks', 'r2', { judgment: 'unavailable', items: [{ checks: [{ id: 'exists' }] }] }),
    record('outcome', 'r3', { verdict: 'approved_by_owner', by: 'reviewer', decision_id: 'd1', decision_cause: 'no_jev' }),
    record('run', 'x1', { tool: 'run_script', script: 'print(1)' }),
  ])) as StudyRecord[];
  expect(notebookCells(records).map((cell) => cell.key)).toEqual(['x1']);
});
