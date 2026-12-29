import { afterEach, expect, it, vi } from 'vitest';
import { defineComponent, h, nextTick, ref } from 'vue';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { createMemoryHistory, createRouter } from 'vue-router';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import {
  authenticationLost,
  verification,
  credentialsCommitted,
  authenticationRestored,
  finishAuthenticationRecovery,
} from '../../api/auth-loss';
import { api } from '../../api/client';

const fixture = vi.hoisted(() => ({ detail: null as unknown }));
import { notice } from '../../state/notice';

vi.mock('vue', async (original) => {
  const actual = await original<typeof import('vue')>();
  return {
    ...actual,
    Teleport: {
      setup(_: unknown, { slots }: { slots: { default?: () => unknown } }) {
        return () => actual.h('div', slots.default?.() as never);
      },
    },
  };
});
vi.mock('../../api/queries', () => {
  const query = () => ({
    data: ref([]),
    isSuccess: ref(true),
    isPending: ref(false),
    error: ref(null),
  });
  return {
    useAllAgents: query,
    useAutoresearch: () => ({ ...query(), data: ref(fixture.detail) }),
    useAutoresearches: query,
    useAutoresearchRuns: query,
    useMe: () => ({ data: ref({ timezone: 'UTC' }) }),
  };
});
vi.mock('../../ui/Modal.vue', () => ({
  default: defineComponent({
    setup:
      (_, { slots }) =>
      () =>
        h('div', slots.default?.()),
  }),
}));
vi.mock('../../ui/AssignPicker.vue', () => ({
  default: defineComponent({
    emits: ['update:modelValue'],
    setup: (_, { emit }) => {
      return () =>
        h(
          'button',
          {
            type: 'button',
            onClick: () => emit('update:modelValue', { type: 'agent', agent_id: 'a', teams: {} }),
          },
          'Choose agent',
        );
    },
  }),
}));
afterEach(() => {
  verification.value = undefined;
  vi.unstubAllGlobals();
  notice.value = '';
  finishAuthenticationRecovery();
});

it('goes back from an autoresearch to the list in Settings', async () => {
  fixture.detail = { id: 'a1', title: 'Weekly watch', status: 'active', triggers: [] };
  const { default: View } = await import('./AutoresearchView.vue');
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:pathMatch(.*)*', component: View }],
  });
  const root = node('root');
  const app = createTreeApp({ render: () => h(View, { id: 'a1' }) });
  app.use(router);
  app.use(VueQueryPlugin, { queryClient: new QueryClient() });
  app.mount(root);
  await nextTick();
  const back = all(root).find((n) => n.tag === 'a' && textOf(n) === 'Back to Autoresearch');
  expect(back?.props.href).toBe('/settings/autoresearch');
  const actions = all(root).filter((n) => n.tag === 'button').map((n) => textOf(n).trim());
  expect(actions).toEqual(expect.arrayContaining(['Pause', 'Run now', 'Delete']));
  app.unmount();
  fixture.detail = null;
});

