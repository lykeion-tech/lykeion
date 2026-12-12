import { notFound } from 'next/navigation';
import PluginDetail from '../../plugin-detail';
import { findListing, listings, seo } from '../../content';
import { pageMetadata } from '../../../../seo';

type Props = { params: Promise<{ slug: string }> };
export const dynamicParams = false;
export function generateStaticParams() { return listings('teams').map(({ slug }) => ({ slug })); }
export async function generateMetadata({ params }: Props) {
  const item = findListing('teams', (await params).slug);
  return item ? pageMetadata({ ...seo(item, 'teams'), path: item.path }) : {};
}
export default async function Page({ params }: Props) {
  const { slug } = await params;
  if (!findListing('teams', slug)) notFound();
  return <PluginDetail tab="teams" slug={slug}/>;
}
