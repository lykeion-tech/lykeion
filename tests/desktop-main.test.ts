// @vitest-environment node
import { randomUUID } from 'node:crypto';
import { EventEmitter } from 'node:events';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  realpathSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { Writable } from 'node:stream';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { LogoutIntent } from '../apps/desktop/src/desktop-logout-intent';

// Runs the desktop's real main process code. Electron, the daemon manager and
// the updater are played; everything else, such as the frame checks, the
// sign-in gate and the files it writes, is the code people run.

const origin = 'https://lab.example';
const entry = `${origin}/__lykeion_desktop__/`;
const preview = 'http://127.0.0.1:1430';
const sessionCookie = {
  name: 'lyk_session',
  value: 'abc',
  hostOnly: true,
  httpOnly: true,
  secure: true,
  path: '/',
  domain: 'lab.example',
};

class Contents extends EventEmitter {
  mainFrame = { url: entry };
  crashed = false;
  send = vi.fn();
  reload = vi.fn();
  openHandler?: () => { action: string };
  permission?: (contents: unknown, name: string, answer: (allowed: boolean) => void) => void;
  session = {
    setPermissionRequestHandler: (handler: Contents['permission']) => {
      this.permission = handler;
    },
  };
  setWindowOpenHandler(handler: () => { action: string }) {
    this.openHandler = handler;
  }
  isDestroyed = () => false;
  isCrashed = () => this.crashed;
}
class FakeWindow extends EventEmitter {
  webContents = new Contents();
  minimized = false;
  loadURL = vi.fn(async (_url: string) => {});
  restore = vi.fn();
  focus = vi.fn();
  constructor(readonly options: { webPreferences: Record<string, unknown> }) {
    super();
    desk.windows.push(this);
  }
  isMinimized = () => this.minimized;
  isDestroyed = () => false;
}
type Event = { sender: unknown; senderFrame: unknown; returnValue?: unknown };
type Listener = (event: Event, ...args: unknown[]) => unknown;
type Gate = (
  request: Record<string, unknown>,
  done: (verdict: { cancel?: boolean }) => void,
) => void;

function playDesktop() {
  const jar: Record<string, unknown>[] = [];
  const cookies = Object.assign(new EventEmitter(), {
    get: vi.fn(async () => [...jar]),
    remove: vi.fn(async () => void jar.splice(0)),
    flushStore: vi.fn(async () => {}),
  });
  const gates = {} as { before: Gate; protocol: (request: Request) => Promise<Response> };
  const app = Object.assign(new EventEmitter(), {
    isPackaged: false,
    setName: vi.fn(),
    setPath: vi.fn(),
    getPath: () => home,
    getVersion: () => '1.0.0',
    requestSingleInstanceLock: (): boolean => true,
    whenReady: () => Promise.resolve(),
    exit: vi.fn(),
    quit: vi.fn(() => {
      let prevented = false;
      app.emit('before-quit', { preventDefault: () => (prevented = true) });
      if (!prevented) desk.closed = true;
    }),
  });
  return {
    app,
    jar,
    cookies,
    gates,
    closed: false,
    windows: [] as FakeWindow[],
    handled: new Map<string, Listener>(),
    heard: new Map<string, Listener>(),
    session: {
      cookies,
      fetch: vi.fn(async (_url: string) => Response.json({ id: 'u1', name: 'Ada' })),
      webRequest: {
        onBeforeRequest: (_filter: unknown, gate: Gate) => (gates.before = gate),
        onBeforeSendHeaders: vi.fn(),
        onCompleted: vi.fn(),
        onErrorOccurred: vi.fn(),
      },
      protocol: {
        handle: (_scheme: string, handler: typeof gates.protocol) => (gates.protocol = handler),
      },
    },
    showErrorBox: vi.fn(),
    showMessageBox: vi.fn(async () => ({ response: 1 })),
    openExternal: vi.fn(async () => {}),
    showItemInFolder: vi.fn(),
    menu: vi.fn(),
    request: vi.fn((): unknown => {
      throw new Error('offline');
    }),
    daemon: {
      options: {} as Record<string, unknown>,
      status: (_snapshot: unknown) => {},
      startPolling: vi.fn(),
      beforeQuit: vi.fn(async () => {}),
      resumeAfterQuit: vi.fn(),
      storageRoots: () => [join(home, 'studies')],
      getSnapshot: vi.fn(async () => ({ state: 'running' })),
      start: vi.fn(),
      stop: vi.fn(),
      configureSession: vi.fn(),
    },
    updater: {
      check: vi.fn(async () => ({ state: 'downloaded', version: '1.1.0' })),
      ready: vi.fn(() => true),
      install: vi.fn(() => desk.app.quit()),
      stop: vi.fn(),
    },
  };
}

