import { absoluteUrl, siteName, siteUrl } from '../../seo';
import { compareIndex, comparisons, type Comparison, type ComparisonSlug } from './content';

const organization = { '@type': 'Organization', '@id': `${siteUrl}/#organization`, name: siteName, url: `${siteUrl}/` };
const indexPath = '/compare/';

export const comparePath = (slug: ComparisonSlug) => `/compare/${slug}/`;

// Each ListItem carries its own name and absolute item URL. Google labels the list itself by the BreadcrumbList's
// `name`, and URL Inspection shows "Unnamed item" without one, so the list is named after its trail too.
function breadcrumbs(trail: [string, string][]) {
  const [, current] = trail[trail.length - 1];
  return {
    '@type': 'BreadcrumbList',
    '@id': `${absoluteUrl(current)}#breadcrumb`,
    name: trail.map(([name]) => name).join(' > '),
    itemListElement: trail.map(([name, path], i) => ({ '@type': 'ListItem', position: i + 1, name, item: absoluteUrl(path) })),
  };
}

// Article with dates, BreadcrumbList, and FAQPage for the FAQ that the page shows.
export function comparisonGraph(slug: ComparisonSlug, item: Comparison) {
  const url = absoluteUrl(comparePath(slug));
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
        about: [{ '@type': 'SoftwareApplication', name: item.name, url: item.source }, { '@type': 'SoftwareApplication', name: siteName, url: `${siteUrl}/` }],
        citation: item.sources.map(s => s.url),
      },
      breadcrumbs([['Lykeion', '/'], ['Compare', indexPath], [`${item.name} vs. Lykeion`, comparePath(slug)]]),
      {
        '@type': 'FAQPage',
        '@id': `${url}#faq`,
        mainEntity: item.faq.map(([question, answer]) => ({ '@type': 'Question', name: question, acceptedAnswer: { '@type': 'Answer', text: answer } })),
      },
    ],
  };
}

export function compareIndexGraph() {
  const url = absoluteUrl(indexPath);
  return {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'CollectionPage',
        '@id': `${url}#page`,
        name: compareIndex.title,
        description: compareIndex.intro,
        url,
        datePublished: compareIndex.published,
        dateModified: compareIndex.modified,
        publisher: organization,
        mainEntity: {
          '@type': 'ItemList',
          itemListElement: (Object.keys(comparisons) as ComparisonSlug[]).map((slug, i) => ({
            '@type': 'ListItem', position: i + 1, name: `${comparisons[slug].name} vs. Lykeion`, url: absoluteUrl(comparePath(slug)),
          })),
        },
      },
      breadcrumbs([['Lykeion', '/'], ['Compare', indexPath]]),
    ],
  };
}
