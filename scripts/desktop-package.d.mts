export function desktopTarget(
  platform: string,
  arch: string,
): {
  goos: string;
  goarch: string;
  builder: string[];
};
export function desktopBuilderArgs(
  target: { builder: string[] },
  directory: boolean,
  signing: { identity: string; keychainProfile?: string; keychain?: string } | undefined,
  signingIntermediate?: boolean,
  maintainer?: string,
  windowsSigning?: WindowsSigning,
): string[];
export function releaseOrigin(value?: string): string;
export function debianMaintainer(
  platform: string,
  args: string[],
  value?: string,
): string | undefined;
export function verifyGoBuild(info: string, commit: string, goos: string, goarch: string): void;
export function verifyBundledBinary(built: string, bundled: string): void;
export function safeBuildEnvironment(
  input: NodeJS.ProcessEnv,
  platform?: string,
): NodeJS.ProcessEnv;
export type WindowsSigning = {
  endpoint: string;
  codeSigningAccountName: string;
  certificateProfileName: string;
  publisherName: string;
};
export function windowsSigningOptions(
  platform: string,
  input: NodeJS.ProcessEnv,
): WindowsSigning | undefined;
export function windowsBuilderSigningArgs(
  signing: WindowsSigning | undefined,
  intermediate: boolean,
): string[];
export function macSigningOptions(
  platform: string,
  input: NodeJS.ProcessEnv,
): { identity: string; keychainProfile?: string; keychain?: string } | undefined;
export function macBuilderSigningArgs(
  signing: { identity: string; keychainProfile?: string; keychain?: string } | undefined,
  intermediate: boolean,
): string[];
export function extractTrackedSnapshot(repo: string, destination: string): void;
export function replaceOutput(source: string, output: string): void;
export function verifyArchive(
  archive: string,
  expected: { version: string; commit: string; platform: string; arch: string; updaterSHA256: string },
  hostedOrigin: string,
  asar: typeof import('@electron/asar'),
  sep?: string,
): void;
export function macFeedRename(platform: string, arch: string): [string, string] | null;
export function portableExecutables(directory: string): string[];
export function trustedSigningScript(signing: WindowsSigning, files: string[]): string;
export function nsisPluginDirectories(nsis: string, resources: string): [string, string];
export function nsisToolsetEnvironment(
  nsis: string,
  resources: string,
): { ELECTRON_BUILDER_NSIS_DIR: string; ELECTRON_BUILDER_NSIS_RESOURCES_DIR: string };
