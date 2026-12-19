import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import DownloadPage from './page';
import * as hooks from './hooks';

it('shows SSH-safe remote machine installation and connection commands', () => {
  const html = renderToStaticMarkup(<DownloadPage />);
  expect(html).toContain('https://raw.githubusercontent.com/lykeion-tech/lykeion/main/scripts/install.sh');
  expect(html).toContain('lyk login --email you@lab.org --server https://app.lykeion.tech');
  expect(html).toContain('lyk workspace switch');
  expect(html).toContain('lyk daemon start');
  expect(html).toContain('Copy install command');
  expect(html).toContain('bubblewrap');
  expect(html).toContain('macOS / Linux');
});

const exe = 'https://github.com/lykeion-tech/lykeion/releases/download/v0.3.0/Lykeion-Setup-0.3.0.exe';
const release = (files: object) => ({ tag: 'v0.3.0', date: '2026-12-20T00:00:00Z', files });

describe('Windows download', () => {
  const render = (platform: string | null, files: object) => {
    vi.spyOn(hooks, 'useDownloadPlatform').mockReturnValue(platform as never);
    vi.spyOn(hooks, 'useLatestRelease').mockReturnValue(release(files) as never);
    return renderToStaticMarkup(<DownloadPage />);
  };
  afterEach(() => vi.restoreAllMocks());

  it('links the installer and explains the unrecognized-app warning', () => {
    const html = render('win-x64', { 'win-x64': { '.exe': exe } });
    expect(html).toContain(`href="${exe}"`);
    expect(html).toContain('Windows may warn that this new app is unrecognized: choose More info, check the publisher, then Run anyway.');
    expect(html).toContain('#install">How to check</a>');
  });
  it('behaves as before Windows when the release has no .exe: no Windows heading or row', () => {
    const html = render('win-x64', { 'mac-arm64': { '.dmg': 'https://example.com/a.dmg' } });
    expect(html).not.toContain('unrecognized');
    expect(html).not.toContain('.exe');
    expect(html).not.toContain('Windows');
    expect(html).toContain('Choose your download');
    expect(html).toContain('href="#all-downloads"');
  });
  it('hides the Windows row from other platforms while the release has no .exe', () => {
    const html = render('mac-arm64', { 'mac-arm64': { '.dmg': 'https://example.com/a.dmg' } });
    expect(html).not.toContain('Windows x64');
  });
  it('lists the Windows row once the release has the .exe', () => {
    const html = render('mac-arm64', { 'win-x64': { '.exe': exe } });
    expect(html).toContain('Windows x64');
  });
  it('does not show the warning on other platforms', () => {
    const html = render('mac-arm64', { 'win-x64': { '.exe': exe }, 'mac-arm64': { '.dmg': 'https://example.com/a.dmg' } });
    expect(html).not.toContain('unrecognized');
  });
});
