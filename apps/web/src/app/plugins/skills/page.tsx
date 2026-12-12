import IndexPage from '../index-page';
import { seo } from '../content';
import { pageMetadata } from '../../../seo';

export const metadata = pageMetadata({ ...seo(null, 'skills'), path: '/plugins/skills/' });

export default function Page() {
  return <IndexPage tab="skills"/>;
}
