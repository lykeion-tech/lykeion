import { cpSync, existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { afterEach, describe, expect, it } from 'vitest';
import { buildOutputs, readSources, svgProblems, sync } from '../scripts/sync-plugins-catalog.mjs';

const exported = {
  teams: ['grounding-team', 'hypotheses-team', 'validation-team'].map((slug) => ({
    slug,
    name: slug,
    description: 'd',
    domain: '',
    stage: 'grounding',
    members: [],
    criteria: [],
  })),
  skills: ['citation-management', 'database-lookup', 'exploratory-data-analysis'].map((slug) => ({
    slug,
    domain: 'd',
    description: 'd',
    licence: 'MIT',
    sections: [],
  })),
  connectors: ['pubmed', 'uniprot', 'alphafold'].map((slug) => ({
    slug,
    domain: 'd',
    purpose: 'p',
    access: 'Open',
    host: 'h',
    terms: 't',
  })),
  notice: 'K-Dense notice',
};

const roots: string[] = [];
afterEach(() => {
  for (const root of roots.splice(0)) rmSync(root, { recursive: true, force: true });
});

function copyRoot() {
  const root = mkdtempSync(path.join(tmpdir(), 'plugins-'));
  roots.push(root);
  cpSync('packages/plugins', path.join(root, 'packages/plugins'), { recursive: true });
  cpSync('apps/web/public/plugins', path.join(root, 'apps/web/public/plugins'), {
    recursive: true,
  });
  return root;
}

describe('sync-plugins-catalog', () => {
  it('builds typed generated files in catalog order plus the Go embed and dashboard icons', () => {
    const sources = readSources('.');
    const icons = { notion: '<svg/>' };
    const out = buildOutputs(sources, exported, icons);
    expect(Object.keys(out).sort()).toEqual([
      'apps/dashboard/public/plugins/icons/notion.svg',
      'packages/plugins/generated/apps.ts',
      'packages/plugins/generated/catalog.ts',
      'packages/plugins/generated/connectors.ts',
      'packages/plugins/generated/skills.ts',
      'packages/plugins/generated/teams.ts',
      'server/internal/plugins/apps.gen.json',
    ]);
    expect(out['packages/plugins/generated/apps.ts']).toContain(
      "import type { App } from '../types';",
    );
    expect(
      JSON.parse(out['server/internal/plugins/apps.gen.json']).apps.map(
        (a: { slug: string }) => a.slug,
      ),
    ).toEqual(sources.catalog.order);
    expect(out['packages/plugins/generated/catalog.ts']).toContain('"updatedAt": "2026-12-12"');
  });

  it('--check lists exactly the files that drifted', () => {
    const root = copyRoot();
    const first = sync(root, { exported });
    expect(first.errors).toEqual([]);
    expect(first.stale.length).toBeGreaterThan(0);
    expect(sync(root, { check: true, exported }).stale).toEqual([]);
    writeFileSync(path.join(root, 'packages/plugins/generated/teams.ts'), 'tampered\n');
    expect(sync(root, { check: true, exported }).stale).toEqual([
      'packages/plugins/generated/teams.ts',
    ]);
    const apps = path.join(root, 'packages/plugins/apps/notion.json');
    writeFileSync(apps, readFileSync(apps, 'utf8').replace('Notion', 'Notion Inc'));
    expect(sync(root, { check: true, exported }).stale).toContain(
      'packages/plugins/generated/apps.ts',
    );
  });

  it('flags an orphaned dashboard icon in --check and removes it on sync', () => {
    const root = copyRoot();
    expect(sync(root, { exported }).errors).toEqual([]);
    const orphan = path.join(root, 'apps/dashboard/public/plugins/icons/figma.svg');
    writeFileSync(orphan, '<svg/>');
    expect(sync(root, { check: true, exported }).stale).toEqual([
      'apps/dashboard/public/plugins/icons/figma.svg',
    ]);
    expect(existsSync(orphan)).toBe(true);
    expect(sync(root, { exported }).stale).toEqual([
      'apps/dashboard/public/plugins/icons/figma.svg',
    ]);
    expect(existsSync(orphan)).toBe(false);
    expect(sync(root, { check: true, exported }).stale).toEqual([]);
  });

  it('accepts every shipped icon, including namespaced and local references', () => {
    const root = copyRoot();
    expect(sync(root, { exported }).errors).toEqual([]);
    expect(
      svgProblems(
        '<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><use href="#a"/><use xlink:href="#a"/><path d="M0 0"/></svg>',
      ),
    ).toEqual([]);
  });

  it.each([
    [
      'a script element',
      '<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>',
      'contains <script>',
    ],
    [
      'an event handler',
      '<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>',
      'contains an on* event handler',
    ],
    [
      'a javascript: URI',
      '<svg xmlns="http://www.w3.org/2000/svg"><a href="javascript:alert(1)"/></svg>',
      'contains a javascript: URI',
    ],
    [
      'an https href',
      '<svg xmlns="http://www.w3.org/2000/svg"><image href="https://evil.example/x.png"/></svg>',
      'contains an external href',
    ],
    [
      'an xlink:href to http',
      '<svg xmlns="http://www.w3.org/2000/svg"><use xlink:href="http://evil.example/x.svg#a"/></svg>',
      'contains an external href',
    ],
    [
      'a protocol-relative href',
      "<svg xmlns='http://www.w3.org/2000/svg'><use href='//evil.example/x.svg#a'/></svg>",
      'contains an external href',
    ],
  ])('flags %s in an icon', (_name, svg, why) => {
    expect(svgProblems(svg)).toContain(why);
  });

  it('refuses to sync when an icon is unsafe', () => {
    const root = copyRoot();
    const icon = path.join(root, 'apps/web/public/plugins/icons/notion.svg');
    writeFileSync(icon, readFileSync(icon, 'utf8').replace('<svg', '<svg onload="x()"'));
    const result = sync(root, { exported });
    expect(result.errors).toEqual([
      'apps/web/public/plugins/icons/notion.svg: contains an on* event handler',
    ]);
    expect(result.stale).toEqual([]);
  });

  it('reports manifest problems instead of writing', () => {
    const root = copyRoot();
    const file = path.join(root, 'packages/plugins/apps/notion.json');
    writeFileSync(file, readFileSync(file, 'utf8').replace('"slug": "notion"', '"slug": "wrong"'));
    const result = sync(root, { exported });
    expect(result.errors.join('\n')).toMatch(/notion.json: slug must equal the file name/);
    expect(result.stale).toEqual([]);
  });
});