it('does not navigate or show an old trigger error after the account changes', async () => {
  vi.stubGlobal('document', {
    addEventListener() {},
    removeEventListener() {},
    querySelector: () => null,
  });
  vi.stubGlobal('window', { addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal('Document', class Document {});
  vi.stubGlobal('ShadowRoot', class ShadowRoot {});
  let release!: (response: Response) => void;
  vi.stubGlobal(
    'fetch',
    vi.fn((url: string) => {
      if (url === '/api/autoresearch/with-trigger')
        return new Promise<Response>((resolve) => {
          release = resolve;
        });
      return Promise.resolve(Response.json([]));
    }),
  );
  const { default: View } = await import('./AutoresearchView.vue');
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:pathMatch(.*)*', component: View }],
  });
  await router.push('/settings/autoresearch');
  await router.isReady();
  const root = node('root');
  const app = createTreeApp({ render: () => h(View) });
  app.use(router);
  app.use(VueQueryPlugin, { queryClient: new QueryClient() });
  app.mount(root);
  await nextTick();
  const open = all(root).find(
    (n) => n.tag === 'button' && textOf(n).includes('Start from scratch'),
  )!;
  (open.props.onClick as () => void)();
  await nextTick();
  const choose = all(root).find((n) => n.tag === 'button' && textOf(n) === 'Choose agent')!;
  (choose.props.onClick as () => void)();
  await nextTick();
  const name = all(root).find(
    (n) => n.tag === 'input' && n.props['aria-label'] === 'Autoresearch name',
  )!;
  const runbook = all(root).find(
    (n) => n.tag === 'textarea' && n.props['aria-label'] === 'Runbook',
  )!;
  (name.props['onUpdate:modelValue'] as (value: string) => void)('Private A');
  (runbook.props['onUpdate:modelValue'] as (value: string) => void)('Run');
  await nextTick();
  const form = all(root).find((n) => n.tag === 'form')!;
  const promise = (form.props.onSubmit as (event: Event) => Promise<void>)({
    preventDefault() {},
  } as Event);
  await vi.waitFor(() => expect(release).toBeTypeOf('function'));
  authenticationRestored();
  release(Response.json({ autoresearch: { id: 'private-a' }, url: 'https://private.example' }));
  await promise;
  await nextTick();
  expect(router.currentRoute.value.path).toBe('/settings/autoresearch');
  expect(notice.value).toBe('');
  app.unmount();
});

it.each(['loss', 'logout', 'switch'])(
  'retains the one-time webhook after failed verification and clears it on %s',
  async (transition) => {
    authenticationRestored();
    finishAuthenticationRecovery();
    vi.stubGlobal('document', {
      addEventListener() {},
      removeEventListener() {},
      querySelector: () => null,
    });
    vi.stubGlobal('window', { addEventListener() {}, removeEventListener() {} });
    vi.stubGlobal('Document', class Document {});
    vi.stubGlobal('ShadowRoot', class ShadowRoot {});
    vi.stubGlobal('location', { origin: 'https://app.example' });
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string) => {
        if (url === '/api/autoresearch/with-trigger')
          return Promise.resolve(
            Response.json({ autoresearch: { id: 'private-a' }, url: 'https://hooks.example/secret-a' }),
          );
        if (url === '/auth/verify-code')
          return Promise.resolve(
            Response.json({ error: 'Invalid code' }, { status: 401 }),
          );
        if (url === '/auth/logout') return Promise.resolve(new Response(null, { status: 204 }));
        return Promise.resolve(Response.json([]));
      }),
    );
    const { default: View } = await import('./AutoresearchView.vue');
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/:pathMatch(.*)*', component: View }],
    });
    await router.push('/settings/autoresearch');
    await router.isReady();
    const root = node('root');
    const app = createTreeApp({ render: () => h(View) });
    app.use(router);
    app.use(VueQueryPlugin, { queryClient: new QueryClient() });
    app.mount(root);
    await nextTick();
    (
      all(root).find((n) => n.tag === 'button' && textOf(n).includes('Start from scratch'))!.props
        .onClick as () => void
    )();
    await nextTick();
    (
      all(root).find((n) => n.tag === 'button' && textOf(n) === 'Choose agent')!.props
        .onClick as () => void
    )();
    await nextTick();
    (
      all(root).find((n) => n.props['aria-label'] === 'Autoresearch name')!.props[
        'onUpdate:modelValue'
      ] as (s: string) => void
    )('Private A');
    (
      all(root).find((n) => n.props['aria-label'] === 'Runbook')!.props['onUpdate:modelValue'] as (
        s: string,
      ) => void
    )('Run');
    (
      all(root).find((n) => n.tag === 'button' && textOf(n).trim() === 'Webhook')!.props
        .onClick as () => void
    )();
    await nextTick();
    await (all(root).find((n) => n.tag === 'form')!.props.onSubmit as (e: Event) => Promise<void>)({
      preventDefault() {},
    } as Event);
    app.unmount();
    fixture.detail = { id: 'private-a', title: 'Private A', triggers: [] };
    const detailRoot = node('root');
    const detailApp = createTreeApp({ render: () => h(View, { id: 'private-a' }) });
    detailApp.use(router);
    detailApp.use(VueQueryPlugin, { queryClient: new QueryClient() });
    detailApp.mount(detailRoot);
    await nextTick();
    const secret = () => all(detailRoot).find((n) => n.props['aria-label'] === 'Webhook URL');
    expect(secret()?.props.value).toBe('https://hooks.example/secret-a');
    await expect(api('POST', '/auth/verify-code', {})).rejects.toThrow();
    await nextTick();
    expect(secret()?.props.value).toBe('https://hooks.example/secret-a');
    // This isolated view consumes the App's verified account decision.
    verification.value = undefined;
    if (transition === 'loss') authenticationLost();
    if (transition === 'logout') await api('POST', '/auth/logout');
    if (transition === 'switch') credentialsCommitted();
    await nextTick();
    expect(secret()).toBeUndefined();
    detailApp.unmount();
    fixture.detail = null;
  },
);

