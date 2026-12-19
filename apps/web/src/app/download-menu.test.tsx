import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import DownloadMenu from './download-menu';
import * as hooks from './download/hooks';

it('links to the download page until a platform and release are known', () => {
  const html = renderToStaticMarkup(<DownloadMenu />);
  expect(html).toContain('href="/download/"');
  expect(html).toContain('Download app');
  expect(html).toContain('aria-expanded="false"');
});

const menu = vi.hoisted(() => ({ open: false }));
vi.mock('react', async importOriginal => {
  const actual = await importOriginal<typeof import('react')>();
  // The menu list renders only once opened; start it open so static markup includes it.
  return { ...actual, useState: ((init: unknown) => actual.useState(menu.open && init === false ? true : init)) as typeof actual.useState };
});

describe('Windows row', () => {
  const exe = 'https://github.com/lykeion-tech/lykeion/releases/download/v0.3.0/Lykeion-Setup-0.3.0.exe';
  const render = (files: object) => {
    vi.spyOn(hooks, 'useLatestRelease').mockReturnValue({ tag: 'v0.3.0', date: '2026-12-20T00:00:00Z', files } as never);
    return renderToStaticMarkup(<DownloadMenu />);
  };
  beforeEach(() => { menu.open = true; });
  afterEach(() => { menu.open = false; vi.restoreAllMocks(); });

  it('links the installer once the release has one', () => {
    const html = render({ 'win-x64': { '.exe': exe } });
    expect(html).toContain(`href="${exe}"`);
    expect(html).not.toContain('Coming soon</small></span><hr/>');
  });
  it('keeps a disabled Coming soon row while the release has no .exe', () => {
    const html = render({ 'mac-arm64': { '.dmg': 'https://example.com/a.dmg' } });
    expect(html).toMatch(/aria-disabled="true" tabindex="-1"><svg[^>]*>.*?<\/svg><span>Windows<\/span><small>Coming soon/);
    expect(html).toContain('<span>Windows</span><small>Coming soon</small>');
    expect(html).not.toContain('Windows · x64');
  });
});
