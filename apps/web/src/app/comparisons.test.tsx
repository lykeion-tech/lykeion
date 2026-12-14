import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import SiteFooter from './site-footer';
import ComparisonPage from './compare/[slug]/page';
import CompareIndex from './compare/page';
import Home from './page';
import sitemap from './sitemap';
import { GET as llms } from './llms.txt/route';
import { compareIndex, comparisons, type ComparisonSlug } from './compare/content';
import { comparisonGraph, compareIndexGraph } from './compare/structured-data';
import { generateMetadata } from './compare/[slug]/page';
import { metadata as compareIndexMetadata } from './compare/page';
import { jsonLdText } from './json-ld';
import { articles } from './docs/content';

const slugs = Object.keys(comparisons) as ComparisonSlug[];
const isoDate = /^\d{4}-\d{2}-\d{2}$/;

// Every JSON-LD block in a page's HTML, parsed.
function jsonLd(html: string) {
  return [...html.matchAll(/<script type="application\/ld\+json">(.*?)<\/script>/g)].map(([, json]) => JSON.parse(json));
}
const types = (data: { '@graph': { '@type': string | string[] }[] }) => data['@graph'].flatMap(node => node['@type']);
const page = async (slug: string) => renderToStaticMarkup(await ComparisonPage({ params: Promise.resolve({ slug }) }));

it('links to each competitor comparison and the index from the footer', () => {
  const html = renderToStaticMarkup(<SiteFooter />);
  for (const slug of ['claude-science', 'google-co-scientist', 'openscience', 'k-dense-byok', 'elicit', 'multica', 'uncountable', 'sapio-sciences']) {
    expect(html).toMatch(new RegExp(`href="/compare/${slug}/?"`));
  }
  expect(html).toMatch(/href="\/compare\/?"/);
});

it('links to the About page from the footer', () => {
  expect(renderToStaticMarkup(<SiteFooter />)).toMatch(/href="\/about\/?"/);
});

