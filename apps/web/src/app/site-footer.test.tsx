import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import SiteFooter from './site-footer';

it('has no Plugins column', () => {
  const html = renderToStaticMarkup(<SiteFooter />);
  const headings = [...html.matchAll(/<h2>([^<]+)<\/h2>/g)].map(match => match[1]);
  expect(headings).toEqual(['Guides', 'Compare', 'Community', 'Developers', 'Company']);
});