let home = '';
let desk: ReturnType<typeof playDesktop>;
const platform = process.platform;
const playOn = (value: string) => Object.defineProperty(process, 'platform', { value });
const window = () => desk.windows.at(-1)!;

interface Start {
  packaged?: boolean;
  preview?: string;
  config?: string;
  files?: Record<string, string>;
  first?: boolean;
}
async function start({ packaged = false, preview, config, files = {}, first = true }: Start = {}) {
  desk.app.isPackaged = packaged;
  Object.defineProperty(process, 'resourcesPath', { value: home, configurable: true });
  desk.app.requestSingleInstanceLock = () => first;
  vi.stubEnv('LYKEION_RENDERER_URL', preview);
  vi.stubEnv('LYK_API_URL', origin);
  mkdirSync(join(home, '.lyk'), { recursive: true });
  writeFileSync(
    join(home, '.lyk', 'desktop.json'),
    config ?? JSON.stringify({ schemaVersion: 1, apiUrl: origin }),
  );
  vi.resetModules();
  vi.doMock('node:os', async (actual) => ({
    default: { ...(await actual<typeof import('node:os')>()), homedir: () => home },
  }));
  vi.doMock('node:fs/promises', async (actual) => {
    const fs = await actual<typeof import('node:fs/promises')>();
    return {
      ...fs,
      readFile: (file: string, encoding: 'utf8') => {
        const name = Object.keys(files).find((f) => String(file).endsWith(f));
        return name ? Promise.resolve(files[name]) : fs.readFile(file, encoding);
      },
    };
  });
  vi.doMock('electron', () => ({
    app: desk.app,
    BrowserWindow: FakeWindow,
    dialog: { showErrorBox: desk.showErrorBox, showMessageBox: desk.showMessageBox },
    ipcMain: {
      handle: (channel: string, listener: Listener) => desk.handled.set(channel, listener),
      on: (channel: string, listener: Listener) => desk.heard.set(channel, listener),
    },
    Menu: {
      buildFromTemplate: (items: unknown) => ({ popup: () => desk.menu(items) }),
    },
    session: { fromPartition: () => desk.session },
    shell: { openExternal: desk.openExternal, showItemInFolder: desk.showItemInFolder },
    net: { request: desk.request },
    Notification: class {},
  }));
  vi.doMock('../apps/desktop/src/daemon-manager', async (actual) => ({
    ...(await actual<typeof import('../apps/desktop/src/daemon-manager')>()),
    DaemonManager: function (options: Record<string, unknown>) {
      return Object.assign(desk.daemon, {
        options,
        onStatusChange: (listener: (snapshot: unknown) => void) => (desk.daemon.status = listener),
        verificationOwner: () => ({ current: () => true, verify: async () => true }),
      });
    },
  }));
  vi.doMock('../apps/desktop/src/desktop-updater', () => ({
    startDesktopUpdater: () => desk.updater,
  }));
  await import('../apps/desktop/src/main');
}
async function open(options: Start = {}) {
  await start(options);
  await vi.waitFor(() => expect(desk.windows).toHaveLength(1));
  if (options.preview) window().webContents.mainFrame.url = options.preview + '/';
}

const trusted = (): Event => ({
  sender: window().webContents,
  senderFrame: window().webContents.mainFrame,
});
const invoke = async (channel: string, ...args: unknown[]) =>
  desk.handled.get(`lykeion:${channel}`)!(trusted(), ...args);
