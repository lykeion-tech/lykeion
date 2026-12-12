// What the header dropdown and the footer show for Plugins. The counts are written out here, not computed, so the
// header (a client component on every page) does not pull the whole catalog into the page bundle; site-header.test.tsx
// asserts they equal the catalog.
import type { Tab } from './listing';

export const pluginNav = [
  { id: 'teams', name: 'Teams', small: 'Ready-made stage Teams', href: '/plugins/' },
  { id: 'skills', name: 'Skills', small: '125 scientific methods', href: '/plugins/skills/' },
  { id: 'connectors', name: 'Connectors', small: '72 scientific databases', href: '/plugins/connectors/' },
  { id: 'apps', name: 'Apps', small: '15 research apps', href: '/plugins/apps/' },
] as const satisfies readonly { id: Tab; name: string; small: string; href: string }[];
