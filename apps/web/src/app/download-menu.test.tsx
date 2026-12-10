import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import DownloadMenu from './download-menu';

it('links to the download page until a platform and release are known', () => {
  const html = renderToStaticMarkup(<DownloadMenu />);
  expect(html).toContain('href="/download/"');
  expect(html).toContain('Download app');
  expect(html).toContain('aria-expanded="false"');
});
