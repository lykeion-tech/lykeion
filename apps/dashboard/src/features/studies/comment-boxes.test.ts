// @vitest-environment happy-dom
import { readFileSync } from 'node:fs';
import { afterEach, expect, it, vi } from 'vitest';
import {
  allOf,
  closeLab,
  me,
  nameOf,
  one,
  openLab,
  press,
  refuse,
  sent,
  settle,
} from '../../../../../tests/lab';

const permission = vi.hoisted(() => ({ allowOthers: false }));
vi.mock('./comment-removal', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./comment-removal')>();
  return {
    canRemoveComment: (...args: Parameters<typeof actual.canRemoveComment>) => {
      const [c, authorId] = args;
      if (permission.allowOthers && authorId && !c.cancelled) return true;
      return actual.canRemoveComment(...args);
    },
  };
});

afterEach(() => {
  permission.allowOthers = false;
  closeLab();
  vi.useRealTimers();
});

const at = '2026-12-01T09:00:00Z';
const study = {
  id: 'c1',
  workspace_id: 'w1',
  number: 1,
  kind: 'study',
  title: 'Outlier rejection',
  question: 'Which sources?',
  owner_id: 'u1',
  board_column: 'grounding',
  state: 'blocked',
  block_kind: 'needs_you',
  round: 1,
  ending: '',
  created_at: at,
  updated_at: at,
  teams: {},
  labels: [],
};
const file = { id: 'f1', name: 'measurements.csv', content_type: 'text/csv', size_bytes: 100 };
const comment = (id: string, author: string, body: string, more = {}) => ({
  id,
  workspace_id: 'w1',
  card_id: 'c1',
  author_id: author,
  body,
  created_at: at,
  delivery: null,
  reply: null,
  ...more,
});

it('puts each human comment, its author and its attachments in a box', async () => {
  const comments = [
    comment('m1', 'u2', 'A colleague note\nconst filter = 1;', { attachments: [file] }),
    comment('m2', 'u1', '', { attachments: [{ ...file, id: 'f2', name: 'notes.pdf' }] }),
    comment('m3', 'u1', 'Please summarize', {
      reply: { agent_run_id: 'r1', status: 'answered', answer: 'The agent summary.' },
    }),
  ];
  await openLab('/studies/c1', {
    'GET /api/cards': [study],
    'GET /api/cards/c1': study,
    'GET /api/cards/c1/runs': [],
    'GET /api/cards/c1/events': [],
    'GET /api/cards/c1/records': [],
    'GET /api/cards/c1/comments': comments,
  });

  const outer = allOf('.activity-comment');
  const boxes = allOf('.activity-comment > .human-comment');
  expect(boxes).toHaveLength(3);
  expect(boxes[0]!.querySelector('.who .avatar')?.textContent).toBe('B');
  expect(boxes[0]!.querySelector('.who')?.textContent).toContain('Ben');
  expect(boxes[0]!.querySelector('.bubble')?.textContent).toBe(
    'A colleague note\nconst filter = 1;',
  );
  expect(boxes[0]!.querySelector('[aria-label="Comment attachments"]')?.textContent).toContain(
    'measurements.csv',
  );
  const copy = boxes[0]!.querySelector<HTMLButtonElement>('button[aria-label="Copy message"]');
  expect(copy).not.toBeNull();
  copy!.focus();
  expect(document.activeElement).toBe(copy);
  expect(boxes[0]!.hasAttribute('tabindex')).toBe(false);

  expect(boxes[1]!.querySelector('.who')?.textContent).toContain('Ada');
  expect(boxes[1]!.querySelector('[aria-label="Comment attachments"]')?.textContent).toContain(
    'notes.pdf',
  );
  expect(boxes[1]!.querySelector('button[aria-label="Copy message"]')).toBeNull();

  expect(boxes[2]!.textContent).toContain('Please summarize');
  expect(outer[2]!.querySelector('.comment-reply')).not.toBeNull();
  expect(boxes[2]!.querySelector('.comment-reply')).toBeNull();
});

