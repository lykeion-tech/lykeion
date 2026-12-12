// The tab list, the Listing shape and the search filter, with no generated catalog imports, so client components
// (the index page, the header) can use them without bundling the catalog.
export type Tab = 'teams' | 'skills' | 'connectors' | 'apps';

export const tabs: { id: Tab; label: string; noun: string; path: string }[] = [
  { id: 'teams', label: 'Teams', noun: 'Teams', path: '/plugins/' },
  { id: 'skills', label: 'Skills', noun: 'skills', path: '/plugins/skills/' },
  { id: 'connectors', label: 'Connectors', noun: 'connectors', path: '/plugins/connectors/' },
  { id: 'apps', label: 'Apps', noun: 'research apps', path: '/plugins/apps/' },
];
export type Listing = {
  tab: Tab;
  slug: string;
  name: string;
  creator: string;
  summary: string;
  category: string;
  path: string;
  addHref: string;
  ctaLabel: string;
  icon: string | null;
};

export function filterListings(items: Listing[], q: string, category: string): Listing[] {
  const needle = q.trim().toLowerCase();
  return items.filter(
    (l) =>
      (!category || l.category === category) &&
      (!needle || (l.name + ' ' + l.summary + ' ' + l.creator).toLowerCase().includes(needle)),
  );
}
