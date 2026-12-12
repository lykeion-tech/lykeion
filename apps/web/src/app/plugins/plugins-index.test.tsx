import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { IndexBody } from './plugins-index';
import { appHref, categories, count, featured, listings, tabs, updatedAt, type Tab } from './content';
import { apps } from '../../../../../packages/plugins/generated/apps';

const counts = Object.fromEntries(tabs.map((t) => [t.id, count(t.id)])) as Record<Tab, number>;
const index = (tab: Tab, extra: { initialQ?: string; initialCategory?: string } = {}) => renderToStaticMarkup(
  <IndexBody tab={tab} items={listings(tab)} featured={featured(tab)} categories={categories(tab)} counts={counts} updatedAt={updatedAt} {...extra}/>,
);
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
