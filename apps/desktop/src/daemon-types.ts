import type { SetupStep } from './wsl-setup.js';
import type { WslState } from './wsl.js';

export interface DaemonPreferences {
  autoStart: boolean;
  autoStop: boolean;
}
export interface DaemonSession {
  apiOrigin: string;
  userID: string;
  sessionToken: string;
}
export interface DaemonSnapshot {
  authenticatedUserID: string | null;
  status: 'running' | 'starting' | 'stopped' | 'unknown';
  availability: 'available' | 'unavailable';
  cliAvailable: boolean;
  error: string | null;
  pid: number | null;
  uptime: number | null;
  daemonID: string | null;
  profile: string | null;
  serverURL: string | null;
  deviceName: string | null;
  workspaceCount: number | null;
  os: string | null;
}
export type DesktopPrerequisites =
  | { cliAvailable: false }
  | {
      cliAvailable: true;
      sandbox: boolean;
      claude: boolean;
      codex: boolean;
      sandboxIssue?: 'account_lookup' | 'selected_home' | 'wsl_interop' | 'wsl_automount';
    };
export interface DesktopDaemonBridge {
  refreshPrerequisites(): Promise<DesktopPrerequisites>;
  getSnapshot(): Promise<DaemonSnapshot>;
  getPreferences(): Promise<DaemonPreferences>;
  setPreferences(preferences: DaemonPreferences): Promise<DaemonPreferences>;
  configureSession(session: DaemonSession): Promise<DaemonSnapshot>;
  clearSession(): Promise<DaemonSnapshot>;
  start(): Promise<DaemonSnapshot>;
  stop(): Promise<DaemonSnapshot>;
  restart(): Promise<DaemonSnapshot>;
  onStatusChange(listener: (snapshot: DaemonSnapshot) => void): () => void;
}
// What a failed setup() rejects with; state is the WSL state it revealed.
export interface WslSetupFailure {
  message: string;
  state?: WslState;
}
// Exposed only on Windows, where agents run in the Lykeion WSL distro.
export interface DesktopWslBridge {
  state(): Promise<WslState>;
  setup(onStep: (step: SetupStep) => void): Promise<void>;
  openTerminal(): Promise<void>;
}