it(
  'stops continuation when identity changes after creation success',
  async () => {
    vi.stubGlobal('document', {
      addEventListener() {},
      removeEventListener() {},
      querySelector: () => null,
    });
    vi.stubGlobal('window', { addEventListener() {}, removeEventListener() {} });
    vi.stubGlobal('Document', class Document {});
    vi.stubGlobal('ShadowRoot', class ShadowRoot {});
    vi.stubGlobal('location', { origin: 'https://app.example' });
    let separateCalls = 0;
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string) => {
        if (url === '/api/autoresearch' || url.endsWith('/triggers')) separateCalls++;
        const selected = url === '/api/autoresearch/with-trigger';
        const result = Response.json(
          selected
            ? { autoresearch: { id: 'private-a' }, url: 'https://hooks.example/secret-a' }
            : [],
        );
        if (selected) {
          const original = result.text.bind(result);
          result.text = () =>
            original().then((value) => {
              queueMicrotask(() => queueMicrotask(() => authenticationRestored()));
              return value;
            });
        }
        return result;
      }),
    );
    const { default: View } = await import('./AutoresearchView.vue');
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/:pathMatch(.*)*', component: View }],
    });
    await router.push('/settings/autoresearch');
    await router.isReady();
    const root = node('root');
    const app = createTreeApp({ render: () => h(View) });
    app.use(router);
    app.use(VueQueryPlugin, { queryClient: new QueryClient() });
    app.mount(root);
    await nextTick();
    const open = all(root).find(
      (n) => n.tag === 'button' && textOf(n).includes('Start from scratch'),
    )!;
    (open.props.onClick as () => void)();
    await nextTick();
    const choose = all(root).find((n) => n.tag === 'button' && textOf(n) === 'Choose agent')!;
    (choose.props.onClick as () => void)();
    await nextTick();
    const name = all(root).find(
      (n) => n.tag === 'input' && n.props['aria-label'] === 'Autoresearch name',
    )!;
    const runbook = all(root).find(
      (n) => n.tag === 'textarea' && n.props['aria-label'] === 'Runbook',
    )!;
    (name.props['onUpdate:modelValue'] as (value: string) => void)('Private A');
    (runbook.props['onUpdate:modelValue'] as (value: string) => void)('Run');
    await nextTick();
    (
      all(root).find((n) => n.tag === 'button' && textOf(n).trim() === 'Webhook')!.props
        .onClick as () => void
    )();
    await nextTick();
    const form = all(root).find((n) => n.tag === 'form')!;
    const promise = (form.props.onSubmit as (event: Event) => Promise<void>)({
      preventDefault() {},
    } as Event);
    await promise;
    await nextTick();
    // The Autoresearch and its trigger are created by one request.
    expect(separateCalls).toBe(0);
    expect(router.currentRoute.value.path).toBe('/settings/autoresearch');
    expect(notice.value).toBe('');
    app.unmount();
    fixture.detail = { id: 'private-a', title: 'Private A', triggers: [] };
    const detailRoot = node('root');
    const detailApp = createTreeApp({ render: () => h(View, { id: 'private-a' }) });
    detailApp.use(router);
    detailApp.use(VueQueryPlugin, { queryClient: new QueryClient() });
    detailApp.mount(detailRoot);
    await nextTick();
    expect(all(detailRoot).find((n) => n.props['aria-label'] === 'Webhook URL')).toBeUndefined();
    detailApp.unmount();
    fixture.detail = null;
  },
);
