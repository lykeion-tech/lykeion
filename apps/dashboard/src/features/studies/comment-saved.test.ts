// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import { closeLab, fill, one, openLab, page } from '../../../../../tests/lab';

afterEach(() => {
  vi.useRealTimers();
  closeLab();
});

const at = '2026-12-01T09:00:00Z';
const study = (owner: string) => ({
  id: 'c1',
  workspace_id: 'w1',
  number: 1,
  kind: 'study',
  title: 'Outlier rejection',
  question: 'Which sources?',
  owner_id: owner,
  board_column: 'grounding',
  state: 'blocked',
  block_kind: 'needs_you',
  round: 1,
  ending: '',
  created_at: at,
  updated_at: at,
  teams: {},
  labels: [],
});
const comment = (id: string, author: string, body: string) => ({
  id,
  workspace_id: 'w1',
  card_id: 'c1',
  author_id: author,
  body,
  created_at: at,
  delivery: null,
  reply: null,
});

async function openStudy(owner: string) {
  const comments = [comment('old', 'u2', 'An earlier note')];
  const lab = await openLab('/studies/c1', {
    'GET /api/cards': [study(owner)],
    'GET /api/cards/c1': study(owner),
    'GET /api/cards/c1/runs': [],
    'GET /api/cards/c1/events': [],
    'GET /api/cards/c1/records': [],
    'GET /api/cards/c1/comments': () => comments,
    'POST /api/cards/c1/comments': ({ body }: { body: { body: string } }) => {
      const made = comment('new', 'u1', body.body);
      comments.push(made);
      return made;
    },
  });
  return lab;
}

it('says a sent comment was saved for five seconds, and never on earlier ones', async () => {
  await openStudy('u2');
  expect(page()).toContain('An earlier note');
  expect(page()).not.toContain('Comment saved');
  await fill('Comment', 'Flag the abstracts');
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  one<HTMLFormElement>('form.study-comment').dispatchEvent(
    new Event('submit', { cancelable: true }),
  );
  for (let i = 0; i < 20; i++) await vi.advanceTimersByTimeAsync(10);
  expect(page()).toContain('Flag the abstracts');
  expect(page().match(/Comment saved/g)).toHaveLength(1);
  expect(page()).not.toContain('Comment saved ·');
  await vi.advanceTimersByTimeAsync(5_000);
  expect(page()).not.toContain('Comment saved');
  expect(page()).toContain('Flag the abstracts');
});

it("asks the study's owner for a reply and everyone else for a comment", async () => {
  await openStudy('u1');
  const box = () => one<HTMLTextAreaElement>('textarea[aria-label="Comment"]').placeholder;
  expect(box()).toBe('Leave a reply…');
  closeLab();
  await openStudy('u2');
  expect(box()).toBe('Leave a comment…');
});
