import type { MetadataRoute } from 'next';
import { articles } from './docs/content';
import { compareIndex, comparisons } from './compare/content';
import { absoluteUrl } from '../seo';

export const dynamic = 'force-static';

const pages = ['/', '/about/', '/download/', '/contact-sales/', '/privacy/', '/terms/', '/docs/'];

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
  return [...paths.map(path => ({ url: absoluteUrl(path) })), ...compare];
}