function send(channel: string, ...args: unknown[]) {
  const event = trusted();
  desk.heard.get(`lykeion:${channel}`)!(event, ...args);
  return event.returnValue;
}
const openDocument = () => send('document-start') as { id: string; verificationPending: boolean };
const errors = () => desk.showErrorBox.mock.calls.map(([title]) => title);
const marker = (kind: 'logout' | 'verification') => new LogoutIntent(home, origin, kind);
/** Whether the page may reach the server now. */
const reaches = () =>
  new Promise<boolean>((resolve) =>
    desk.gates.before(
      { id: 1, url: `${origin}/api/cards`, method: 'GET', resourceType: 'xhr' },
      ({ cancel }) => resolve(!cancel),
    ),
  );

beforeEach(() => {
  home = realpathSync(mkdtempSync(join(tmpdir(), 'lyk-desktop-main-')));
  desk = playDesktop();
  vi.spyOn(console, 'error').mockImplementation(() => {});
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllEnvs();
  vi.restoreAllMocks();
  playOn(platform);
  rmSync(home, { recursive: true, force: true });
});

const release = {
  packaged: true,
  files: {
    'desktop-build.json': JSON.stringify({ commit: 'a'.repeat(40), daemonSHA256: 'b'.repeat(64) }),
  },
};

// ---- Who may ask the main process for anything

const strangers: [string, () => Event][] = [
  [
    'another window',
    () => ({ sender: new Contents(), senderFrame: window().webContents.mainFrame }),
  ],
  [
    'a frame inside the page',
    () => ({ sender: window().webContents, senderFrame: { url: entry } }),
  ],
  ['a page of another site', () => at('https://evil.example/__lykeion_desktop__/')],
  ['another page of the server', () => at(`${origin}/docs/`)],
];
function at(url: string) {
  window().webContents.mainFrame.url = url;
  return trusted();
}

it.each(strangers)('answers nothing to %s, on any channel', async (_, stranger) => {
  playOn('linux');
  await open(release); // with an update waiting to install
  mkdirSync(join(home, 'studies'));
  const { id } = openDocument();
  const token = send('reserve-auth', '/auth/verify-code');
  expect(token).toEqual(expect.any(String));
  // A verified account and a request on its way: only the frame check is left to refuse.
  const { DesktopVerification } = await import('../apps/desktop/src/desktop-verification');
  vi.spyOn(DesktopVerification.prototype, 'matches').mockReturnValue(true);
  vi.spyOn(DesktopVerification.prototype, 'prepare').mockResolvedValue(true);
  const abort = vi.fn();
  desk.request.mockReturnValue(
    Object.assign(new Writable({ write: (_chunk, _encoding, done) => done() }), {
      setHeader: () => {},
      abort,
    }),
  );
  const request = `${id}.${randomUUID()}`;
  desk.gates
    .protocol(
      new Request(`${origin}/api/cards`, { headers: { 'x-lykeion-desktop-request': request } }),
    )
    .catch(() => {});
  const args: Record<string, unknown[]> = {
    'lykeion:reveal-path': [join(home, 'studies')],
    'lykeion:open-external': ['https://example.org'],
    'lykeion:cancel-request': [request],
    'lykeion:reserve-auth': ['/auth/logout'],
    'lykeion:release-auth': [token],
    'lykeion:reload-after-authentication': [id],
    'lykeion:read-verification': [id],
    'lykeion:can-retain-verification': [id, 'u1'],
    'lykeion:finish-verification': [id, 'u1', 'receipt', false],
  };
  const event = stranger();
  // Every channel there is, so a new one that forgets its check fails here.
  expect(desk.handled.size + desk.heard.size).toBeGreaterThan(20);
  const refusals = [undefined, null, false, 'Invalid sender', 'Invalid verification request'];
  for (const [channel, listener] of [...desk.handled, ...desk.heard]) {
    const asked = { ...event };
    const answer = await Promise.race([
      Promise.resolve()
        .then(() => listener(asked, ...(args[channel] ?? [])))
        .then((value) => value ?? asked.returnValue)
        .catch((error: Error) => error.message),
      new Promise((resolve) => setTimeout(resolve, 500, 'went ahead')),
    ]);
    expect(refusals, channel).toContain(answer);
  }
  expect(desk.openExternal).not.toHaveBeenCalled();
  expect(desk.showItemInFolder).not.toHaveBeenCalled();
  expect(desk.app.quit).not.toHaveBeenCalled();
  expect(desk.daemon.getSnapshot).not.toHaveBeenCalled();
  expect(desk.daemon.stop).not.toHaveBeenCalled();
  expect(abort).not.toHaveBeenCalled();
  expect(marker('verification').exists()).toBe(true);
  expect(errors()).toEqual([]);
  // The page's own sign-in is still held: a reload waits until the page gives it up.
  window().webContents.mainFrame.url = entry;
  expect(send('reload-after-authentication', id)).toBe(true);
  await new Promise(setImmediate);
  expect(window().webContents.reload).not.toHaveBeenCalled();
  send('release-auth', token);
  await vi.waitFor(() => expect(window().webContents.reload).toHaveBeenCalledTimes(1));
  send('cancel-request', request);
  expect(abort).toHaveBeenCalled();
});

