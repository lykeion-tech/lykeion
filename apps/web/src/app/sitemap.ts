import type { MetadataRoute } from 'next';
import { articles } from './docs/content';
import { compareIndex, comparisons } from './compare/content';
import { guides, guidesIndex } from './guides/content';
import { listings, tabs, updatedAt } from './plugins/content';
import { absoluteUrl } from '../seo';

export const dynamic = 'force-static';

const pages = ['/', '/about/', '/download/', '/contact-sales/', '/support/', '/privacy/', '/terms/', '/docs/'];

export default function sitemap(): MetadataRoute.Sitemap {
  const paths = [
    ...pages,
    ...articles.map(({ slug }) => `/docs/${slug}/`),
  ];
  // Comparison pages carry the date their facts were last checked, so crawlers can tell when they changed.
  const compare = [
    { url: absoluteUrl('/compare/'), lastModified: compareIndex.modified },
    ...Object.entries(comparisons).map(([slug, item]) => ({ url: absoluteUrl(`/compare/${slug}/`), lastModified: item.modified })),
  ];
  const guidePages = [
    { url: absoluteUrl('/guides/'), lastModified: guidesIndex.modified },
    ...Object.entries(guides).map(([slug, item]) => ({ url: absoluteUrl(`/guides/${slug}/`), lastModified: item.modified })),
  ];
  // The 4 plugin index pages and the 217 detail pages all carry the date the catalog was last updated.
  const pluginPages = [
    ...tabs.map(tab => ({ url: absoluteUrl(tab.path), lastModified: updatedAt })),
    ...tabs.flatMap(tab => listings(tab.id).map(item => ({ url: absoluteUrl(item.path), lastModified: updatedAt }))),
  ];
  return [...paths.map(path => ({ url: absoluteUrl(path) })), ...compare, ...guidePages, ...pluginPages];
}
