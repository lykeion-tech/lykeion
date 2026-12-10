import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import { comparisons } from './compare/content';
import SiteHeader from './site-header';

it('links the Compare and Pricing tabs and leaves the other tabs as labels', () => {
  const html = renderToStaticMarkup(<SiteHeader />);
  const nav = html.match(/<nav[\s\S]*<\/nav>/)?.[0] ?? '';
  const links = [...nav.matchAll(/href="([^"]+)"/g)].map(match => match[1].replace(/\/?$/, '/'));
  expect(links).toEqual([...Object.keys(comparisons).map(slug => `/compare/${slug}/`), '/compare/', '/#pricing/']);
  expect(nav.match(/<button/g)).toHaveLength(1);
  for (const tab of ['Guides', 'Plugins']) expect(nav).toContain(`<li class="site-nav-static">${tab}</li>`);
});
