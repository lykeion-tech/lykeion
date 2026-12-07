import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import { providers } from '../../../../packages/providers';
import Home from './page';

it('keeps compatibility icons bounded before styles load', () => {
  const html = renderToStaticMarkup(<Home />);
  const row = html.match(/<div class="works-with"[\s\S]*?<\/div>/)?.[0] ?? '';
  const label = html.match(/<div class="works-with" aria-label="([^"]*)"/)?.[1];
  expect(label).toBe(`Works with ${providers.map((p) => p.name).join(', ')}`);
  expect(row.match(/<span class="works-with-provider"/g)).toHaveLength(providers.length);
  const icons = row.match(/<(?:svg|img)\b[^>]*>/g) ?? [];
  expect(icons).toHaveLength(providers.length);
  for (const icon of icons) {
    expect(icon).toContain('width="18"');
    expect(icon).toContain('height="18"');
  }
});
