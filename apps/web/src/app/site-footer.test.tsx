import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import SiteFooter from './site-footer';

it('lists All plugins, Skills, Connectors and Apps in a Plugins column after Compare', () => {
  const html = renderToStaticMarkup(<SiteFooter />);
  const headings = [...html.matchAll(/<h2>([^<]+)<\/h2>/g)].map(match => match[1]);
  expect(headings.slice(0, 4)).toEqual(['Guides', 'Compare', 'Plugins', 'Community']);
  const column = html.match(/<div><h2>Plugins<\/h2>[\s\S]*?<\/div>/)?.[0] ?? '';
  expect([...column.matchAll(/<a href="([^"]+)">([^<]+)<\/a>/g)].map(match => [match[1].replace(/\/?$/, '/'), match[2]])).toEqual([
    ['/plugins/', 'All plugins'],
    ['/plugins/skills/', 'Skills'],
    ['/plugins/connectors/', 'Connectors'],
    ['/plugins/apps/', 'Apps'],
  ]);
});
