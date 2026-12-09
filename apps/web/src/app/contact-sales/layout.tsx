import type { Metadata } from 'next';
import { pageMetadata } from '../../seo';

// The page is a client component, so its metadata lives here.
export const metadata: Metadata = pageMetadata({
  title: 'Book a demo · Lykeion',
  description: 'Book a demo of Lykeion or contact the team about other licensing terms.',
  path: '/contact-sales/',
});

export default function ContactSalesLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  return children;
}
