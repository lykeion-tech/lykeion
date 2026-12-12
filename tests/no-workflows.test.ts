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
  it('has no workflow text anywhere under apps/dashboard/src', () => {
    const hits = files('apps/dashboard/src').filter((f) => /workflow/i.test(read(f)));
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

  it('keeps the server side so historical Workflow studies still open', () => {
    expect(existsSync('server/internal/workflow')).toBe(true);
    expect(read('server/internal/handler/router.go')).toContain('/api/workflows');
    expect(existsSync('server/migrations/0039_study_workflow.up.sql')).toBe(true);
  });
});
