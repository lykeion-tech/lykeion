import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import { comparisons } from './compare/content';
import { guides } from './guides/content';
import { count, listings } from './plugins/content';
import { pluginNav } from './plugins/nav';
import SiteHeader from './site-header';
import { formatStars } from './star-count';

const nav = () => renderToStaticMarkup(<SiteHeader />).match(/<nav[\s\S]*<\/nav>/)?.[0] ?? '';
const hrefs = (html: string) => [...html.matchAll(/href="([^"]+)"/g)].map(match => match[1].replace(/\/?$/, '/'));

it('links the Guides, Compare, Plugins and Pricing tabs', () => {
  const html = nav();
  expect(hrefs(html)).toEqual([
    ...Object.keys(guides).map(slug => `/guides/${slug}/`), '/guides/',
    ...Object.keys(comparisons).map(slug => `/compare/${slug}/`), '/compare/',
    ...pluginNav.map(row => row.href), '/plugins/',
    '/#pricing/',
  ]);
  expect(html.match(/<button/g)).toHaveLength(3);
  expect(html).not.toContain('site-nav-static');
});

it('opens the Plugins panel onto Teams, Skills, Connectors and Apps with their counts', () => {
  const panel = nav().match(/<div class="site-nav-panel" id="site-nav-plugins"[\s\S]*?<\/div><\/div>/)?.[0] ?? '';
  const rows = panel.match(/<a class="site-nav-row"[\s\S]*?<\/a>/g) ?? [];
  expect(rows).toHaveLength(4);
  pluginNav.forEach((row, i) => {
    expect(rows[i]).toMatch(new RegExp('href="' + row.href.replace(/\/$/, '') + '/?"'));
    expect(rows[i]).toContain('<strong>' + row.name + '</strong><small>' + row.small + '</small>');
  });
  expect(panel).toContain('Everything your agents can use.');
  expect(panel).toMatch(/<a href="\/plugins\/?">All plugins/);
});

it('keeps the header counts equal to the catalog', () => {
  expect(pluginNav.map(row => row.small)).toEqual([
    'Ready-made stage Teams',
    count('skills') + ' scientific methods',
    count('connectors') + ' scientific databases',
    count('apps') + ' research apps',
  ]);
  expect(listings('teams')).toHaveLength(4);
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

const starLink = (html: string) => html.match(/<a class="nav-star"[\s\S]*?<\/a>/)?.[0] ?? '';

it('links the GitHub icon to the repository, without a count until one is known', () => {
  const star = starLink(renderToStaticMarkup(<SiteHeader />));
  expect(star).toContain('href="https://github.com/lykeion-tech/lykeion"');
  expect(star).toContain('aria-label="Star Lykeion on GitHub"');
  expect(star).toMatch(/<svg[^>]*aria-hidden="true"/);
  expect(star).not.toContain('<span');
  expect(star.replace(/<[^>]*>/g, '')).toBe('');
});

it('shows the build-time star count beside the GitHub icon', () => {
  const star = starLink(renderToStaticMarkup(<SiteHeader starCount={1234}/>));
  expect(star).toContain('aria-label="Star Lykeion on GitHub, 1,234 stars"');
  expect(star).toMatch(/<\/svg><span aria-hidden="true">1.2k<\/span><\/a>$/);
  expect(star).not.toMatch(/★|Star<|·/);
});

it('abbreviates large star counts without rolling over to 1000k', () => {
  expect([7, 999, 1000, 1234, 9949, 9950, 9999, 12345, 999_499, 999_500, 999_949, 999_950, 1_000_000, 1_234_567, 1_250_000, 9_999_999, 12_345_678].map(formatStars))
    .toEqual(['7', '999', '1k', '1.2k', '9.9k', '10k', '10k', '12k', '999k', '1M', '1M', '1M', '1M', '1.2M', '1.3M', '10M', '12M']);
});