it('answers its own page', async () => {
  await open();
  expect(await invoke('daemon:getSnapshot')).toEqual({ state: 'running' });
  await invoke('open-documentation');
  expect(desk.openExternal).toHaveBeenCalledWith('https://app.lykeion.tech/docs/');
  expect(await invoke('updates:check')).toEqual({ state: 'unavailable' });
  expect(await invoke('updates:install')).toBe(false);
});

it('keeps Google sign-in unreachable until it is released', async () => {
  await open();
  expect(
    [...desk.handled.keys(), ...desk.heard.keys()].filter((c) => c.includes('google')),
  ).toEqual([]);
});

it('opens only web and mail links outside the app', async () => {
  await open();
  for (const url of [
    'file:///etc/passwd',
    'javascript:alert(1)',
    'https://a:b@example.org',
    'lyk://x',
    7,
  ])
    send('open-external', url);
  expect(desk.openExternal).not.toHaveBeenCalled();
  send('open-external', 'https://doi.org/10.1/x');
  expect(desk.openExternal).toHaveBeenCalledWith('https://doi.org/10.1/x');
});

it('reveals only Lykeion’s own folders', async () => {
  await open();
  const study = join(home, 'studies', 's1');
  const secret = join(home, 'secret');
  mkdirSync(study, { recursive: true });
  mkdirSync(secret);
  symlinkSync(secret, join(home, 'studies', 'link'));
  expect(await invoke('reveal-path', study)).toBe(true);
  expect(desk.showItemInFolder).toHaveBeenCalledWith(study);
  for (const path of [
    secret,
    join(home, 'studies', 'link'),
    `${study}/../../secret`,
    'studies',
    null,
  ])
    expect(await invoke('reveal-path', path)).toBe(false);
  expect(desk.showItemInFolder).toHaveBeenCalledTimes(1);
});

// ---- The window

it('opens the dashboard in a sandboxed window that cannot be led elsewhere', async () => {
  await open();
  const { options, loadURL, webContents } = window();
  expect(loadURL).toHaveBeenCalledWith(entry);
  expect(options.webPreferences).toMatchObject({
    sandbox: true,
    contextIsolation: true,
    nodeIntegration: false,
    session: desk.session,
  });
  expect(webContents.openHandler!()).toEqual({ action: 'deny' });
  const leave = { preventDefault: vi.fn() };
  webContents.emit('will-navigate', leave);
  expect(leave.preventDefault).toHaveBeenCalled();
  const allowed = ['clipboard-sanitized-write', 'clipboard-read', 'media', 'geolocation'].filter(
    (name) => {
      let answer = false;
      webContents.permission!(null, name, (value) => (answer = value));
      return answer;
    },
  );
  expect(allowed).toEqual(['clipboard-sanitized-write']);
});

it('offers editing where text can be edited, and copying where it is selected', async () => {
  await open();
  const editFlags = { canCut: false, canCopy: true, canPaste: true, canSelectAll: true };
  const rightClick = (isEditable: boolean, selectionText: string) =>
    window().webContents.emit('context-menu', {}, { isEditable, selectionText, editFlags });
  rightClick(false, ' ');
  expect(desk.menu).not.toHaveBeenCalled();
  rightClick(false, 'memory');
  expect(desk.menu).toHaveBeenLastCalledWith([{ role: 'copy' }]);
  rightClick(true, '');
  expect(desk.menu.mock.lastCall![0]).toContainEqual({ role: 'cut', enabled: false });
  expect(desk.menu.mock.lastCall![0]).toContainEqual({ role: 'paste', enabled: true });
});

