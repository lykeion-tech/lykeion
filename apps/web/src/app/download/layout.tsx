import type { Metadata } from 'next';
import { pageMetadata } from '../../seo';

// The page is a client component, so its metadata lives here.
export const metadata: Metadata = pageMetadata({
  title: 'Download Lykeion',
  description: 'Download the Lykeion desktop app for macOS and Linux. Lykeion is open source.',
  path: '/download/',
});

export default function DownloadLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  return children;
}
