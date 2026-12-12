import PluginsShell from './plugins-shell';
import PluginsIndex from './plugins-index';
import { JsonLdScript } from '../json-ld';
import { indexGraph } from './structured-data';
import { categories, count, featured, listings, skillsAttribution, tabs, updatedAt, type Tab } from './content';
import './plugins.css';

export default function IndexPage({ tab }: { tab: Tab }) {
  const counts = Object.fromEntries(tabs.map((t) => [t.id, count(t.id)])) as Record<Tab, number>;
  return <PluginsShell><JsonLdScript data={indexGraph(tab)}/>
    <PluginsIndex tab={tab} items={listings(tab)} featured={featured(tab)} categories={categories(tab)} counts={counts}
      updatedAt={updatedAt} notice={tab === 'skills' ? skillsAttribution : undefined}/>
  </PluginsShell>;
}
