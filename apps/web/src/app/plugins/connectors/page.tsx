import IndexPage from '../index-page';
import { seo } from '../content';
import { pageMetadata } from '../../../seo';

export const metadata = pageMetadata({ ...seo(null, 'connectors'), path: '/plugins/connectors/' });

export default function Page() {
  return <IndexPage tab="connectors"/>;
}
