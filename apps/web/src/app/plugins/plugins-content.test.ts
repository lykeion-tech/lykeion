import { describe, expect, it } from 'vitest';
import { apps } from '../../../../../packages/plugins/generated/apps';
import { categories, connectSteps, count, featured, filterListings, listings, seo, tabs } from './content';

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
    expect(names['ucsc-genome']).toBe('UCSC Genome');
    expect(names.string).toBe('STRING');
    expect(names['nasa-exoplanet-archive']).toBe('NASA Exoplanet Archive');
    expect(names.opencitations).toBe('OpenCitations');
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

describe('how to connect', () => {
  it('never refers to a page no earlier step opened', () => {
    expect(apps).toHaveLength(15);
    for (const app of apps) {
      const { steps } = connectSteps(app);
      expect(steps[0]).not.toBe('Open the same page.');
      for (const s of steps) expect(s).not.toMatch(/^Open (the same page|the page)\b/);
    }
  });
  it('opens the plugin page by name for key and local apps', () => {
    const open = (slug: string) => 'Open Settings → Connections → Plugins → ' + apps.find((a) => a.slug === slug)!.name;
    const steps = (slug: string) => connectSteps(apps.find((a) => a.slug === slug)!).steps;
    expect(steps('wandb')[0]).toBe(open('wandb') + '.');
    expect(steps('huggingface')[0]).toBe(open('huggingface') + '.');
    expect(steps('zotero')[1]).toBe(open('zotero') + ' and paste Zotero API key and Library ID.');
    expect(steps('mendeley')[1]).toBe(open('mendeley') + ' and paste Client ID, Client secret, and Refresh token.');
  });
});

describe('SEO copy', () => {
  it('pitches apps connected inside Lykeion, not Overleaf', () => {
    const d = seo(null, 'apps').description;
    expect(d).toContain('Dropbox');
    expect(d).not.toContain('Overleaf');
  });
  it('cuts over-long descriptions at a word boundary', () => {
    const cut = tabs.flatMap((t) => listings(t.id)).filter((l) => seo(l, l.tab).description.endsWith('…'));
    expect(cut.length).toBeGreaterThan(0);
    for (const l of cut) {
      const kept = seo(l, l.tab).description.slice(0, -1);
      expect(l.summary.startsWith(kept)).toBe(true);
      expect(l.summary.charAt(kept.length)).toMatch(/[\s,;:.\-–—]/);
    }
  });
});
