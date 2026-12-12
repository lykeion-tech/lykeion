import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { validateApp, validateCatalog } from '../scripts/plugins-manifest.mjs';

const load = (slug: string) => JSON.parse(readFileSync('packages/plugins/apps/' + slug + '.json', 'utf8'));
const clone = <T,>(v: T): T => JSON.parse(JSON.stringify(v));

describe('validateApp', () => {
  it('accepts every kind of manifest in the catalog', () => {
    for (const slug of ['notion', 'huggingface', 'obsidian', 'overleaf', 'slack', 'benchling']) {
      expect(validateApp(load(slug), slug)).toEqual([]);
    }
  });

  const cases: [string, (a: any) => void, RegExp][] = [
    ['a slug that differs from the file name', (a) => (a.slug = 'other'), /slug must equal the file name/],
    ['an unknown key', (a) => (a.extra = 1), /unknown key "extra"/],
    ['a tagline over 60 characters', (a) => (a.tagline = 'x'.repeat(61)), /tagline must be 1-60/],
    ['a description with a link', (a) => (a.description += ' See https://example.com for more detail on this.'), /must not contain links/],
    ['two example prompts', (a) => a.examplePrompts.pop(), /examplePrompts must have 3-3 items/],
    ['a capability over 90 characters', (a) => (a.capabilities[0] = 'x'.repeat(91)), /capabilities\[0\] must be 1-90/],
    ['an http policy link', (a) => (a.policyLinks.privacy = 'http://example.com/p'), /policyLinks.privacy must be https/],
    ['an IP address host', (a) => (a.connection.url = 'https://10.0.0.1/mcp'), /connection.url must use a public DNS name/],
    ['a wrong icon path', (a) => (a.icon = '/x.svg'), /icon must be/],
    ['an unknown category', (a) => (a.category = 'misc'), /category must be one of/],
    ['an inherited property as category', (a) => (a.category = 'toString'), /category must be one of/],
    ['an unknown connection kind', (a) => (a.connection.kind = 'magic'), /connection.kind must be one of/],
  ];
  it.each(cases)('rejects %s', (_name, mutate, message) => {
    const app = clone(load('notion'));
    mutate(app);
    expect(validateApp(app, 'notion').join('\n')).toMatch(message);
  });

  it('requires a tenant label exactly when the url has {tenant}', () => {
    const app = clone(load('benchling'));
    delete app.connection.tenant;
    expect(validateApp(app, 'benchling').join('\n')).toMatch(/tenant is required/);
    const notion = clone(load('notion'));
    notion.connection.tenant = { label: 'x', hint: 'y' };
    expect(validateApp(notion, 'notion').join('\n')).toMatch(/only allowed when url contains/);
  });

  it('allows {tenant} only in the leftmost host label', () => {
    const app = clone(load('benchling'));
    app.connection.url = 'https://mcp.{tenant}.benchling.com/mcp';
    expect(validateApp(app, 'benchling').join('\n')).toMatch(/leftmost label/);
  });

  it.each([
    ['key', 'huggingface'],
    ['cli-guided', 'overleaf'],
  ])('rejects {tenant} in the url of a %s app', (kind, slug) => {
    const app = clone(load(slug));
    expect(app.connection.kind).toBe(kind);
    app.connection.url = 'https://{tenant}.example.com/mcp';
    expect(validateApp(app, slug).join('\n')).toMatch(/connection.url must not contain \{tenant\}/);
  });

  it('rejects {tenant} in policy links and creator url', () => {
    const app = clone(load('benchling'));
    app.policyLinks.docs = 'https://{tenant}.benchling.com/docs';
    app.creator.url = 'https://{tenant}.benchling.com';
    const errors = validateApp(app, 'benchling').join('\n');
    expect(errors).toMatch(/policyLinks.docs must not contain \{tenant\}/);
    expect(errors).toMatch(/creator.url must not contain \{tenant\}/);
  });

  it('refuses secrets in fixed env, overlapping env, and unpinned commands', () => {
    const app = clone(load('obsidian'));
    app.connection.env.OBSIDIAN_API_KEY = 'abc';
    app.connection.args = ['-y', 'obsidian-mcp-server@latest'];
    const errors = validateApp(app, 'obsidian').join('\n');
    expect(errors).toMatch(/looks like a secret/);
    expect(errors).toMatch(/must pin a version/);
    expect(errors).toMatch(/overlaps the fixed env/);
  });

  it('refuses header names that are not HTTP tokens', () => {
    const app = clone(load('huggingface'));
    app.connection.fields[0].header = 'Bad Header';
    expect(validateApp(app, 'huggingface').join('\n')).toMatch(/not an HTTP header name/);
  });
});

describe('app.schema.json', () => {
  it('requires exactly the keys a manifest has', () => {
    const schema = JSON.parse(readFileSync('packages/plugins/schema/app.schema.json', 'utf8'));
    expect([...schema.required].sort()).toEqual(Object.keys(load('notion')).sort());
    expect(Object.keys(schema.properties.connection.properties.kind.enum).length).toBe(5);
  });
});

describe('validateCatalog', () => {
  const known = { teams: ['a', 'b', 'c'], skills: ['a', 'b', 'c'], connectors: ['a', 'b', 'c'], apps: ['x', 'y', 'z'] };
  const good = { schemaVersion: 1, updatedAt: '2026-12-12', order: ['x', 'y', 'z'], featured: { teams: ['a', 'b', 'c'], skills: ['a', 'b', 'c'], connectors: ['a', 'b', 'c'], apps: ['x', 'y', 'z'] } };
  it('accepts a complete catalog', () => expect(validateCatalog(good, ['x', 'y', 'z'], known)).toEqual([]));
  it('requires every app exactly once in order', () => {
    expect(validateCatalog({ ...good, order: ['x', 'y'] }, ['x', 'y', 'z'], known).join()).toMatch(/"z" exactly once/);
    expect(validateCatalog({ ...good, order: ['x', 'y', 'z', 'z'] }, ['x', 'y', 'z'], known).join()).toMatch(/"z" exactly once/);
  });
  it('rejects featured slugs that do not exist', () => {
    const bad = { ...good, featured: { ...good.featured, skills: ['a', 'b', 'nope'] } };
    expect(validateCatalog(bad, ['x', 'y', 'z'], known).join()).toMatch(/unknown slug "nope"/);
  });
});
