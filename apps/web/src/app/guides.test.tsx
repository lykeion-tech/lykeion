import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import SiteFooter from './site-footer';
import GuidePage, { generateMetadata, generateStaticParams } from './guides/[slug]/page';
import GuidesIndex, { metadata as guidesIndexMetadata } from './guides/page';
import sitemap from './sitemap';
import { GET as llms } from './llms.txt/route';
import { articles } from './docs/content';
import { comparisons } from './compare/content';
import { guides, guidesIndex, type GuideSlug } from './guides/content';
import { guideGraph, guidesIndexGraph } from './guides/structured-data';
import { jsonLdText } from './json-ld';

const slugs = Object.keys(guides) as GuideSlug[];
const isoDate = /^\d{4}-\d{2}-\d{2}$/;
const origin = 'https://app.lykeion.tech';

function jsonLd(html: string) {
  return [...html.matchAll(/<script type="application\/ld\+json">(.*?)<\/script>/g)].map(([, json]) => JSON.parse(json));
}
const page = async (slug: string) => renderToStaticMarkup(await GuidePage({ params: Promise.resolve({ slug }) }));
const escaped = (value: string) => renderToStaticMarkup(<>{value}</>);

type Crumb = { '@type': string; position: number; name: string; item: string };
type Breadcrumbs = { name: string; itemListElement: Crumb[] };
const graphNode = <T,>(data: { '@graph': { '@type': string }[] }, type: string) => data['@graph'].find(node => node['@type'] === type) as unknown as T;

