import { notFound } from 'next/navigation';
import PluginDetail from '../../plugin-detail';
import { findListing, listings, seo } from '../../content';
import { pageMetadata } from '../../../../seo';

type Props = { params: Promise<{ slug: string }> };
export const dynamicParams = false;
export function generateStaticParams() { return listings('connectors').map(({ slug }) => ({ slug })); }
export async function generateMetadata({ params }: Props) {
  const item = findListing('connectors', (await params).slug);
  return item ? pageMetadata({ ...seo(item, 'connectors'), path: item.path }) : {};
}
export default async function Page({ params }: Props) {
  const { slug } = await params;
  if (!findListing('connectors', slug)) notFound();
  return <PluginDetail tab="connectors" slug={slug}/>;
}
