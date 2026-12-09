import type { MetadataRoute } from 'next';
import { articles } from './docs/content';
import { comparisons } from './compare/content';
import { absoluteUrl } from '../seo';

export const dynamic = 'force-static';

const pages = ['/', '/about/', '/download/', '/contact-sales/', '/privacy/', '/terms/', '/docs/'];

export default function sitemap(): MetadataRoute.Sitemap {
  const paths = [
    ...pages,
    ...articles.map(({ slug }) => `/docs/${slug}/`),
    ...Object.keys(comparisons).map(slug => `/compare/${slug}/`),
  ];
  return paths.map(path => ({ url: absoluteUrl(path) }));
}
