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
