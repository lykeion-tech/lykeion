import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import path from 'node:path';
import { describe, expect, it } from 'vitest';

function files(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const full = path.join(dir, name);
    return statSync(full).isDirectory() ? files(full) : [full];
  });
}
const read = (file: string) => readFileSync(file, 'utf8');

describe('Workflows are gone from the dashboard, the website and the README', () => {
  it('has no Workflows modules in the dashboard', () => {
    for (const removed of [
      'apps/dashboard/src/features/workflows',
      'apps/dashboard/src/api/workflows.ts',
      'apps/dashboard/src/lib/workflows.ts',
    ])
      expect(existsSync(removed), removed).toBe(false);
  });

  it('has no imports of the Workflows modules or a /workflows route in the dashboard', () => {
    const banned = [
      /from\s+['"][^'"]*\/(api|lib)\/workflows(\.ts)?['"]/,
      /import\(\s*['"][^'"]*\/(api|lib)\/workflows(\.ts)?['"]/,
      /from\s+['"][^'"]*\/features\/workflows\b/,
      /path:\s*['"]\/workflows\b/,
      /\bto=["']\/workflows\b/,
      /(push|replace)\(\s*['"]\/workflows\b/,
      /name:\s*['"]workflows?['"]/,
    ];
    const hits = files('apps/dashboard/src').filter((f) => {
      const text = read(f);
      return banned.some((re) => re.test(text));
    });
    expect(hits).toEqual([]);
  });

  it('has no Workflows docs article, preview image or link on the website', () => {
    expect(read('apps/web/src/app/docs/content.ts')).not.toMatch(
      /slug: 'workflows'|\/docs\/workflows\//,
    );
    expect(read('apps/web/src/app/dashboard-preview.tsx')).not.toMatch(/orkflow/);
    expect(existsSync('apps/web/public/demo-preview/demo-workflows.webp')).toBe(false);
    expect(read('README.md')).not.toMatch(/docs\/workflows|\[Workflows\]/);
  });

  it('sends the old docs URLs to the Studies guide', () => {
    const caddy = read('deploy/Caddyfile');
    for (const from of ['/docs/workflows', '/docs/workflows/'])
      expect(caddy).toContain('redir ' + from + ' /docs/studies/ permanent');
    for (const from of ['/docs/workflows/markdown', '/docs/workflows/markdown/'])
      expect(caddy).toContain('redir ' + from + ' /docs/studies/markdown/ permanent');
  });
});
