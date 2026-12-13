import type { Metadata } from 'next';
import '@fontsource-variable/inter';
import '@fontsource-variable/source-serif-4';
import './globals.css';
import { pageMetadata, siteDescription, siteTitle, siteUrl } from '../seo';
import { fetchStarCount } from './github-stars';
import { StarCountProvider } from './star-count';

// Defaults for the home page and any route without its own metadata. The home page is a client component and
// cannot export metadata, so it relies on these; routes that do export it call pageMetadata themselves.
export const metadata: Metadata = {
  metadataBase: new URL(siteUrl),
  ...pageMetadata({ title: siteTitle, description: siteDescription, path: '/' }),
  icons: { icon: '/lykeion.svg' },
};
export default async function RootLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  const stars = await fetchStarCount();
  return <html lang="en" suppressHydrationWarning><body><StarCountProvider value={stars}>{children}</StarCountProvider></body></html>;
}
