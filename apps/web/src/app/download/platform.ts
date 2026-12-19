export type DownloadPlatform = 'mac-arm64' | 'mac-x64' | 'linux-arm64' | 'linux-x64' | 'win-x64';

export const downloads: { id: DownloadPlatform; name: string; formats: string[] }[] = [
  { id: 'mac-arm64', name: 'macOS Apple Silicon', formats: ['.dmg', '.zip'] },
  { id: 'mac-x64', name: 'macOS Intel', formats: ['.dmg', '.zip'] },
  { id: 'linux-x64', name: 'Linux x64', formats: ['.AppImage', '.deb'] },
  { id: 'linux-arm64', name: 'Linux ARM64', formats: ['.AppImage', '.deb'] },
  { id: 'win-x64', name: 'Windows x64', formats: ['.exe'] },
];

export function downloadPlatform(platform: string, architecture: string): DownloadPlatform | null {
  const os = platform.toLowerCase();
  const cpu = architecture.toLowerCase();
  const arch = /^(arm|arm64|aarch64)$/.test(cpu) ? 'arm64' : /^(x86|x64|x86_64|amd64)$/.test(cpu) ? 'x64' : null;
  if (!arch) return null;
  if (os === 'macos' || os === 'mac') return `mac-${arch}`;
  if (os === 'linux') return `linux-${arch}`;
  if (os === 'windows' && arch === 'x64') return 'win-x64';
  return null;
}

export type DesktopOS = 'macOS' | 'Windows' | 'Linux';

// Phones, tablets and ChromeOS return null: none of the desktop files run there.
export function detectOS(userAgent: string, touchPoints: number): DesktopOS | null {
  if (/Android|iPhone|iPad|iPod|CrOS/i.test(userAgent)) return null;
  if (/Windows NT/i.test(userAgent)) return 'Windows';
  // iPadOS Safari reports itself as a Mac, but no Mac has a touch screen.
  if (/Macintosh/i.test(userAgent)) return touchPoints > 1 ? null : 'macOS';
  return /Linux/i.test(userAgent) ? 'Linux' : null;
}

// Browsers without client hints (Firefox, Safari) only name the CPU on Linux and 64-bit Windows.
export function userAgentPlatform(userAgent: string): DownloadPlatform | null {
  if (/Android/i.test(userAgent)) return null;
  if (/Windows NT/i.test(userAgent)) return /Win64|WOW64/i.test(userAgent) ? downloadPlatform('windows', 'x64') : null;
  if (/Linux/i.test(userAgent)) return downloadPlatform('linux', userAgent.match(/\b(x86_64|aarch64)\b/i)?.[0] || '');
  return null;
}
