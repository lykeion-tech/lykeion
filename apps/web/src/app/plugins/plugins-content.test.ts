import { describe, expect, it } from 'vitest';
import { categories, count, featured, filterListings, listings, seo, tabs } from './content';

describe('catalog adapter', () => {
  it('has four tabs with 4, 125, 72 and 15 entries, 216 detail pages in all', () => {
    expect(tabs.map((t) => [t.label, count(t.id)])).toEqual([['Teams', 4], ['Skills', 125], ['Connectors', 72], ['Apps', 15]]);
    expect(tabs.reduce((n, t) => n + count(t.id), 0)).toBe(216);
  });
  it('has three Featured entries on every tab, each a real listing', () => {
    for (const t of tabs) {
      expect(featured(t.id)).toHaveLength(3);
      for (const l of featured(t.id)) expect(listings(t.id)).toContain(l);
    }
  });
  it('names connectors and skills readably', () => {
    const names = Object.fromEntries(listings('connectors').map((l) => [l.slug, l.name]));
    expect(names.pubmed).toBe('PubMed');
    expect(names['ncbi-gene']).toBe('NCBI Gene');
    expect(listings('skills').find((l) => l.slug === 'citation-management')!.name).toBe('Citation management');
  });
});

describe('filtering', () => {
  const apps = listings('apps');
  it('filters by category and by name, tagline or creator', () => {
    expect(filterListings(apps, '', 'Storage').map((l) => l.slug)).toEqual(['google-drive', 'dropbox']);
    expect(filterListings(apps, 'zotero', '').map((l) => l.slug)).toEqual(['zotero']);
    expect(filterListings(apps, 'no-such-app', '')).toEqual([]);
    expect(categories('apps')).toEqual(['Writing & References', 'Lab & Data', 'Storage', 'Productivity', 'Code & Communication']);
  });
});

describe('SEO', () => {
  it('keeps every title within 60 characters and every description within 155, on all 220 pages', () => {
    const pages = [...tabs.map((t) => seo(null, t.id)), ...tabs.flatMap((t) => listings(t.id).map((l) => seo(l, t.id)))];
    expect(pages).toHaveLength(220);
    for (const p of pages) {
      expect(p.title.length).toBeGreaterThan(0);
      expect(p.title.length).toBeLessThanOrEqual(60);
      expect(p.description.length).toBeGreaterThan(0);
      expect(p.description.length).toBeLessThanOrEqual(155);
    }
  });
});
