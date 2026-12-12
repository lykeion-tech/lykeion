import { absoluteUrl, siteName, siteUrl } from '../../seo';
import { count, listings, seo, tabs, type Listing, type Tab } from './content';

const organization = { '@type': 'Organization', '@id': siteUrl + '/#organization', name: siteName, url: siteUrl + '/' };

const tabPath = (tab: Tab) => tabs.find((t) => t.id === tab)!.path;

function breadcrumbs(trail: [string, string][]) {
  const [, current] = trail[trail.length - 1];
  return {
    '@type': 'BreadcrumbList',
    '@id': absoluteUrl(current) + '#breadcrumb',
    name: trail.map(([name]) => name).join(' > '),
    itemListElement: trail.map(([name, path], i) => ({ '@type': 'ListItem', position: i + 1, name, item: absoluteUrl(path) })),
  };
}

// Index pages: CollectionPage, ItemList of every entry, BreadcrumbList.
export function indexGraph(tab: Tab) {
  const path = tabPath(tab);
  const label = tabs.find((t) => t.id === tab)!.label;
  const { title, description } = seo(null, tab);
  const trail: [string, string][] = [['Lykeion', '/'], ['Plugins', '/plugins/'], ...(tab === 'teams' ? [] : [[label, path] as [string, string]])];
  return {
    '@context': 'https://schema.org',
    '@graph': [
      { '@type': 'CollectionPage', '@id': absoluteUrl(path) + '#page', name: title, description, url: absoluteUrl(path), isPartOf: { '@id': siteUrl + '/#website' }, publisher: organization, mainEntity: { '@id': absoluteUrl(path) + '#list' } },
      { '@type': 'ItemList', '@id': absoluteUrl(path) + '#list', numberOfItems: count(tab), itemListElement: listings(tab).map((l, i) => ({ '@type': 'ListItem', position: i + 1, name: l.name, url: absoluteUrl(l.path) })) },
      breadcrumbs(trail),
    ],
  };
}

// Detail pages: WebPage and BreadcrumbList.
export function detailGraph(item: Listing) {
  const { title, description } = seo(item, item.tab);
  const label = tabs.find((t) => t.id === item.tab)!.label;
  return {
    '@context': 'https://schema.org',
    '@graph': [
      { '@type': 'WebPage', '@id': absoluteUrl(item.path) + '#page', name: title, description, url: absoluteUrl(item.path), isPartOf: { '@id': siteUrl + '/#website' }, publisher: organization },
      breadcrumbs([['Lykeion', '/'], ['Plugins', '/plugins/'], ...(item.tab === 'teams' ? [] : [[label, tabPath(item.tab)] as [string, string]]), [item.name, item.path]]),
    ],
  };
}
