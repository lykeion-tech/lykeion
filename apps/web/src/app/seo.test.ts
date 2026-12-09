import { expect, it } from 'vitest';
import robots from './robots';
import sitemap from './sitemap';
import { GET as llms } from './llms.txt/route';
import { pageMetadata } from '../seo';
import { articles } from './docs/content';

it('keeps private routes out of every robots group, including the AI crawlers', () => {
  const { rules, sitemap: map } = robots();
  const groups = Array.isArray(rules) ? rules : [rules];
  const agents = groups.map(group => group.userAgent);
  for (const bot of ['*', 'GPTBot', 'ClaudeBot', 'PerplexityBot', 'Google-Extended']) expect(agents).toContain(bot);
  for (const group of groups) {
    expect(group.allow).toBe('/');
    expect(group.disallow).toEqual(expect.arrayContaining(['/app/', '/api/', '/auth/']));
  }
  expect(map).toBe('https://app.lykeion.tech/sitemap.xml');
});

it('lists the public routes and every docs article in the sitemap, and nothing private', () => {
  const urls = sitemap().map(entry => entry.url);
  expect(urls).toContain('https://app.lykeion.tech/');
  for (const { slug } of articles) expect(urls).toContain(`https://app.lykeion.tech/docs/${slug}/`);
  expect(urls.every(url => url.startsWith('https://app.lykeion.tech/') && url.endsWith('/'))).toBe(true);
  expect(urls.some(url => /\/app\/|\/api\//.test(url))).toBe(false);
});

it('serves llms.txt as plain text that names Lykeion, its licence and the repository', async () => {
  const response = llms();
  expect(response.headers.get('Content-Type')).toMatch(/^text\/plain/);
  const body = await response.text();
  expect(body).toMatch(/^# Lykeion\n\n> /);
  expect(body).toContain('https://github.com/lykeion-tech/lykeion');
  expect(body).toContain('AGPL');
});

it('builds canonical, Open Graph and Twitter metadata from one route path', () => {
  const meta = pageMetadata({ title: 'T', description: 'D', path: '/x/' });
  expect(meta.alternates?.canonical).toBe('/x/');
  expect(meta.openGraph?.url).toBe('/x/');
  expect(meta.twitter).toMatchObject({ card: 'summary_large_image', title: 'T', description: 'D' });
});