function expectNamedBreadcrumbs(list: Breadcrumbs, trail: [string, string][]) {
  expect(list.name).toBe(trail.map(([name]) => name).join(' > '));
  expect(list.itemListElement).toHaveLength(trail.length);
  list.itemListElement.forEach((crumb, i) => {
    expect(crumb['@type']).toBe('ListItem');
    expect(crumb.position).toBe(i + 1);
    expect(crumb.name.trim()).not.toBe('');
    expect(crumb.item).toMatch(/^https:\/\//);
    expect([crumb.name, crumb.item]).toEqual([trail[i][0], `${origin}${trail[i][1]}`]);
  });
}

describe('guide content', () => {
  it('has the six guides in order, each with a unique slug', () => {
    expect(slugs).toEqual([
      'what-is-an-ai-co-scientist',
      'can-ai-agents-do-scientific-research',
      'ai-literature-review-without-fake-citations',
      'run-a-research-study-with-ai-agents',
      'check-and-reproduce-ai-agent-results',
      'self-hosted-ai-research-agents',
    ]);
    expect(new Set(slugs).size).toBe(slugs.length);
    expect(generateStaticParams().map(p => p.slug)).toEqual(slugs);
  });

  it('dates every guide and cites at least one dated source with a URL', () => {
    for (const slug of slugs) {
      const item = guides[slug];
      expect(item.published, slug).toMatch(isoDate);
      expect(item.modified, slug).toMatch(isoDate);
      expect(item.modified >= item.published, slug).toBe(true);
      expect(item.sources.length, slug).toBeGreaterThanOrEqual(1);
      for (const source of item.sources) {
        expect(source.url, slug).toMatch(/^https:\/\//);
        expect(source.checked, slug).toMatch(isoDate);
        expect(source.supports.length, slug).toBeGreaterThan(10);
      }
    }
  });

  it('keeps every SEO title to 60 characters and description to 155, on the index and every guide', () => {
    for (const [name, entry] of [['index', guidesIndex] as const, ...slugs.map(slug => [slug, guides[slug]] as const)]) {
      expect([...entry.seoTitle].length, name).toBeLessThanOrEqual(60);
      expect([...entry.seoDescription].length, name).toBeLessThanOrEqual(155);
      expect(entry.seoTitle.trim(), name).not.toBe('');
      expect(entry.seoDescription.trim(), name).not.toBe('');
    }
  });

  it('points every related link at a page that exists', () => {
    const internal = new Set([
      '/', '/compare/', '/guides/',
      ...Object.keys(comparisons).map(slug => `/compare/${slug}/`),
      ...slugs.map(slug => `/guides/${slug}/`),
      ...articles.map(a => `/docs/${a.slug}/`),
    ]);
    for (const slug of slugs) {
      expect(guides[slug].related.length, slug).toBeGreaterThan(0);
      for (const [label, target] of guides[slug].related) {
        expect(label.trim(), slug).not.toBe('');
        if (target.startsWith('/')) expect(internal.has(target), `${slug} -> ${target}`).toBe(true);
        else expect(target, slug).toMatch(/^https:\/\//);
      }
    }
  });

  it('routes every guide from the index chooser, and every nav icon is one the header knows', () => {
    expect(guidesIndex.choose.map(([, , slug]) => slug)).toEqual(slugs);
    for (const slug of slugs) expect(['BookOpen', 'FlaskConical', 'Quote', 'ListChecks', 'ShieldCheck', 'Server']).toContain(guides[slug].icon);
  });
});

describe.each(slugs)('the %s guide page', slug => {
  const item = guides[slug];

  it('renders the template in order, with the H1, FAQ, related list, sources and no comparison art', async () => {
    const html = (await page(slug)).match(/<article[\s\S]*<\/article>/)![0];
    const at = (text: string) => { const i = html.indexOf(text); expect(i, text).toBeGreaterThan(-1); return i; };
    expect(html).toContain(`<h1>${escaped(item.title)}</h1>`);
    expect(html).toMatch(/href="\/guides\/?"><svg[\s\S]*?<\/svg> All guides<\/a>/);
    expect(html).toMatch(/GUIDE <span>\|<\/span> UPDATED <time dateTime="\d{4}-\d{2}-\d{2}">/);
    expect(html).not.toContain('comparison-art');
    expect(html).toContain(`<p class="comparison-intro">${escaped(item.lede)}</p>`);
    const order = [item.overviewTitle, ...(item.table ? [item.table.title] : []), ...item.sections.map(s => s[0]), 'Frequently asked questions', 'Related', 'Sources'].map(escaped);
    const positions = order.map(at);
    expect(positions).toEqual([...positions].sort((a, b) => a - b));
    if (item.table) for (const heading of item.table.head) expect(html).toContain(`<th scope="col">${escaped(heading)}</th>`);
    for (const [, ...paragraphs] of item.sections) for (const paragraph of paragraphs) expect(html).toContain(`<p>${escaped(paragraph)}</p>`);
    expect(html).toContain('id="faq"');
    for (const [question] of item.faq) expect(html).toContain(escaped(question));
    for (const [label, target] of item.related) expect(html).toMatch(new RegExp(`href="${target.replace(/[.*+?^${}()|[\]\\]/g, '\\$&').replace(/\/$/, '/?')}">${escaped(label).replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}</a>`));
    for (const source of item.sources) expect(html).toContain(`href="${source.url}"`);
    expect(html).toContain('Each fact comes from the source listed, checked on the date shown. Features, prices and availability can change.');
    expect(html).toMatch(/More guides: <a href="\/guides\/?">AI agents in science, explained<\/a>\./);
  });

  it('puts the SEO fields, not the H1, in <title>, description, Open Graph and Twitter', async () => {
    const meta = await generateMetadata({ params: Promise.resolve({ slug }) });
    expect(meta).toMatchObject({
      title: item.seoTitle,
      description: item.seoDescription,
      openGraph: { title: item.seoTitle, description: item.seoDescription, type: 'article' },
      twitter: { title: item.seoTitle, description: item.seoDescription },
    });
  });

  it('has JSON-LD with an Article, named breadcrumbs and a FAQPage that match the page', async () => {
    const [data] = jsonLd(await page(slug));
    expect(data['@graph'].map((n: { '@type': string }) => n['@type'])).toEqual(['Article', 'BreadcrumbList', 'FAQPage']);
    expect(graphNode(data, 'Article')).toMatchObject({ headline: item.title, description: item.intro, dateModified: item.modified, datePublished: item.published, url: `${origin}/guides/${slug}/`, citation: item.sources.map(s => s.url) });
    expect(graphNode(data, 'Article')).not.toHaveProperty('about');
    expectNamedBreadcrumbs(graphNode<Breadcrumbs>(data, 'BreadcrumbList'), [['Lykeion', '/'], ['Guides', '/guides/'], [item.title, `/guides/${slug}/`]]);
    const faq = graphNode<{ mainEntity: { name: string; acceptedAnswer: { text: string } }[] }>(data, 'FAQPage');
    expect(faq.mainEntity.map(q => q.name)).toEqual(item.faq.map(([q]) => q));
    expect(() => JSON.parse(jsonLdText(guideGraph(slug, item)))).not.toThrow();
  });
});

describe('the /guides/ index', () => {
  it('shows the chooser, the glance table and every guide, with a kicker and the SEO metadata', () => {
    const html = renderToStaticMarkup(<GuidesIndex />);
    expect(html).toContain(`<h1>${escaped(guidesIndex.h1)}</h1>`);
    expect(html).toMatch(/GUIDES <span>\|<\/span> UPDATED <time dateTime="\d{4}-\d{2}-\d{2}">/);
    for (const text of [guidesIndex.chooseTitle, 'The guides at a glance.', 'All guides.', 'If you want to know', 'The question it answers']) expect(html).toContain(escaped(text));
    for (const slug of slugs) {
      expect(html).toMatch(new RegExp(`href="/guides/${slug}/?"`));
      expect(html).toContain(escaped(guides[slug].question));
      expect(html).toContain(escaped(guides[slug].intro));
    }
    expect(guidesIndexMetadata).toMatchObject({ title: guidesIndex.seoTitle, description: guidesIndex.seoDescription, alternates: { canonical: '/guides/' } });
  });

  it('has CollectionPage, ItemList and named breadcrumbs JSON-LD', () => {
    const [data] = jsonLd(renderToStaticMarkup(<GuidesIndex />));
    const collection = graphNode<{ mainEntity: { itemListElement: { name: string }[] } }>(data, 'CollectionPage');
    expect(collection.mainEntity.itemListElement.map(i => i.name)).toEqual(slugs.map(slug => guides[slug].title));
    expectNamedBreadcrumbs(graphNode<Breadcrumbs>(data, 'BreadcrumbList'), [['Lykeion', '/'], ['Guides', '/guides/']]);
    expect(JSON.parse(jsonLdText(guidesIndexGraph()))['@graph'][0].dateModified).toBe(guidesIndex.modified);
  });
});

describe('discovery', () => {
  it('lists the guides index and every guide in the sitemap with a lastmod', () => {
    const entries = sitemap();
    expect(entries.find(e => e.url === `${origin}/guides/`)?.lastModified).toBe(guidesIndex.modified);
    for (const slug of slugs) expect(entries.find(e => e.url === `${origin}/guides/${slug}/`)?.lastModified, slug).toBe(guides[slug].modified);
  });

  it('lists a Guides section after Comparisons in llms.txt, index first', async () => {
    const body = await llms().text();
    const section = body.slice(body.indexOf('## Guides'));
    expect(body.indexOf('## Comparisons')).toBeGreaterThan(-1);
    expect(body.indexOf('## Guides')).toBeGreaterThan(body.indexOf('## Comparisons'));
    const lines = section.split('\n').filter(line => line.startsWith('- '));
    expect(lines[0]).toBe(`- [${guidesIndex.title}](${origin}/guides/): ${guidesIndex.intro}`);
    slugs.forEach((slug, i) => expect(lines[i + 1]).toBe(`- [${guides[slug].title}](${origin}/guides/${slug}/): ${guides[slug].intro} Updated ${guides[slug].modified}.`));
  });

  it('lists a Guides column in the footer', () => {
    const html = renderToStaticMarkup(<SiteFooter />);
    expect(html).toContain('<h2>Guides</h2>');
    expect(html).toMatch(/href="\/guides\/?"[^>]*>All guides</);
    for (const slug of slugs) expect(html).toMatch(new RegExp(`href="/guides/${slug}/?"`));
  });
});
