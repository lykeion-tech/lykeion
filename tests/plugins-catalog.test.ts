import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { validateApp, validateCatalog } from '../scripts/plugins-manifest.mjs';

const dir = 'packages/plugins/apps/';
const files = readdirSync(dir).filter((f) => f.endsWith('.json'));
const apps = files.map((f) => [f.slice(0, -5), JSON.parse(readFileSync(dir + f, 'utf8'))] as const);
const catalog = JSON.parse(readFileSync('packages/plugins/catalog.json', 'utf8'));

describe('the plugin catalog sources', () => {
  it('has 15 valid manifests', () => {
    expect(apps).toHaveLength(15);
    for (const [slug, app] of apps) expect(validateApp(app, slug), slug).toEqual([]);
  });
  it('has the connection kinds the design lists', () => {
    const kinds: Record<string, number> = {};
    for (const [, app] of apps) kinds[app.connection.kind] = (kinds[app.connection.kind] ?? 0) + 1;
    expect(kinds).toEqual({ oauth: 6, key: 2, local: 3, 'cli-guided': 2, native: 2 });
  });
  it('keeps Slack and GitHub native and Overleaf and Dropbox as the CLI-guided apps', () => {
    const kind = (slug: string) => apps.find(([s]) => s === slug)![1].connection.kind;
    expect(kind('slack')).toBe('native');
    expect(kind('github')).toBe('native');
    expect(kind('overleaf')).toBe('cli-guided');
    expect(kind('dropbox')).toBe('cli-guided');
  });
  it('orders every app once and lists 13 dashboard apps', () => {
    const slugs = apps.map(([s]) => s);
    const known = {
      teams: ['grounding-team', 'hypotheses-team', 'validation-team'],
      skills: ['citation-management', 'database-lookup', 'exploratory-data-analysis'],
      connectors: ['pubmed', 'uniprot', 'alphafold'],
      apps: slugs,
    };
    expect(validateCatalog(catalog, slugs, known)).toEqual([]);
    expect(
      catalog.order.filter(
        (s: string) => apps.find(([a]) => a === s)![1].connection.kind !== 'native',
      ),
    ).toHaveLength(13);
  });
  it('has a safe icon file for every app', () => {
    for (const [slug] of apps) {
      const file = 'apps/web/public/plugins/icons/' + slug + '.svg';
      expect(existsSync(file), file).toBe(true);
      const svg = readFileSync(file, 'utf8');
      expect(/^\s*(<\?xml[^>]*\?>\s*)?<svg/.test(svg), file).toBe(true);
      expect(svg.length, file).toBeLessThan(20000);
      expect(/<script|onload=|javascript:/i.test(svg), file).toBe(false);
    }
  });
});