describe('comparison content', () => {
  it('dates every page and every external source', () => {
    for (const slug of slugs) {
      const item = comparisons[slug];
      expect(item.published, slug).toMatch(isoDate);
      expect(item.modified, slug).toMatch(isoDate);
      expect(item.modified >= item.published, slug).toBe(true);
      expect(item.sources.length, slug).toBeGreaterThanOrEqual(2);
      for (const source of item.sources) {
        expect(source.url, slug).toMatch(/^https:\/\//);
        expect(source.checked, slug).toMatch(isoDate);
        expect(source.supports.length, slug).toBeGreaterThan(10);
      }
    }
  });

  it('has the table rows each refresh asked for', () => {
    const rows = (slug: ComparisonSlug) => comparisons[slug].rows.map(([aspect]) => aspect);
    expect(rows('claude-science')).toEqual(expect.arrayContaining(['Licence', 'Hosting', 'Price', 'Platforms', 'Maturity']));
    expect(rows('google-co-scientist')).toEqual(expect.arrayContaining(['Licence', 'Hosting', 'Access', 'Price', 'Maturity']));
    expect(rows('openscience')).toEqual(expect.arrayContaining(['Licence', 'Hosting']));
    expect(rows('k-dense-byok')).toEqual(expect.arrayContaining(['Licence', 'Hosting', 'Collaboration', 'Review and provenance', 'Compute']));
    expect(rows('elicit')).toEqual(expect.arrayContaining(['Licence', 'Hosting', 'Price']));
    expect(rows('multica')).toEqual(expect.arrayContaining(['Licence', 'Hosting']));
    expect(rows('uncountable')).toEqual(expect.arrayContaining(['Licence', 'Hosting', 'Price', 'Compliance']));
    expect(rows('sapio-sciences')).toEqual(expect.arrayContaining(['Licence', 'Hosting', 'Price']));
  });

  it('sources the lab software comparisons from the makers’ own sites, checked on the day the pages were written', () => {
    const makerHost = { uncountable: 'www.uncountable.com', 'sapio-sciences': 'www.sapiosciences.com' } as const;
    for (const slug of Object.keys(makerHost) as (keyof typeof makerHost)[]) {
      const item = comparisons[slug];
      expect(item.source, slug).toContain(makerHost[slug]);
      const makerSources = item.sources.filter(source => new URL(source.url).host === makerHost[slug]);
      expect(makerSources.length, slug).toBeGreaterThanOrEqual(3);
      for (const source of item.sources) expect(source.checked, slug).toBe('2026-12-14');
      expect(item.modified, slug).toBe('2026-12-14');
    }
  });

  it('states Lykeion’s licence and self-hosting up top on every page', () => {
    for (const slug of slugs) {
      const item = comparisons[slug];
      expect(item.lede, slug).toMatch(/AGPL-3\.0/);
      expect(item.rows.find(([aspect]) => aspect === 'Licence')?.[2], slug).toMatch(/AGPL/);
    }
    expect(comparisons.openscience.lede).toMatch(/Apache License 2\.0/);
    expect(comparisons['k-dense-byok'].lede).toMatch(/MIT/);
  });
});

describe.each(slugs)('the %s comparison page', slug => {
  it('shows the FAQ, the dates and the sources, and its JSON-LD parses', async () => {
    const item = comparisons[slug];
    const html = await page(slug);
    expect(html).toContain('<h1>');
    expect(html).toContain(`dateTime="${item.modified}"`);
    expect(html).toContain('Frequently asked questions');
    for (const [question] of item.faq) expect(html).toContain(renderToStaticMarkup(<>{question}</>));
    for (const source of item.sources) expect(html).toContain(`href="${source.url}"`);
    expect(html).toMatch(/checked <time dateTime="\d{4}-\d{2}-\d{2}">/);

    const [data] = jsonLd(html);
    expect(types(data)).toEqual(expect.arrayContaining(['Article', 'BreadcrumbList', 'FAQPage']));
    const article = data['@graph'].find((n: { '@type': string }) => n['@type'] === 'Article');
    expect(article).toMatchObject({ dateModified: item.modified, datePublished: item.published, url: `https://app.lykeion.tech/compare/${slug}/` });
    const faq = data['@graph'].find((n: { '@type': string }) => n['@type'] === 'FAQPage');
    expect(faq.mainEntity.map((q: { name: string }) => q.name)).toEqual(item.faq.map(([question]) => question));
    expect(faq.mainEntity.every((q: { acceptedAnswer: { text: string } }) => q.acceptedAnswer.text.length > 20)).toBe(true);
  });
});

type Crumb = { '@type': string; position: number; name: string; item: string };
type Breadcrumbs = { '@type': string; name: string; itemListElement: Crumb[] };
const breadcrumbList = (data: { '@graph': { '@type': string | string[] }[] }) =>
  data['@graph'].find(node => node['@type'] === 'BreadcrumbList') as unknown as Breadcrumbs;

// Google's rich results need a name and an absolute item URL on every ListItem; the list's own name is what
// URL Inspection shows instead of "Unnamed item".
function expectNamedBreadcrumbs(list: Breadcrumbs, trail: [string, string][]) {
  expect(list.name).toBe(trail.map(([name]) => name).join(' > '));
  expect(list.itemListElement).toHaveLength(trail.length);
  list.itemListElement.forEach((crumb, i) => {
    expect(crumb['@type']).toBe('ListItem');
    expect(crumb.position).toBe(i + 1);
    expect(crumb.name.trim()).not.toBe('');
    expect(new URL(crumb.item).protocol).toBe('https:');
    expect([crumb.name, crumb.item]).toEqual([trail[i][0], `https://app.lykeion.tech${trail[i][1]}`]);
  });
}

describe('compare breadcrumbs', () => {
  it('names every item on the index page', () => {
    const [data] = jsonLd(renderToStaticMarkup(<CompareIndex />));
    expectNamedBreadcrumbs(breadcrumbList(data), [['Lykeion', '/'], ['Compare', '/compare/']]);
  });

  it.each(slugs)('names every item on the %s page', async slug => {
    const [data] = jsonLd(await page(slug));
    expectNamedBreadcrumbs(breadcrumbList(data), [['Lykeion', '/'], ['Compare', '/compare/'], [`${comparisons[slug].name} vs. Lykeion`, `/compare/${slug}/`]]);
  });
});

describe('compare SEO title and description', () => {
  const entries = [
    ['index', compareIndex] as const,
    ...slugs.map(slug => [slug, comparisons[slug]] as const),
  ];

  it.each(entries)('%s fits in a search result (title <= 60, description <= 155 characters)', (_, entry) => {
    expect([...entry.seoTitle].length).toBeLessThanOrEqual(60);
    expect([...entry.seoDescription].length).toBeLessThanOrEqual(155);
    expect(entry.seoTitle.trim()).not.toBe('');
    expect(entry.seoDescription.trim()).not.toBe('');
  });

  it('uses the SEO fields, not the H1, for <title>, description, Open Graph and Twitter', async () => {
    const check = (meta: { title?: unknown; description?: unknown; openGraph?: unknown; twitter?: unknown }, entry: { seoTitle: string; seoDescription: string }) => {
      expect(meta.title).toBe(entry.seoTitle);
      expect(meta.description).toBe(entry.seoDescription);
      expect(meta.openGraph).toMatchObject({ title: entry.seoTitle, description: entry.seoDescription });
      expect(meta.twitter).toMatchObject({ title: entry.seoTitle, description: entry.seoDescription });
    };
    check(compareIndexMetadata, compareIndex);
    for (const slug of slugs) {
      check(await generateMetadata({ params: Promise.resolve({ slug }) }), comparisons[slug]);
      expect(await page(slug)).toContain(`<h1>${renderToStaticMarkup(<>{comparisons[slug].title}</>)}</h1>`);
    }
  });
});

it('escapes "<" so structured data cannot close its script element', () => {
  const text = jsonLdText({ a: '</script><script>alert(1)</script>' });
  expect(text).not.toContain('<');
  expect(JSON.parse(text).a).toBe('</script><script>alert(1)</script>');
  for (const slug of slugs) expect(() => JSON.parse(jsonLdText(comparisonGraph(slug, comparisons[slug])))).not.toThrow();
});

it('builds the /compare/ index with a how-to-choose table, every comparison and valid JSON-LD', () => {
  const html = renderToStaticMarkup(<CompareIndex />);
  expect(html).toContain('How to choose.');
  for (const slug of slugs) expect(html).toMatch(new RegExp(`href="/compare/${slug}/?"`));
  expect(html).toContain(`dateTime="${compareIndex.modified}"`);
  const [data] = jsonLd(html);
  expect(types(data)).toEqual(expect.arrayContaining(['CollectionPage', 'BreadcrumbList']));
  expect(data['@graph'][0].mainEntity.itemListElement).toHaveLength(slugs.length);
  expect(JSON.parse(jsonLdText(compareIndexGraph()))['@graph'][0].dateModified).toBe(compareIndex.modified);
});

it('links the Uncountable and Sapio Sciences comparisons from a "Lab software alternatives" section on the /compare/ index', () => {
  const html = renderToStaticMarkup(<CompareIndex />);
  const section = html.slice(html.indexOf('Lab software alternatives.'));
  expect(section).toContain('Lab software alternatives.');
  const links = [...section.slice(0, section.indexOf('</section>')).matchAll(/href="(\/compare\/[^"]+)"/g)].map(([, href]) => href.replace(/\/$/, ''));
  expect(links).toEqual(['/compare/uncountable', '/compare/sapio-sciences']);
});

it('lists the index and every comparison in the sitemap with a lastmod', () => {
  const entries = sitemap();
  const index = entries.find(e => e.url === 'https://app.lykeion.tech/compare/');
  expect(index?.lastModified).toBe(compareIndex.modified);
  for (const slug of slugs) {
    const entry = entries.find(e => e.url === `https://app.lykeion.tech/compare/${slug}/`);
    expect(entry?.lastModified, slug).toBe(comparisons[slug].modified);
  }
});

it('lists the index and every comparison in llms.txt', async () => {
  const body = await llms().text();
  expect(body).toContain('(https://app.lykeion.tech/compare/)');
  for (const slug of slugs) expect(body).toContain(`(https://app.lykeion.tech/compare/${slug}/)`);
});

it('shows the open-source AI co-scientist tagline under the homepage hero and links the comparisons from its header and footer', () => {
  const html = renderToStaticMarkup(<Home />);
  const main = html.slice(html.indexOf('<main'), html.indexOf('</main>'));
  expect(main).toContain('<h1>Research, better together.</h1>');
  expect(main).toContain('<p class="hero-tagline">The open-source AI co-scientist for research labs</p>');
  for (const part of [html.slice(0, html.indexOf('<main')), html.slice(html.indexOf('</main>'))]) {
    expect(part).toMatch(/href="\/compare\/?"/);
    for (const slug of slugs) expect(part).toMatch(new RegExp(`href="/compare/${slug}/?"`));
  }
});

it('links the comparisons from the relevant docs articles', () => {
  const markdown = (slug: string) => articles.find(a => a.slug === slug)?.markdown ?? '';
  expect(markdown('welcome')).toContain('](/compare/)');
  expect(markdown('connect-machine')).toContain('](/compare/claude-science/)');
  expect(markdown('connect-machine')).toContain('](/compare/multica/)');
  expect(markdown('scientific-stages')).toContain('](/compare/elicit/)');
  expect(markdown('evidence-and-results')).toContain('](/compare/k-dense-byok/)');
});
