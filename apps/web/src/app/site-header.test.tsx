import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import { comparisons } from './compare/content';
import { guides } from './guides/content';
import SiteHeader from './site-header';

const nav = () => renderToStaticMarkup(<SiteHeader />).match(/<nav[\s\S]*<\/nav>/)?.[0] ?? '';
const hrefs = (html: string) => [...html.matchAll(/href="([^"]+)"/g)].map(match => match[1].replace(/\/?$/, '/'));

it('links the Guides, Compare and Pricing tabs and leaves Plugins as a label', () => {
  const html = nav();
  expect(hrefs(html)).toEqual([
    ...Object.keys(guides).map(slug => `/guides/${slug}/`), '/guides/',
    ...Object.keys(comparisons).map(slug => `/compare/${slug}/`), '/compare/',
    '/#pricing/',
  ]);
  expect(html.match(/<button/g)).toHaveLength(2);
  expect(html).toContain('<li class="site-nav-static">Plugins</li>');
  expect(html).not.toContain('<li class="site-nav-static">Guides</li>');
});

it('opens the Guides panel onto one row per guide, with its kind, an icon and the footer link', () => {
  const html = nav();
  expect(html).toMatch(/aria-controls="site-nav-guides"/);
  const panel = html.match(/<div class="site-nav-panel" id="site-nav-guides"[\s\S]*?<\/div><\/div>/)?.[0] ?? '';
  const rows = panel.match(/<a class="site-nav-row"[\s\S]*?<\/a>/g) ?? [];
  expect(rows).toHaveLength(Object.keys(guides).length);
  expect(rows).toHaveLength(6);
  Object.entries(guides).forEach(([slug, guide], i) => {
    expect(rows[i]).toMatch(new RegExp(`href="/guides/${slug}/?"`));
    expect(rows[i]).toContain(`<strong>${guide.name}</strong><small>${guide.kind}</small>`);
    expect(rows[i]).toMatch(/<span class="site-nav-mark"><svg[^>]*width="20"[^>]*height="20"/);
  });
  expect(panel).toContain('Plain answers on AI agents in science.');
  expect(panel).toMatch(/<a href="\/guides\/?">All guides/);
});

it('keeps the Compare panel as it was', () => {
  const panel = nav().match(/<div class="site-nav-panel" id="site-nav-compare"[\s\S]*?<\/div><\/div>/)?.[0] ?? '';
  expect(panel.match(/<a class="site-nav-row"/g)).toHaveLength(Object.keys(comparisons).length);
  expect(panel).toContain('<small>vs. Lykeion</small>');
  expect(panel).toContain('How Lykeion differs from other research tools.');
});
