import { expect, it } from 'vitest';
import { GET as robots } from './robots.txt/route';
import { robotsTxt, contentSignal } from '../robots';
import sitemap from './sitemap';
import { GET as llms } from './llms.txt/route';
import { pageMetadata } from '../seo';
import { articles } from './docs/content';
import { updatedAt } from './plugins/content';

// Reads robots.txt the way a crawler does: blank-line separated groups of "Field: value" lines.
function parseRobots(text: string) {
  const groups = text.trim().split(/\n\s*\n/).map(block => block.split('\n').map(line => {
    const at = line.indexOf(':');
    return [line.slice(0, at).trim().toLowerCase(), line.slice(at + 1).trim()] as const;
  }));
  return groups.map(lines => ({
    agents: lines.filter(([key]) => key === 'user-agent').map(([, value]) => value),
    allow: lines.filter(([key]) => key === 'allow').map(([, value]) => value),
    disallow: lines.filter(([key]) => key === 'disallow').map(([, value]) => value),
    signals: lines.filter(([key]) => key === 'content-signal').map(([, value]) => value),
    sitemaps: lines.filter(([key]) => key === 'sitemap').map(([, value]) => value),
  }));
}

it('keeps private routes out of every robots group, including the AI crawlers', () => {
  const groups = parseRobots(robotsTxt()).filter(group => group.agents.length);
  const agents = groups.flatMap(group => group.agents);
  for (const bot of ['*', 'GPTBot', 'ClaudeBot', 'PerplexityBot', 'Google-Extended']) expect(agents).toContain(bot);
  for (const group of groups) {
    expect(group.allow).toEqual(['/']);
    expect(group.disallow).toEqual(expect.arrayContaining(['/app/', '/api/', '/auth/', '/mcp/']));
  }
});

it('declares a Content-Signal for every group and the sitemap', () => {
  const groups = parseRobots(robotsTxt());
  expect(contentSignal).toBe('search=yes, ai-input=yes, ai-train=no');
  for (const group of groups.filter(group => group.agents.length)) expect(group.signals).toEqual([contentSignal]);
  expect(groups.flatMap(group => group.sitemaps)).toEqual(['https://app.lykeion.tech/sitemap.xml']);
});

it('serves robots.txt as plain text', async () => {
  const response = robots();
  expect(response.headers.get('Content-Type')).toMatch(/^text\/plain/);
  expect(await response.text()).toBe(robotsTxt());
});

it('lists the public routes and every docs article in the sitemap, and nothing private', () => {
  const urls = sitemap().map(entry => entry.url);
  expect(urls).toContain('https://app.lykeion.tech/');
  for (const { slug } of articles) expect(urls).toContain(`https://app.lykeion.tech/docs/${slug}/`);
  expect(urls.every(url => url.startsWith('https://app.lykeion.tech/') && url.endsWith('/'))).toBe(true);
  expect(urls.some(url => /\/app\/|\/api\//.test(url))).toBe(false);
});

it('puts the 4 plugin index pages and 217 plugin detail pages in the sitemap with the catalog date', () => {
  const entries = sitemap().filter(entry => new URL(entry.url).pathname.startsWith('/plugins/'));
  expect(entries).toHaveLength(221);
  expect(entries.every(entry => entry.lastModified === updatedAt)).toBe(true);
  expect(entries.map(entry => entry.url)).toContain('https://app.lykeion.tech/plugins/apps/notion/');
});

it('serves llms.txt as plain text that names Lykeion, its licence and the repository', async () => {
  const response = llms();
  expect(response.headers.get('Content-Type')).toMatch(/^text\/plain/);
  const body = await response.text();
  expect(body).toMatch(/^# Lykeion\n\n> /);
  expect(body).toContain('https://github.com/lykeion-tech/lykeion');
  expect(body).toContain('AGPL');
  expect(body).toContain('## Plugins');
  expect(body).toContain('(https://app.lykeion.tech/plugins/apps/)');
  expect(body).toContain('[Notion](https://app.lykeion.tech/plugins/apps/notion/)');
  // The server redirects /markdown/ to /markdown, so a link with the slash is reported as a redirect.
  expect(body).toContain('(https://app.lykeion.tech/docs/welcome/markdown)');
  expect(body).not.toContain('/markdown/');
});

it('builds canonical, Open Graph and Twitter metadata from one route path', () => {
  const meta = pageMetadata({ title: 'T', description: 'D', path: '/x/' });
  expect(meta.alternates?.canonical).toBe('/x/');
  expect(meta.openGraph?.url).toBe('/x/');
  expect(meta.twitter).toMatchObject({ card: 'summary_large_image', title: 'T', description: 'D' });
});