it('shows when each comment was sent, using the same time display as agent answers', async () => {
  vi.useFakeTimers({ toFake: ['Date'] });
  const now = Date.parse('2026-12-01T12:00:00Z');
  vi.setSystemTime(now);
  const run = {
    id: 'run-1',
    workspace_id: 'w1',
    card_id: 'c1',
    responsible_user_id: 'u1',
    board_column: 'grounding',
    round: 1,
    role: 'leader',
    harness: 'claude',
    status: 'completed',
    queue_reason: null,
    runtime_id: null,
    dispatched_at: null,
    started_at: at,
    completed_at: null,
    attempt: 1,
    max_attempts: 1,
    model: '',
    error: '',
    failure_reason: null,
    cost_usd: 0,
    created_at: at,
    handoff_note: '',
    agent_id: 'a1',
    agent_name: 'Reader',
    assignment: '',
    latest_text: '',
    answer: 'An answer.',
    last_activity_at: null,
  };
  await openLab('/studies/c1', {
    'GET /api/cards': [study],
    'GET /api/cards/c1': study,
    'GET /api/cards/c1/runs': [run],
    'GET /api/cards/c1/events': [],
    'GET /api/cards/c1/records': [],
    'GET /api/cards/c1/comments': [
      comment('m1', 'u2', 'Earlier'),
      comment('m2', 'u1', 'Sending files', {
        created_at: '2026-12-01T11:55:00Z',
        attachments: [file],
      }),
      comment('m3', 'u2', 'Just sent', { created_at: '2026-12-01T11:59:50Z' }),
    ],
  });

  const headers = allOf('.human-comment .who');
  expect(headers.map((h) => h.querySelector('.run-identity > span')?.textContent)).toEqual([
    'Ben',
    'Ada',
    'Ben',
  ]);
  expect(headers.map((h) => h.querySelector('.run-meta time')?.textContent)).toEqual([
    '3h ago',
    '5m ago',
    'just now',
  ]);
  expect(headers[0]!.querySelector('time')?.getAttribute('datetime')).toBe(at);
  expect(headers[0]!.querySelector('.run-identity > span + .run-meta time')).not.toBeNull();
  const agentTime = one('.agent-card .run-identity .run-meta time');
  expect(headers[0]!.querySelector('time')?.textContent).toBe(agentTime.textContent);
  expect(headers[0]!.querySelector('time')?.hasAttribute('title')).toBe(
    agentTime.hasAttribute('title'),
  );
});

it.each([undefined, null, '', 'not a date'])(
  'omits the time without showing an invalid value when created_at is %j',
  async (created_at) => {
    await openLab('/studies/c1', {
      'GET /api/cards': [study],
      'GET /api/cards/c1': study,
      'GET /api/cards/c1/runs': [],
      'GET /api/cards/c1/events': [],
      'GET /api/cards/c1/records': [],
      'GET /api/cards/c1/comments': [comment('m1', 'u2', 'No timestamp', { created_at })],
    });
    const header = one('.human-comment .who');
    expect(header.querySelector('time')).toBeNull();
    expect(header.querySelector('.run-meta')).toBeNull();
    expect(header.textContent).toContain('Ben');
    expect(header.textContent).not.toMatch(/NaN|Invalid/);
  },
);

it('uses the agent card box style with the tinted theme surface', () => {
  const agent = readFileSync('apps/dashboard/src/features/runs/AgentRunCard.vue', 'utf8');
  const studyDetail = readFileSync('apps/dashboard/src/features/studies/StudyDetail.vue', 'utf8');
  const declarations = (source: string, selector: string) => {
    const start = source.indexOf('\n.' + selector + ' {\n');
    expect(start).toBeGreaterThanOrEqual(0);
    const body = source.slice(source.indexOf('{', start) + 1, source.indexOf('}', start));
    return Object.fromEntries(
      body
        .split(';')
        .map((line) => line.trim())
        .filter(Boolean)
        .map((line) => {
          const colon = line.indexOf(':');
          return [line.slice(0, colon).trim(), line.slice(colon + 1).trim()];
        }),
    );
  };
  const a = declarations(agent, 'agent-card');
  const h = declarations(studyDetail, 'human-comment');
  for (const key of [
    'padding',
    'border',
    'border-radius',
    'box-shadow',
    'font-size',
    'line-height',
  ])
    expect(h[key]).toBe(a[key]);
  expect(h.background).toBe('var(--fill-accent-soft)');
  expect(h.color).toBe('var(--text)');
});

