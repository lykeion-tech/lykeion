import type { Metadata } from 'next';

export const siteUrl = 'https://app.lykeion.tech';
export const siteName = 'Lykeion';
export const githubUrl = 'https://github.com/lykeion-tech/lykeion';
export const siteTitle = 'Lykeion: the open-source AI co-scientist for research labs';
export const siteDescription = 'Open-source AI co-scientist: a research lab where agents carry out scientific work and people steer it. Every claim an agent keeps cites a recorded source.';

// Placeholder 1200x630 card. Replace public/og-image.png with designed artwork; the path and size can stay.
const ogImage = { url: '/og-image.png', width: 1200, height: 630, alt: 'Lykeion: Research, better together.' };

// Next shallow-merges metadata, so a page that sets openGraph or twitter must set every field. Pages call this
// instead. `path` is the route with its trailing slash (the site exports with trailingSlash), resolved against
// metadataBase into the canonical URL and og:url.
export function pageMetadata({ title, description, path, type = 'website' }: {
  title: string;
  description: string;
  path: string;
  type?: 'website' | 'article';
}): Metadata {
  return {
    title,
    description,
    alternates: { canonical: path },
    openGraph: { title, description, url: path, siteName, type, locale: 'en_US', images: [ogImage] },
    twitter: { card: 'summary_large_image', title, description, images: [ogImage.url] },
  };
}

export function absoluteUrl(path: string) {
  return new URL(path, siteUrl).toString();
}
