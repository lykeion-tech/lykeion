declare const __LYK_PUBLIC_API_ORIGIN__: string;

interface Window {
  lykeionDesktop?: {
    platform: string;
    openDocumentation(): Promise<void>;
    // Older desktop builds lack it. Resolves false when the path is refused or gone.
    revealPath?(path: string): Promise<boolean>;
    googleSignIn?(): Promise<void>;
    submitGoogleCode?(code: string): Promise<boolean>;
    cancelGoogleSignIn?(): void;
    reloadAfterAuthentication?(): boolean;
    updates?: {
      check(): Promise<
        { state: 'current' | 'unavailable' | 'error' } | { state: 'downloaded'; version: string }
      >;
      // Older desktop builds lack it. Resolves false when no update is waiting.
      install?(): Promise<boolean>;
    };
    cancelRequest?(id: string): void;
    requestDocument?: string;
    verificationPending?: boolean;
    readVerification?(): Promise<{ user: unknown; receipt: string }>;
    canRetainVerification?(id: string): Promise<boolean>;
    finishVerification?(id: string | null, receipt?: string, retaining?: boolean): boolean;
    reserveAuth?(path: string): string | null;
    releaseAuth?(token: string): void;
    retryLogout?(): Promise<boolean>;
    daemon?: import('../../desktop/src/daemon-types.js').DesktopDaemonBridge;
    // Only on Windows.
    wsl?: import('../../desktop/src/daemon-types.js').DesktopWslBridge;
  };
}