async function openComments(comments: () => unknown[], more: Record<string, unknown> = {}) {
  await openLab('/studies/c1', {
    'GET /api/cards': [study],
    'GET /api/cards/c1': study,
    'GET /api/cards/c1/runs': [],
    'GET /api/cards/c1/events': [],
    'GET /api/cards/c1/records': [],
    'GET /api/cards/c1/comments': () => comments(),
    ...more,
  });
}
const removeButtons = (box: Element) =>
  [...box.querySelectorAll<HTMLButtonElement>('button')].filter(
    (b) => nameOf(b) === 'Remove comment',
  );

it('offers Remove only to the author of a comment that has not already been removed', async () => {
  const delivered = { how: 'next_run', role: 'leader' };
  await openComments(() => [
    comment('m1', 'u1', 'Waiting for a reply', {
      reply: { agent_run_id: 'r1', status: 'queued', waiting: 'Offline' },
    }),
    comment('m2', 'u1', 'Delivered note', { delivery: delivered }),
    comment('m3', 'u2', 'A colleague note'),
    comment('m4', 'u1', 'Already removed', { cancelled: true }),
    comment('m5', 'u1', '', { attachments: [file] }),
    comment('m6', 'u2', '', { attachments: [file] }),
    comment('m7', 'u1', 'Answered note', {
      delivery: delivered,
      reply: { agent_run_id: 'r2', status: 'answered', answer: 'The agent summary.' },
    }),
  ]);
  const boxes = allOf('.activity-comment > .human-comment');
  expect(boxes.map((box) => removeButtons(box).length)).toEqual([1, 1, 0, 0, 1, 0, 1]);
  expect(removeButtons(boxes[0]!)[0]!.title).toBe('Remove comment');
  expect(removeButtons(boxes[1]!)[0]!.title).toBe('Remove comment (already delivered)');
  expect(removeButtons(boxes[6]!)[0]!.title).toBe('Remove comment (already delivered)');
  for (const reply of allOf('.comment-reply')) expect(removeButtons(reply)).toHaveLength(0);

  const remove = removeButtons(boxes[0]!)[0]!;
  expect(remove.tagName).toBe('BUTTON');
  expect(remove.type).toBe('button');
  expect(remove.textContent?.trim()).toBe('');
  expect(remove.querySelector('svg.lucide-trash-2')?.getAttribute('aria-hidden')).toBe('true');
  expect(boxes[0]!.querySelector('.who.mine')?.lastElementChild).toBe(remove);
  expect(remove.classList.contains('quiet')).toBe(true);
  expect(boxes[4]!.querySelector('.who .copy-row, .copy-row')).toBeNull();
  expect(remove.tabIndex).toBe(0);
  expect(remove.disabled).toBe(false);
  remove.focus();
  expect(document.activeElement).toBe(remove);
  expect(boxes[0]!.querySelector('button[aria-label="Copy message"]')).not.toBeNull();
  expect(boxes[0]!.querySelector('.who time')?.getAttribute('datetime')).toBe(at);
});

it('allows a member to remove their own comment, including one with attachments only', async () => {
  let comments = [
    comment('m1', 'u1', 'Owner note'),
    comment('m2', 'u2', '', { attachments: [file] }),
  ];
  await openComments(() => comments, {
    'GET /api/me': { ...me, id: 'u2', name: 'Ben' },
    'DELETE /api/cards/c1/comments/m2': () => {
      comments = comments.filter((c) => c.id !== 'm2');
      return undefined;
    },
  });
  // The workspace owner field stays with Ada; the signed-in member is Ben.
  const boxes = allOf('.activity-comment > .human-comment');
  expect(boxes).toHaveLength(2);
  expect(boxes.map((box) => removeButtons(box).length)).toEqual([0, 1]);
  const before = sent('DELETE', '/api/cards/c1/comments/m2').length;
  await press(removeButtons(boxes[1]!)[0]!);
  expect(sent('DELETE', '/api/cards/c1/comments/m2')).toHaveLength(before + 1);
  expect(allOf('.activity-comment > .human-comment').map((box) => box.textContent)).toEqual([
    expect.stringContaining('Owner note'),
  ]);
});

