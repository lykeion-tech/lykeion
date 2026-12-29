// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import { answer, closeLab, members, openLab, page, sent, settle } from '../../../../tests/lab';

afterEach(async () => {
  vi.useRealTimers();
  await closeLab();
});

const never = () => new Promise(() => {});
const paths = {
  studies: '/studies',
  'my studies': '/my-studies',
  proofs: '/proofs',
  decisions: '/decisions/d1',
  projects: '/projects',
  colleagues: '/colleagues',
  colleague: `/colleagues/${members[1].user_id}`,
  agents: '/agents',
  teams: '/teams',
  machines: '/machines',
  'coresearch projects': '/coresearch/projects',
};

it('opens every sidebar page on its content, even while the server is slow', async () => {
  const { router, queryClient } = await openLab('/settings/profile');
  // From here on the server answers no page's list.
  answer(
    Object.fromEntries(
      [
        'cards',
        'proofs',
        'decisions',
        'researches',
        'workspaces/w1/members',
        'agents',
        'teams',
        'runtimes',
        'study-proposals',
        'coresearch/projects',
      ].map((path) => [`GET /api/${path}`, never]),
    ),
  );
  for (const [name, path] of Object.entries(paths)) {
    await router.push(path);
    await settle();
    expect(page(), name).not.toMatch(
      /Loading (studies|proposals|proofs|decision|projects|colleague|computer)/i,
    );
    // A page that reads under another key than the warmed one would be waiting here.
    const waiting = queryClient
      .getQueryCache()
      .findAll({ type: 'active', fetchStatus: 'fetching' })
      .filter((query) => query.state.data === undefined);
    expect(
      waiting.map((query) => query.queryKey),
      name,
    ).toEqual([]);
  }
});

it('asks for turned-off Teams and agents too', async () => {
  const { router } = await openLab('/settings/profile');
  await router.push('/agents');
  await router.push('/teams');
  await settle();
  for (const path of ['/api/agents', '/api/teams'])
    expect(
      new Set(sent('GET', path).map((request) => request.query.get('include'))),
      path,
    ).toEqual(new Set(['turned_off']));
});

it('keeps what the pages opened with however long ago they were left', async () => {
  const { router, queryClient } = await openLab('/settings/profile');
  await router.push('/proofs');
  await settle();
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  await router.push('/decisions/d1');
  await router.push('/settings/profile');
  vi.advanceTimersByTime(60 * 60_000);
  vi.useRealTimers();
  expect(queryClient.getQueryData(['ws', 'w1', 'proofs', 'list', ''])).toEqual([]);
  expect(queryClient.getQueryData(['ws', 'w1', 'decisions', 'open', 'u1'])).toEqual([]);
});

it('drops what it read when the workspace changes or the person signs out', async () => {
  const { queryClient } = await openLab('/settings/profile');
  const kept = () => queryClient.getQueryCache().findAll({ queryKey: ['ws', 'w1'] }).length;
  expect(kept()).toBeGreaterThan(0);
  const { workspaceId } = await import('./session');
  // Signing out clears the workspace first.
  workspaceId.value = '';
  await settle();
  expect(kept()).toBe(0);
});
