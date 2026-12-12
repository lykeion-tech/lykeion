import IndexPage from '../index-page';
import { seo } from '../content';
import { pageMetadata } from '../../../seo';

export const metadata = pageMetadata({ ...seo(null, 'apps'), path: '/plugins/apps/' });

export default function Page() {
  return <IndexPage tab="apps"/>;
}
