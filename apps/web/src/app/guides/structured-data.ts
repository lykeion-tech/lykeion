import { absoluteUrl, siteName, siteUrl } from '../../seo';
import { guides, guidesIndex, type Guide, type GuideSlug } from './content';

const organization = { '@type': 'Organization', '@id': `${siteUrl}/#organization`, name: siteName, url: `${siteUrl}/` };
const indexPath = '/guides/';

export const guidePath = (slug: GuideSlug) => `/guides/${slug}/`;

// Each ListItem carries its own name and absolute item URL, and the list is named after its trail (see compare/).
function breadcrumbs(trail: [string, string][]) {
  const [, current] = trail[trail.length - 1];
  return {
    '@type': 'BreadcrumbList',
    '@id': `${absoluteUrl(current)}#breadcrumb`,
    name: trail.map(([name]) => name).join(' > '),
    itemListElement: trail.map(([name, path], i) => ({ '@type': 'ListItem', position: i + 1, name, item: absoluteUrl(path) })),
  };
}

// Article with dates, BreadcrumbList, and FAQPage for the FAQ that the page shows. There is no other product, so
// unlike a comparison the Article has no `about` pair.
export function guideGraph(slug: GuideSlug, item: Guide) {
  const url = absoluteUrl(guidePath(slug));
  return {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'Article',
        '@id': `${url}#article`,
        headline: item.title,
        description: item.intro,
        url,
        mainEntityOfPage: url,
        datePublished: item.published,
        dateModified: item.modified,
        author: organization,
        publisher: organization,
        citation: item.sources.map(s => s.url),
      },
      breadcrumbs([['Lykeion', '/'], ['Guides', indexPath], [item.title, guidePath(slug)]]),
      {
        '@type': 'FAQPage',
        '@id': `${url}#faq`,
        mainEntity: item.faq.map(([question, answer]) => ({ '@type': 'Question', name: question, acceptedAnswer: { '@type': 'Answer', text: answer } })),
      },
    ],
  };
}

export function guidesIndexGraph() {
  const url = absoluteUrl(indexPath);
  return {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'CollectionPage',
        '@id': `${url}#page`,
        name: guidesIndex.title,
        description: guidesIndex.intro,
        url,
        datePublished: guidesIndex.published,
        dateModified: guidesIndex.modified,
        publisher: organization,
        mainEntity: {
          '@type': 'ItemList',
          itemListElement: (Object.keys(guides) as GuideSlug[]).map((slug, i) => ({
            '@type': 'ListItem', position: i + 1, name: guides[slug].title, url: absoluteUrl(guidePath(slug)),
          })),
        },
      },
      breadcrumbs([['Lykeion', '/'], ['Guides', indexPath]]),
    ],
  };
}
