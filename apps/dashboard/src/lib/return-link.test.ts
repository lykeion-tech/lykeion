import { beforeEach, expect, it, vi } from 'vitest';
import { createMemoryHistory, createRouter } from 'vue-router';
import { landedOn, rememberReturnLink, takeReturnLink } from './return-link';

const saved = new Map<string, string>();
beforeEach(() => {
  saved.clear();
  vi.stubGlobal('sessionStorage', {
    getItem: (k: string) => saved.get(k) ?? null,
    setItem: (k: string, v: string) => void saved.set(k, v),
  });
});

it.each([
  '/slack/link?workspace=w&token=t',
  '/settings?tab=plan',
  '/settings?tab=plan&plan=lab&period=year',
  '/settings?tab=plan&checkout=done',
  '/shared/lyks_Ab-9_z',
])('returns %s once', (link) => {
  rememberReturnLink(link);
  expect(takeReturnLink()).toBe(link);
  expect(takeReturnLink()).toBe('');
});

it.each([
  '/studies',
  '/slack/link',
  '/settings?tab=tokens',
  '/settings?tab=planner',
  '/settings?tab=tokens&next=/settings?tab=plan',
  'https://else.test/settings?tab=plan',
  '//else.test/settings?tab=plan',
  '/shared/lyks_abc?next=/settings',
  '/shared/lyks_abc/extra',
])('does not keep %s', (link) => {
  rememberReturnLink(link);
  expect(takeReturnLink()).toBe('');
  saved.set('lykeion.returnlink', link);
  expect(takeReturnLink()).toBe('');
});

it('keeps a saved link when another page is refused, and lands on it with its query', async () => {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:p(.*)*', component: { render: () => null } }],
  });
  await router.push('/signin');
  rememberReturnLink('/settings?tab=plan&plan=lab&period=year');
  rememberReturnLink('/coresearch');
  const target = takeReturnLink();
  await router.replace(target);
  expect(landedOn(router.currentRoute.value, target)).toBe(true);
  expect(router.currentRoute.value.query).toEqual({ tab: 'plan', plan: 'lab', period: 'year' });
  expect(landedOn({ path: '/signin' }, target)).toBe(false);
});
