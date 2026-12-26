import { describe, expect, it, vi } from 'vitest';

vi.mock('vue-router', async (importOriginal) => {
  const original = await importOriginal<typeof import('vue-router')>();
  return { ...original, createWebHashHistory: original.createMemoryHistory };
});
vi.mock('lottie-web/build/player/lottie_light', () => ({
  default: { loadAnimation: () => ({ destroy() {} }) },
}));
import { router } from './router';

describe('legacy Settings → Machines links', () => {
  it('redirects a same-route query change from /settings?tab=profile to /machines', async () => {
    await router.push('/settings?tab=profile');
    expect(router.currentRoute.value.path).toBe('/settings');
    await router.push('/settings?tab=machines');
    expect(router.currentRoute.value.path).toBe('/machines');
    expect(router.currentRoute.value.meta.page).toBe('machines');
  });

  it.each([
    ['/settings?tab=machines&machine=d1', '/machines/d1', {}],
    ['/settings/machines', '/machines', {}],
    [
      '/settings?tab=machines&machine=local%3Ax&desktopProfile=1',
      '/machines/local%3Ax',
      { desktopProfile: '1' },
    ],
  ])('redirects %s to %s', async (from, path, query) => {
    await router.push('/coresearch');
    await router.push(from);
    expect(router.currentRoute.value.path).toBe(path);
    expect(router.currentRoute.value.query).toEqual(query);
  });

  it('leaves other Settings sections alone', async () => {
    await router.push('/settings?tab=communication');
    expect(router.currentRoute.value.fullPath).toBe('/settings?tab=communication');
  });
});

describe('Autoresearch in Settings', () => {
  it.each([
    ['/autoresearch', '/settings/autoresearch'],
    ['/autoresearch/a1', '/settings/autoresearch/a1'],
    ['/autoresearch/a%2F1?from=slack&tab=updates#runs', '/settings/autoresearch/a%2F1?from=slack&tab=updates#runs'],
    ['/settings?tab=autoresearch', '/settings/autoresearch'],
  ])('sends %s to %s', async (from, to) => {
    await router.push('/coresearch');
    await router.push(from);
    const route = router.currentRoute.value;
    expect(route.fullPath).toBe(to);
    expect(route.meta).toMatchObject({ page: 'settings', title: 'Autoresearch', tabIcon: 'zap' });
  });

  it('gives Settings the section and the id', () => {
    const route = router.resolve('/settings/autoresearch/a1');
    const props = route.matched[0]!.props.default as (to: typeof route) => unknown;
    expect(props(route)).toEqual({ section: 'autoresearch', autoresearchId: 'a1' });
  });

  it('leaves one step in the Back history', async () => {
    await router.push('/coresearch');
    await router.push('/autoresearch/a1');
    const back = new Promise<void>((done) => {
      const stop = router.afterEach(() => {
        stop();
        done();
      });
    });
    router.back();
    await back;
    expect(router.currentRoute.value.path).toBe('/coresearch');
  });
});