it('removes the comment, refetches the thread and stops showing the pending reply', async () => {
  let comments = [
    comment('m1', 'u1', 'Withdraw this', {
      reply: { agent_run_id: 'r1', status: 'queued' },
    }),
    comment('m2', 'u2', 'Keep this'),
  ];
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  await openComments(() => comments, {
    'DELETE /api/cards/c1/comments/m1': async () => {
      await gate;
      comments = comments.filter((c) => c.id !== 'm1');
      return undefined;
    },
  });
  expect(document.querySelector('.reply-working')).not.toBeNull();
  const before = sent('DELETE', '/api/cards/c1/comments/m1').length;
  const reads = sent('GET', '/api/cards/c1/comments').length;
  const remove = one<HTMLButtonElement>('.human-comment button', 'Remove comment');
  remove.click();
  await settle();
  expect(sent('DELETE', '/api/cards/c1/comments/m1')).toHaveLength(before + 1);
  expect(remove.disabled).toBe(true);
  release();
  await settle();
  expect(sent('GET', '/api/cards/c1/comments').length).toBeGreaterThan(reads);
  const boxes = allOf('.activity-comment > .human-comment');
  expect(boxes).toHaveLength(1);
  expect(boxes[0]!.textContent).toContain('Keep this');
  expect(document.querySelector('.reply-working')).toBeNull();
});

it('keeps the comment and shows the error when the server refuses removal', async () => {
  await openComments(() => [comment('m1', 'u1', 'Still here')], {
    'DELETE /api/cards/c1/comments/m1': () => refuse(404, 'not found'),
  });
  const before = sent('DELETE', '/api/cards/c1/comments/m1').length;
  const remove = one<HTMLButtonElement>('.human-comment button', 'Remove comment');
  await press(remove);
  expect(sent('DELETE', '/api/cards/c1/comments/m1')).toHaveLength(before + 1);
  expect(one('.human-comment').textContent).toContain('Still here');
  expect(document.body.textContent).toContain('not found');
  expect(remove.disabled).toBe(false);
});

it.each([
  { author: 'u1', alignment: 'mine', mocked: false },
  { author: 'u2', alignment: '', mocked: true },
])(
  'places the bin opposite the $alignment comment alignment',
  async ({ author, alignment, mocked }) => {
    permission.allowOthers = mocked;
    await openComments(() => [comment('m1', author, 'A positioned comment')]);
    const box = one('.human-comment');
    const header = one('.human-comment .who');
    expect(header.classList.contains('mine')).toBe(alignment === 'mine');
    const remove = removeButtons(header)[0]!;
    expect(remove).toBeDefined();
    expect(nameOf(remove)).toBe('Remove comment');
    expect(removeButtons(box)).toHaveLength(1);
    expect(box.querySelector('.copy-row')?.textContent).toContain('Copy');
    expect(box.querySelector('.copy-row .reply-remove')).toBeNull();

    const source = readFileSync(
      'apps/dashboard/src/features/studies/RemoveCommentButton.vue',
      'utf8',
    );
    const css = source.slice(
      source.indexOf('<style scoped>') + '<style scoped>'.length,
      source.indexOf('</style>'),
    );
    const style = document.createElement('style');
    style.textContent = css;
    document.head.appendChild(style);
    try {
      const computed = getComputedStyle(remove);
      if (alignment === 'mine') {
        expect(computed.order).toBe('-1');
        expect(computed.marginRight).toBe('auto');
      } else {
        expect(computed.order === '' || computed.order === '0').toBe(true);
        expect(computed.marginLeft).toBe('auto');
      }
    } finally {
      style.remove();
    }
  },
);
