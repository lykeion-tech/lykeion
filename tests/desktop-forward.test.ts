// @vitest-environment node
import { randomUUID } from 'node:crypto';
import { EventEmitter } from 'node:events';
import { Readable, Writable } from 'node:stream';
import { beforeEach, expect, it, vi } from 'vitest';

const origin = 'https://lab.example';
class NetRequest extends Writable {
  headers: Record<string, string> = {};
  chunkedEncoding = false;
  sent = '';
  abort = vi.fn();
  constructor(
    readonly options: {
      url: string;
      method: string;
      useSessionCookies: boolean;
      redirect: string;
      bypassCustomProtocolHandlers: boolean;
    },
  ) {
    super();
  }
  setHeader(name: string, value: string) {
    this.headers[name.toLowerCase()] = value;
  }
  override _write(chunk: Buffer, _encoding: string, done: () => void) {
    this.sent += chunk;
    done();
  }
  answer(status: number, body = '', headers: Record<string, string | string[]> = {}) {
    this.emit(
      'response',
      Object.assign(Readable.from(body ? [Buffer.from(body)] : []), {
        statusCode: status,
        headers,
      }),
    );
  }
}
const net = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock('electron', () => ({ net }));
import { installDesktopRenderer } from '../apps/desktop/src/renderer-origin';

let requests: NetRequest[];
beforeEach(() => {
  requests = [];
  net.request.mockReset().mockImplementation((options) => {
    const request = new NetRequest(options);
    requests.push(request);
    return request;
  });
});
type Auth = NonNullable<Parameters<typeof installDesktopRenderer>[3]>;
function install(over?: Partial<Auth>) {
  let handle!: (request: Request) => Promise<Response>;
  const web = new EventEmitter();
  const listeners: Record<string, (details: any, done: (result: any) => void) => void> = {};
  const session = {
    fetch: vi.fn(async (url: string) => new Response(url)),
    protocol: { handle: (_scheme: string, callback: typeof handle) => (handle = callback) },
    webRequest: {
      onBeforeRequest: (_filter: unknown, callback: any) => (listeners.before = callback),
      onBeforeSendHeaders: (callback: any) => (listeners.headers = callback),
      onCompleted: () => {},
      onErrorOccurred: () => {},
    },
  };
  const auth: Auth | undefined = over && {
    finish: vi.fn(),
    continue: vi.fn(() => true),
    networkReady: async () => {},
    networkBlocked: () => false,
    networkEpoch: () => 1,
    ...over,
  };
  const cancellation = installDesktopRenderer(session as never, origin, '/bundle', auth);
  const ask = (path: string, init: RequestInit = {}) =>
    handle(
      new Request(path.startsWith('http') ? path : origin + path, {
        duplex: 'half',
        ...init,
      } as RequestInit),
    );
  const native = (details: object) =>
    new Promise<any>((resolve) => listeners.headers!(details, resolve));
  return { ask, auth, cancellation, session, web, listeners, native };
}
const next = async (n = 1) => {
  await vi.waitFor(() => expect(requests).toHaveLength(n));
  return requests[n - 1]!;
};

it('serves its own files, and nothing else from their reserved path', async () => {
  const { ask, session } = install();
  expect(await (await ask('/__lykeion_desktop__/assets/app.js')).text()).toBe(
    'file:///bundle/assets/app.js',
  );
  expect((await ask('/__lykeion_desktop__/other.html')).status).toBe(404);
  expect((await ask('/__lykeion_desktop__/assets/app.js', { method: 'POST' })).status).toBe(404);
  expect((await ask('https://other.example/api/me')).status).toBe(403);
  expect(session.fetch).toHaveBeenCalledTimes(1);
  expect(requests).toHaveLength(0);
});

it('forwards a request without the headers that belong to the app itself', async () => {
  const { ask, cancellation } = install();
  const document = cancellation.beginDocument();
  const answer = ask('/api/me', {
    headers: {
      cookie: 'lyk_session=stolen',
      'x-workspace-id': 'w1',
      'x-lykeion-desktop-request': `${document}.${randomUUID()}`,
      'x-lykeion-desktop-native-auth': 'forged',
    },
  });
  const request = await next();
  expect(request.headers).toEqual({ 'x-workspace-id': 'w1' });
  expect(request.options).toMatchObject({
    method: 'GET',
    redirect: 'manual',
    bypassCustomProtocolHandlers: true,
  });
  request.answer(200, '{"id":"u1"}', {
    'content-type': 'application/json',
    'set-cookie': ['a=1', 'b=2'],
  });
  const response = await answer;
  expect(await response.json()).toEqual({ id: 'u1' });
  expect(response.headers.get('content-type')).toBe('application/json');
});

it('sends a body in full', async () => {
  const { ask } = install();
  const answer = ask('/api/cards', { method: 'POST', body: 'x'.repeat(100_000) });
  const request = await next();
  await vi.waitFor(() => expect(request.writableFinished).toBe(true));
  expect(request.sent).toHaveLength(100_000);
  expect(request.chunkedEncoding).toBe(true);
  request.answer(204);
  expect((await answer).body).toBeNull();
});

