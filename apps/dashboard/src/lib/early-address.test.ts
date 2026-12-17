import { expect, it, vi } from 'vitest';
import { createMemoryHistory, createRouter } from 'vue-router';
import { followEarlyAddressChanges } from './early-address';

function setup() {
  let loaded: (() => void) | undefined;
  const slow = () =>
    new Promise<{ render: () => null }>(
      (resolve) => (loaded = () => resolve({ render: () => null })),
    );
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/studies', component: slow },
      { path: '/settings', component: { render: () => null } },
    ],
  });
  const listeners = new Set<() => void>();
  const bar = {
    location: { hash: '#/studies' },
    addEventListener: (_: string, f: () => void) => listeners.add(f),
    removeEventListener: (_: string, f: () => void) => listeners.delete(f),
  };
  followEarlyAddressChanges(
    router,
    bar as unknown as Parameters<typeof followEarlyAddressChanges>[1],
  );
  const settle = async () => {
    await router.isReady();
    for (let i = 0; i < 5; i++) await Promise.resolve();
  };
  // The router asks for the view a few microtasks after the push.
  const load = async () => {
    for (let i = 0; i < 50 && !loaded; i++) await Promise.resolve();
    loaded!();
  };
  return { router, bar, listeners, load, settle };
}

it('follows an address change made while the first view loads', async () => {
  const t = setup();
  void t.router.push('/studies');
  t.bar.location.hash = '#/settings?tab=general';
  t.listeners.forEach((f) => f());
  await t.load();
  await t.settle();
  await vi.waitFor(() =>
    expect(t.router.currentRoute.value.fullPath).toBe('/settings?tab=general'),
  );
  expect(t.listeners.size).toBe(0);
});

it('stays on the first view when the address did not change', async () => {
  const t = setup();
  void t.router.push('/studies');
  await t.load();
  await t.settle();
  expect(t.router.currentRoute.value.fullPath).toBe('/studies');
  expect(t.listeners.size).toBe(0);
});