it('sends the daemon’s status only to a page that can hear it', async () => {
  await open();
  desk.daemon.status({ state: 'running' });
  expect(window().webContents.send).toHaveBeenCalledWith('lykeion:daemon:status', {
    state: 'running',
  });
  window().webContents.crashed = true;
  desk.daemon.status({ state: 'stopped' });
  expect(window().webContents.send).toHaveBeenCalledTimes(1);
});

it('offers to reopen a dashboard that crashed', async () => {
  await open();
  desk.showMessageBox.mockResolvedValue({ response: 0 });
  window().webContents.emit('render-process-gone', {}, { reason: 'crashed' });
  await vi.waitFor(() => expect(window().loadURL).toHaveBeenCalledTimes(2));
  expect(desk.showMessageBox).toHaveBeenCalledTimes(1);
});

it('keeps running without a window on a Mac, and quits elsewhere', async () => {
  await open();
  window().emit('closed');
  desk.daemon.status({ state: 'running' }); // nobody to tell
  playOn('darwin');
  desk.app.emit('window-all-closed');
  expect(desk.app.quit).not.toHaveBeenCalled();
  desk.app.emit('activate');
  desk.app.emit('activate');
  expect(desk.windows).toHaveLength(2);
  playOn('linux');
  desk.app.emit('window-all-closed');
  expect(desk.app.quit).toHaveBeenCalled();
});

// ---- Starting

it('leaves a second copy to the first, which comes forward', async () => {
  await start({ first: false });
  await new Promise(setImmediate);
  expect([desk.windows.length, desk.closed]).toEqual([0, true]);
  desk = playDesktop();
  await open();
  window().minimized = true;
  desk.app.emit('second-instance');
  expect(window().restore).toHaveBeenCalled();
  expect(window().focus).toHaveBeenCalled();
});

it('explains a server address it cannot use instead of opening', async () => {
  await start({ config: '{"schemaVersion":1,"apiUrl":"http://lab.example"}' });
  await vi.waitFor(() => expect(desk.app.quit).toHaveBeenCalled());
  expect(desk.showErrorBox).toHaveBeenCalledWith(
    'Lykeion configuration error',
    expect.stringContaining('Use an HTTPS server origin'),
  );
  expect(desk.windows).toHaveLength(0);
});

it('finishes a sign-out that was cut short before it opens', async () => {
  desk.jar.push(sessionCookie);
  marker('logout').mark();
  await open();
  expect(desk.jar).toEqual([]);
  expect(marker('logout').exists()).toBe(false);
});

it('does not open while an old session cannot be cleared', async () => {
  desk.jar.push(sessionCookie);
  desk.cookies.remove.mockImplementation(async () => {});
  marker('logout').mark();
  await start();
  await vi.waitFor(() => expect(desk.app.exit).toHaveBeenCalledWith(1));
  expect(errors()).toEqual(['Lykeion could not start']);
  expect(desk.windows).toHaveLength(0);
  expect(marker('logout').exists()).toBe(true);
});

it('runs against a preview only from a known address, and never when packaged', async () => {
  await expect(start({ preview: 'http://evil.example' })).rejects.toThrow(
    'Unsupported development renderer origin',
  );
  desk = playDesktop();
  await open({ preview });
  expect(window().loadURL).toHaveBeenCalledWith(preview);
  await invoke('open-documentation');
  expect(desk.openExternal).toHaveBeenCalledTimes(1);
  // A preview has no session of its own, so nothing of sign-in answers.
  expect(send('document-start')).toBeNull();
  expect(send('reserve-auth', '/auth/logout')).toBeNull();
  await expect(invoke('retry-logout')).rejects.toThrow('Invalid sender');
  window().webContents.mainFrame.url = entry;
  await expect(invoke('open-documentation')).rejects.toThrow('Invalid sender');
  desk = playDesktop();
  await open({ packaged: true, preview });
  expect(window().loadURL).toHaveBeenCalledWith(entry);
});

// ---- Signing in and out

