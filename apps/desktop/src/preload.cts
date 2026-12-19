import { contextBridge, ipcRenderer } from 'electron';
import type {
  DaemonPreferences,
  DaemonSession,
  DaemonSnapshot,
  DesktopDaemonBridge,
  DesktopPrerequisites,
  DesktopWslBridge,
  WslSetupFailure,
} from './daemon-types.js';

const startup =
  window.location.pathname === '/__lykeion_desktop__/'
    ? (ipcRenderer.sendSync('lykeion:document-start') as
        { id: string; verificationPending: boolean } | string | null)
    : null;
const documentID = typeof startup === 'string' ? startup : startup?.id;
// Disabled until the manual-code flow passes full security acceptance.
const manualGoogleEnabled = false;

window.addEventListener(
  'click',
  (event) => {
    if (!event.isTrusted || event.button !== 0 || event.defaultPrevented) return;
    const anchor = event.composedPath().find((item) => item instanceof HTMLAnchorElement);
    if (!(anchor instanceof HTMLAnchorElement) || !anchor.href) return;
    const target = new URL(anchor.href);
    if (
      target.origin === window.location.origin &&
      (anchor.hasAttribute('download') || target.pathname === window.location.pathname)
    )
      return;
    event.preventDefault();
    ipcRenderer.send('lykeion:open-external', target.href);
  },
  true,
);
const daemon: DesktopDaemonBridge = Object.freeze({
  refreshPrerequisites: () =>
    ipcRenderer.invoke('lykeion:daemon:refreshPrerequisites') as Promise<DesktopPrerequisites>,
  getSnapshot: () => ipcRenderer.invoke('lykeion:daemon:getSnapshot') as Promise<DaemonSnapshot>,
  getPreferences: () =>
    ipcRenderer.invoke('lykeion:daemon:getPreferences') as Promise<DaemonPreferences>,
  setPreferences: (value: DaemonPreferences) =>
    ipcRenderer.invoke('lykeion:daemon:setPreferences', value) as Promise<DaemonPreferences>,
  configureSession: (value: DaemonSession) =>
    ipcRenderer.invoke('lykeion:daemon:configureSession', value) as Promise<DaemonSnapshot>,
  clearSession: () => ipcRenderer.invoke('lykeion:daemon:clearSession') as Promise<DaemonSnapshot>,
  start: () => ipcRenderer.invoke('lykeion:daemon:start') as Promise<DaemonSnapshot>,
  stop: () => ipcRenderer.invoke('lykeion:daemon:stop') as Promise<DaemonSnapshot>,
  restart: () => ipcRenderer.invoke('lykeion:daemon:restart') as Promise<DaemonSnapshot>,
  onStatusChange: (listener: (snapshot: DaemonSnapshot) => void) => {
    const receive = (_event: Electron.IpcRendererEvent, snapshot: DaemonSnapshot) =>
      listener(snapshot);
    ipcRenderer.on('lykeion:daemon:status', receive);
    return () => {
      ipcRenderer.removeListener('lykeion:daemon:status', receive);
    };
  },
});
const wsl: DesktopWslBridge = Object.freeze({
  state: () => ipcRenderer.invoke('lykeion:wsl:state') as ReturnType<DesktopWslBridge['state']>,
  setup: async (onStep: Parameters<DesktopWslBridge['setup']>[0]) => {
    const receive = (_event: Electron.IpcRendererEvent, step: Parameters<typeof onStep>[0]) =>
      onStep(step);
    ipcRenderer.on('lykeion:wsl:setup-step', receive);
    try {
      const failure = (await ipcRenderer.invoke('lykeion:wsl:setup')) as WslSetupFailure | null;
      // A plain object: the context bridge strips an Error down to its message.
      if (failure) throw failure;
    } finally {
      ipcRenderer.removeListener('lykeion:wsl:setup-step', receive);
    }
  },
  openTerminal: () => ipcRenderer.invoke('lykeion:wsl:open-terminal') as Promise<void>,
});
contextBridge.exposeInMainWorld(
  'lykeionDesktop',
  Object.freeze({
    platform: process.platform,
    openDocumentation: () => ipcRenderer.invoke('lykeion:open-documentation') as Promise<void>,
    revealPath: (path: string) =>
      ipcRenderer.invoke('lykeion:reveal-path', path) as Promise<boolean>,
    updates: Object.freeze({
      check: () => ipcRenderer.invoke('lykeion:updates:check'),
      install: () => ipcRenderer.invoke('lykeion:updates:install') as Promise<boolean>,
    }),
    ...(documentID
      ? {
          requestDocument: documentID,
          ...(startup && typeof startup !== 'string'
            ? {
                verificationPending: startup.verificationPending,
                readVerification: () => ipcRenderer.invoke('lykeion:read-verification', documentID),
                canRetainVerification: (id: string) =>
                  ipcRenderer.invoke(
                    'lykeion:can-retain-verification',
                    documentID,
                    id,
                  ) as Promise<boolean>,
                finishVerification: (id: string | null, receipt?: string, retaining?: boolean) =>
                  ipcRenderer.sendSync(
                    'lykeion:finish-verification',
                    documentID,
                    id,
                    receipt,
                    retaining,
                  ) === true,
              }
            : {}),
          ...(manualGoogleEnabled
            ? {
                googleSignIn: () =>
                  ipcRenderer.invoke('lykeion:google-sign-in', documentID) as Promise<void>,
                submitGoogleCode: (code: string) =>
                  ipcRenderer.invoke(
                    'lykeion:submit-google-code',
                    documentID,
                    code,
                  ) as Promise<boolean>,
                cancelGoogleSignIn: () =>
                  ipcRenderer.send('lykeion:cancel-google-sign-in', documentID),
              }
            : {}),
          reloadAfterAuthentication: () =>
            ipcRenderer.sendSync('lykeion:reload-after-authentication', documentID) === true,
          cancelRequest: (id: string) => ipcRenderer.send('lykeion:cancel-request', id),
          reserveAuth: (path: string) =>
            ipcRenderer.sendSync('lykeion:reserve-auth', path) as string | null,
          releaseAuth: (token: string) => ipcRenderer.send('lykeion:release-auth', token),
          retryLogout: () => ipcRenderer.invoke('lykeion:retry-logout') as Promise<boolean>,
        }
      : {}),
    daemon,
    ...(process.platform === 'win32' ? { wsl } : {}),
  }),
);