it('hands redirects to the page instead of following them', async () => {
  const { ask } = install();
  const answer = ask('/api/files/1');
  (await next()).emit('redirect', 302, 'GET', 'https://files.example/1', { 'x-kind': ['file'] });
  const response = await answer;
  expect([
    response.status,
    response.headers.get('location'),
    response.headers.get('x-kind'),
  ]).toEqual([302, 'https://files.example/1', 'file']);
});

it('stops a request the page cancelled, whichever arrives first', async () => {
  const { ask, cancellation } = install();
  const document = cancellation.beginDocument();
  const id = `${document}.${randomUUID()}`;
  const answer = ask('/api/me', { headers: { 'x-lykeion-desktop-request': id } });
  const request = await next();
  cancellation.cancel(id);
  await expect(answer).rejects.toThrow('Request aborted');
  expect(request.abort).toHaveBeenCalled();
  const early = `${document}.${randomUUID()}`;
  cancellation.cancel(early);
  await expect(ask('/api/me', { headers: { 'x-lykeion-desktop-request': early } })).rejects.toThrow(
    'Request aborted',
  );
});

it('reports a network failure, and one that starts with none', async () => {
  const { ask } = install();
  const answer = ask('/api/me');
  (await next()).emit('error', new Error('offline'));
  await expect(answer).rejects.toThrow('offline');
  net.request.mockImplementation(() => {
    throw new Error('no session');
  });
  await expect(ask('/api/me')).rejects.toThrow('no session');
});

it('sends a sign-in only when it was reserved, marked as the desktop’s', async () => {
  const beforeVerification = vi.fn(async (_token: string, headers: Record<string, string>) => {
    headers.Cookie = 'lyk_session=now';
  });
  const { ask, auth, native } = install({ beforeVerification });
  const code = (headers = {}) => ask('/auth/verify-code', { method: 'POST', body: '{}', headers });
  expect((await code()).status).toBe(503);
  expect(requests).toHaveLength(0);
  const answer = code({ 'x-lykeion-desktop-auth-reservation': 'token-1' });
  const request = await next();
  expect(auth!.continue).toHaveBeenCalledWith(-2, 'token-1', '/auth/verify-code');
  expect(request.headers['x-lykeion-client']).toBe('desktop');
  // The marker lets this one request through once, and never reaches the server.
  const marker = request.headers['x-lykeion-desktop-native-auth']!;
  const details = {
    id: 5,
    url: `${origin}/auth/verify-code`,
    requestHeaders: { 'X-Lykeion-Desktop-Native-Auth': marker },
  };
  expect(await native(details)).toEqual({ requestHeaders: { Cookie: 'lyk_session=now' } });
  expect(await native(details)).toEqual({ cancel: true });
  request.answer(200, '{}');
  await (await answer).text();
  await vi.waitFor(() => expect(auth!.finish).toHaveBeenCalledWith(-2));
});

it.each([
  ['the server confirms it', (r: NetRequest) => r.answer(204), null],
  ['the server refuses it', (r: NetRequest) => r.answer(500, 'no'), '1'],
  ['the server cannot be reached', (r: NetRequest) => r.emit('error', new Error('offline')), '1'],
  ['the answer never ends', (r: NetRequest) => r.answer(200, 'x'.repeat(70_000)), '1'],
])('always signs out on this computer when %s', async (_, act, local) => {
  const completeLogout = vi.fn(async () => {});
  const { ask, auth } = install({ completeLogout, waitForLogoutTurn: async () => {} });
  const answer = ask('/auth/logout', {
    method: 'POST',
    headers: { 'x-lykeion-desktop-auth-reservation': 't' },
  });
  act(await next());
  const response = await answer;
  expect(response.status).toBe(204);
  expect(response.headers.get('X-Lykeion-Local-Logout')).toBe(local);
  expect(completeLogout).toHaveBeenCalledTimes(1);
  expect(auth!.finish).toHaveBeenCalledTimes(1);
});

it('does not read who is signed in while a sign-in is unsettled', async () => {
  const { ask } = install({
    waitForIdentityRead: async () => {
      throw new Error('busy');
    },
  });
  expect((await ask('/api/me')).status).toBe(503);
  expect(requests).toHaveLength(0);
});

it('holds requests back until sign-out has finished, and drops them if it cannot', async () => {
  let blocked = true;
  const { listeners } = install({
    networkBlocked: () => blocked,
    networkReady: async () => {
      blocked = false;
    },
  });
  const details = { id: 1, url: `${origin}/api/me`, method: 'GET', resourceType: 'xhr' };
  expect(await new Promise((resolve) => listeners.before!(details, resolve))).toEqual({
    cancel: false,
  });
  const failed = install({ networkReady: () => Promise.reject(new Error('gone')) });
  expect(await new Promise((resolve) => failed.listeners.before!(details, resolve))).toEqual({
    cancel: true,
  });
  expect(
    await new Promise((resolve) =>
      failed.listeners.before!({ ...details, url: `${origin}/%E0%A4%A` }, resolve),
    ),
  ).toEqual({ cancel: true });
});