it('keeps private reads gated until the page has confirmed who signed in', async () => {
  await open();
  expect(openDocument().verificationPending).toBe(false);
  expect(send('reserve-auth', '/api/tokens')).toBeNull();
  const token = send('reserve-auth', '/auth/verify-code');
  expect(send('reserve-auth', '/auth/verify-code')).toBeNull();
  send('release-auth', token);
  const { id, verificationPending } = openDocument();
  expect(verificationPending).toBe(true);
  const { receipt, user } = (await invoke('read-verification', id)) as {
    receipt: string;
    user: { id: string };
  };
  expect(user.id).toBe('u1');
  expect(send('finish-verification', id, 'u2', receipt, false)).toBe(false);
  expect(send('finish-verification', id, 'u1', 'made-up', false)).toBe(false);
  // Nothing proved that the same account was signed in before.
  expect(await invoke('can-retain-verification', id, 'u1')).toBe(false);
  expect(send('finish-verification', id, 'u1', receipt, true)).toBe(false);
  expect(marker('verification').exists()).toBe(true);
  expect(send('finish-verification', id, 'u1', receipt, false)).toBe(true);
  expect(marker('verification').exists()).toBe(false);
  expect(openDocument().verificationPending).toBe(false);
});

it('drops what it read when the session changes before it is confirmed', async () => {
  await open();
  send('release-auth', send('reserve-auth', '/auth/verify-code'));
  const { id } = openDocument();
  const { receipt } = (await invoke('read-verification', id)) as { receipt: string };
  desk.cookies.emit('changed', {}, { name: 'theme' });
  desk.cookies.emit('changed', {}, { name: 'lyk_session' });
  expect(send('finish-verification', id, 'u1', receipt, false)).toBe(false);
  const stale = id;
  openDocument();
  await expect(invoke('read-verification', stale)).rejects.toThrow('Invalid verification request');
  expect(send('reload-after-authentication', stale)).toBe(false);
});

it('says so when the page goes away during a sign-in', async () => {
  await open();
  openDocument();
  send('reserve-auth', '/auth/verify-code');
  window().webContents.emit('render-process-gone', {}, { reason: 'clean-exit' });
  expect(errors()).toEqual(['Sign-in interrupted']);
});

it('reloads the page only once the sign-in has finished', async () => {
  await open();
  const { id } = openDocument();
  const token = send('reserve-auth', '/auth/verify-code');
  expect(send('reload-after-authentication', id)).toBe(true);
  await new Promise(setImmediate);
  expect(window().webContents.reload).not.toHaveBeenCalled();
  send('release-auth', token);
  await vi.waitFor(() => expect(window().webContents.reload).toHaveBeenCalledTimes(1));
});

it('signs out on this computer even when the server cannot be reached', async () => {
  await open();
  openDocument();
  desk.jar.push(sessionCookie);
  const token = send('reserve-auth', '/auth/logout') as string;
  expect(marker('logout').exists()).toBe(true);
  const response = await desk.gates.protocol(
    new Request(`${origin}/auth/logout`, {
      method: 'POST',
      headers: { 'x-lykeion-desktop-auth-reservation': token },
    }),
  );
  expect([response.status, response.headers.get('X-Lykeion-Local-Logout')]).toEqual([204, '1']);
  expect(desk.jar).toEqual([]);
  expect(marker('logout').exists()).toBe(false);
  expect(await reaches()).toBe(true);
});

it.each([
  ['the page gives it up', (token: unknown) => void send('release-auth', token)],
  ['the page reloads', () => void openDocument()],
])('cuts the server off until a sign-out is finished when %s', async (_, interrupt) => {
  await open();
  openDocument();
  desk.jar.push(sessionCookie);
  desk.cookies.remove.mockImplementationOnce(async () => {});
  interrupt(send('reserve-auth', '/auth/logout'));
  await vi.waitFor(() => expect(desk.cookies.remove).toHaveBeenCalled());
  await new Promise(setImmediate);
  expect(await reaches()).toBe(false);
  expect(send('reserve-auth', '/auth/verify-code')).toBeNull();
  const stranger = { sender: new Contents(), senderFrame: {} };
  await expect(desk.handled.get('lykeion:retry-logout')!(stranger)).rejects.toThrow(
    'Invalid sender',
  );
  expect(await invoke('retry-logout')).toBe(true);
  expect(desk.jar).toEqual([]);
  expect(await reaches()).toBe(true);
  expect(await invoke('retry-logout')).toBe(false);
});

