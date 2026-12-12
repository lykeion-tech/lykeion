import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { IndexBody } from './plugins-index';
import IndexPage from './index-page';
import { detailGraph, indexGraph } from './structured-data';
import { appHref, categories, count, featured, listings, skillsAttribution, tabs, updatedAt, type Tab } from './content';
import { apps } from '../../../../../packages/plugins/generated/apps';

const counts = Object.fromEntries(tabs.map((t) => [t.id, count(t.id)])) as Record<Tab, number>;
const index = (tab: Tab, extra: { initialQ?: string; initialCategory?: string } = {}) => renderToStaticMarkup(
  <IndexBody tab={tab} items={listings(tab)} featured={featured(tab)} categories={categories(tab)} counts={counts} updatedAt={updatedAt} {...extra}/>,
);
const plain = (html: string) => html.replace(/<!-- -->/g, '');
const rows = (html: string) => [...html.matchAll(/<li class="plugin-row">[\s\S]*?<strong>([^<]+)<\/strong>/g)].map((m) => m[1]);
const texts = (html: string) => [...html.matchAll(/>([^<>]+)</g)].map((m) => m[1].trim()).filter(Boolean);

describe('index pages', () => {
  it('shows three Featured cards on every tab', () => {
    for (const t of tabs) expect(index(t.id).match(/<section class="plugins-featured"[\s\S]*?<\/section>/)![0].match(/<li>/g)).toHaveLength(3);
  });
  it('puts each count in the switcher, marks the current tab and names the search by count', () => {
    const html = index('apps');
    expect(html).toMatch(/aria-current="page"[^>]*>Apps <span>15<\/span>/);
    expect(html).toContain('Search 15 research apps…');
  });
  it('shows the empty state, with no Featured block, while a search is active', () => {
    const html = index('apps', { initialQ: 'zzz' });
    expect(html).toContain('No research apps match “zzz”.');
    expect(html).not.toContain('plugins-featured');
  });
});

describe('index pages carry no connection status (D1, D2, D3)', () => {
  it('renders the category pills directly after the heading row, with no paragraph in between', () => {
    for (const t of tabs) expect(index(t.id)).toMatch(/<\/h1><nav class="plugins-tabs"[^>]*>[\s\S]*?<\/nav><\/div><div class="plugins-pills"/);
  });
  it('has no badge, tier, status chip or legend element, and none of the banned labels', () => {
    const banned = ['Built in', 'Local', 'Community', 'Via your CLI', 'Verified', 'Sign in', 'API key', 'No sign-in', 'Enterprise'];
    for (const t of tabs) {
      const html = index(t.id);
      expect(html).not.toMatch(/class="[^"]*(badge|tier|chip-status|legend)/);
      for (const text of texts(html)) expect(banned).not.toContain(text);
    }
  });
  it('gives every app an Add link to the deep link of its detail page CTA', () => {
    const adds = [...index('apps').matchAll(/<a class="plugin-add" href="([^"]+)">Add<\/a>/g)].map((m) => m[1]);
    const expected = new Map(apps.map((a) => [a.slug, appHref(a)]));
    expect(expected.get('slack')).toBe('/app/#/settings/communication');
    expect(expected.get('github')).toBe('/app/#/settings/code');
    expect(expected.get('notion')).toBe('/app/#/settings/connections/plugins/notion');
    for (const href of expected.values()) expect(adds).toContain(href);
  });
});

describe('index filters, grouping and structured data', () => {
  it('filters to one category as a flat list, hides Featured and counts what is shown', () => {
    const html = plain(index('apps', { initialCategory: 'Storage' }));
    expect(html).not.toContain('plugins-featured');
    expect(html).toContain('plugins-flat');
    expect(rows(html).sort()).toEqual(['Dropbox', 'Google Drive']);
    expect(html).toContain('Showing 2 of 15');
    expect(html).toMatch(/aria-pressed="true"[^>]*>Storage</);
  });
  it('finds a known entry by search', () => {
    const html = plain(index('apps', { initialQ: 'zotero' }));
    expect(rows(html)).toEqual(['Zotero']);
    expect(html).toContain('Showing 1 of 15');
  });
  it('announces the result count politely', () => {
    expect(index('apps')).toMatch(/<span class="plugins-count" aria-live="polite">/);
  });
  it('links "See all N" only for groups with more than six rows, to ?category=', () => {
    const items = listings('connectors');
    const big = categories('connectors').map((c) => [c, items.filter((i) => i.category === c).length] as const).filter(([, n]) => n > 6);
    const links = [...plain(index('connectors')).matchAll(/<a href="([^"]+)">See all (\d+) /g)].map((m) => [m[1], Number(m[2])]);
    expect(big.length).toBeGreaterThan(0);
    expect(links).toEqual(big.map(([c, n]) => ['?category=' + encodeURIComponent(c), n]));
    expect(index('apps')).not.toContain('See all');
  });
  it('shows the K-Dense licence attribution on the Skills page only', () => {
    expect(skillsAttribution).toContain('K-Dense');
    const skills = renderToStaticMarkup(<IndexPage tab="skills"/>);
    expect(skills).toMatch(/<p class="plugins-notice">Lykeion bundles skills from K-Dense-AI/);
    expect(skills).toContain('MIT License');
    expect(renderToStaticMarkup(<IndexPage tab="apps"/>)).not.toContain('plugins-notice');
  });
  it('lists every entry in the ItemList of each index graph', () => {
    for (const { id } of tabs) {
      const list = indexGraph(id)['@graph'][1] as { numberOfItems: number; itemListElement: unknown[] };
      expect(list.numberOfItems).toBe(count(id));
      expect(list.itemListElement).toHaveLength(count(id));
    }
  });
  it('does not repeat Plugins as Teams in a team detail breadcrumb', () => {
    const team = listings('teams')[0];
    const crumbs = detailGraph(team)['@graph'][1] as { itemListElement: { name: string; item: string }[] };
    expect(crumbs.itemListElement.map((c) => c.name)).toEqual(['Lykeion', 'Plugins', team.name]);
    const skill = listings('skills')[0];
    expect((detailGraph(skill)['@graph'][1] as typeof crumbs).itemListElement.map((c) => c.name)).toEqual(['Lykeion', 'Plugins', 'Skills', skill.name]);
  });
});