// ---- Quitting and updating

it('saves the session and lets the daemon finish before it quits', async () => {
  await open();
  let finish = () => {};
  desk.daemon.beforeQuit.mockReturnValue(new Promise<void>((resolve) => (finish = resolve)));
  desk.app.quit();
  desk.app.quit();
  await new Promise(setImmediate);
  expect(desk.closed).toBe(false);
  finish();
  await vi.waitFor(() => expect(desk.closed).toBe(true));
  expect(desk.daemon.beforeQuit).toHaveBeenCalledTimes(1);
  expect(desk.cookies.flushStore).toHaveBeenCalled();
});

it('quits even when the daemon cannot be stopped', async () => {
  await open();
  desk.daemon.beforeQuit.mockRejectedValue(new Error('stuck'));
  desk.app.quit();
  await vi.waitFor(() => expect(desk.closed).toBe(true));
  expect(errors()).toEqual([]);
});

it('stays open while a sign-in is on its way, and can quit later', async () => {
  await open();
  openDocument();
  const token = send('reserve-auth', '/auth/verify-code');
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  desk.app.quit();
  await vi.advanceTimersByTimeAsync(15_000);
  vi.useRealTimers();
  await vi.waitFor(() => expect(errors()).toEqual(['Lykeion could not close']));
  expect(desk.closed).toBe(false);
  expect(desk.daemon.resumeAfterQuit).toHaveBeenCalled();
  send('release-auth', token);
  desk.app.quit();
  await vi.waitFor(() => expect(desk.closed).toBe(true));
});

it('stays open when the session cannot be saved', async () => {
  await open();
  desk.cookies.flushStore.mockRejectedValueOnce(new Error('disk full'));
  desk.app.quit();
  await vi.waitFor(() => expect(errors()).toEqual(['Lykeion could not close']));
  expect(desk.closed).toBe(false);
  await vi.waitFor(() => expect(desk.cookies.flushStore).toHaveBeenCalledTimes(2));
  desk.app.quit();
  await vi.waitFor(() => expect(desk.closed).toBe(true));
});

it('installs a downloaded update only after the app’s own shutdown', async () => {
  playOn('linux');
  await open(release);
  expect(desk.daemon.options).toMatchObject({
    packaged: true,
    revision: 'a'.repeat(40),
    cliPath: join(home, 'bin', 'lyk'),
  });
  expect(await invoke('updates:check')).toEqual({ state: 'downloaded', version: '1.1.0' });
  desk.updater.ready.mockReturnValueOnce(false);
  expect(await invoke('updates:install')).toBe(false);
  void invoke('updates:install');
  await vi.waitFor(() => expect(desk.updater.install).toHaveBeenCalledTimes(1));
  expect(desk.daemon.beforeQuit.mock.invocationCallOrder[0]).toBeLessThan(
    desk.updater.install.mock.invocationCallOrder[0]!,
  );
  expect(desk.cookies.flushStore.mock.invocationCallOrder[0]).toBeLessThan(
    desk.updater.install.mock.invocationCallOrder[0]!,
  );
  expect(desk.closed).toBe(true);
});

it('says an update was not installed when the app could not close', async () => {
  playOn('linux');
  await open(release);
  desk.cookies.flushStore.mockRejectedValueOnce(new Error('disk full'));
  expect(await invoke('updates:install')).toBe(false);
  expect(desk.updater.install).not.toHaveBeenCalled();
});

it('neither updates nor runs a daemon from a release it cannot verify', async () => {
  playOn('linux');
  await open({ packaged: true, files: { 'desktop-build.json': '{"commit":"main"}' } });
  expect(await invoke('updates:check')).toEqual({ state: 'unavailable' });
  expect(desk.daemon.options.runtime).toBeUndefined();
  expect(await (desk.daemon.options.cliAvailable as () => Promise<boolean>)()).toBe(false);
  expect(existsSync(join(home, '.lyk', 'desktop-runtime'))).toBe(false);
});
