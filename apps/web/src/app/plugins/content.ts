import type { App, AppCategory, Connector, Skill, Team } from '../../../../../packages/plugins/types';
import { apps } from '../../../../../packages/plugins/generated/apps';
import { catalog, skillsNotice } from '../../../../../packages/plugins/generated/catalog';
import { connectors } from '../../../../../packages/plugins/generated/connectors';
import { skills } from '../../../../../packages/plugins/generated/skills';
import { teams } from '../../../../../packages/plugins/generated/teams';

export type Tab = 'teams' | 'skills' | 'connectors' | 'apps';

export const tabs: { id: Tab; label: string; noun: string; path: string }[] = [
  { id: 'teams', label: 'Teams', noun: 'Teams', path: '/plugins/' },
  { id: 'skills', label: 'Skills', noun: 'skills', path: '/plugins/skills/' },
  { id: 'connectors', label: 'Connectors', noun: 'connectors', path: '/plugins/connectors/' },
  { id: 'apps', label: 'Apps', noun: 'research apps', path: '/plugins/apps/' },
];
export const updatedAt = catalog.updatedAt;
// The credit and licence text of the NOTICE, without the list of bundled skills (each skill page shows its own licence).
export const skillsAttribution = skillsNotice.slice(0, skillsNotice.indexOf('Bundled skills (')).trimEnd();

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

const appCategories: Record<AppCategory, string> = {
  'writing-references': 'Writing & References',
  'lab-data': 'Lab & Data',
  storage: 'Storage',
  productivity: 'Productivity',
  'code-comms': 'Code & Communication',
};
const appCategoryOrder = Object.keys(appCategories) as AppCategory[];

const exceptions: Record<string, string> = {
  pubmed: 'PubMed', uniprot: 'UniProt', alphafold: 'AlphaFold', pdb: 'PDB', arxiv: 'arXiv', biorxiv: 'bioRxiv',
  medrxiv: 'medRxiv', chembl: 'ChEMBL', pubchem: 'PubChem', gnomad: 'gnomAD', dbsnp: 'dbSNP', clinvar: 'ClinVar',
  'ncbi-gene': 'NCBI Gene', 'ncbi-taxonomy': 'NCBI Taxonomy', 'ncbi-protein': 'NCBI Protein', ena: 'ENA', sra: 'SRA',
  geo: 'GEO', gtex: 'GTEx', 'tcga-gdc': 'TCGA GDC', cbioportal: 'cBioPortal', hca: 'HCA', rummageo: 'RummaGEO',
  emdb: 'EMDB', interpro: 'InterPro', biogrid: 'BioGRID', pride: 'PRIDE', quickgo: 'QuickGO', chebi: 'ChEBI',
  bindingdb: 'BindingDB', zinc: 'ZINC', clinpgx: 'ClinPGx', opentargets: 'Open Targets', 'lincs-l1000': 'LINCS L1000',
  drugbank: 'DrugBank', kegg: 'KEGG', hpo: 'HPO', omim: 'OMIM', cosmic: 'COSMIC', disgenet: 'DisGeNET', cod: 'COD',
  nist: 'NIST', sdss: 'SDSS', simbad: 'SIMBAD', core: 'CORE', doaj: 'DOAJ', figshare: 'figshare', pmc: 'PMC',
  pubtator: 'PubTator', ror: 'ROR', 'gwas-catalog': 'GWAS Catalog', regulomedb: 'RegulomeDB', jaspar: 'JASPAR',
  myvariant: 'MyVariant', encode: 'ENCODE', mousemine: 'MouseMine', biostudies: 'BioStudies',
  'ucsc-genome': 'UCSC Genome', string: 'STRING', 'nasa-exoplanet-archive': 'NASA Exoplanet Archive',
  opencitations: 'OpenCitations',
};
function words(slug: string) {
  return slug.split('-').join(' ');
}
const sentence = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);
export const skillName = (slug: string) => sentence(words(slug));
export const connectorName = (slug: string) =>
  exceptions[slug] ?? words(slug).replace(/(^|\s)\S/g, (c) => c.toUpperCase());
const firstSentence = (text: string) => (text.match(/^.*?[.!?](?=\s|$)/) ?? [text])[0];
const stageName = (stage: string) => sentence(stage);
// 'A', 'A and B', 'A, B, and C'.
const list = (items: string[]) =>
  items.length <= 2 ? items.join(' and ') : items.slice(0, -1).join(', ') + ', and ' + items[items.length - 1];

export const catalogHref = {
  teams: '/app/#/teams',
  skills: '/app/#/settings/skills',
  connectors: '/app/#/settings/connectors',
} as const;

export function appHref(app: App): string {
  const c = app.connection;
  if (c.kind === 'native') return '/app/#/settings/' + c.settingsTab;
  return '/app/#/settings/connections/plugins/' + app.slug;
}
const appCta = (app: App) =>
  app.connection.kind === 'oauth' || app.connection.kind === 'key' || app.connection.kind === 'local'
    ? 'Connect in Lykeion →'
    : 'Open in Lykeion →';

const bySlug = <T extends { slug: string }>(list: readonly T[]) => new Map(list.map((x) => [x.slug, x]));
const appBySlug = bySlug(apps);
const teamBySlug = bySlug(teams);
const skillBySlug = bySlug(skills);
const connectorBySlug = bySlug(connectors);

const teamListing = (t: Team): Listing => ({
  tab: 'teams', slug: t.slug, name: t.name, creator: 'Lykeion', summary: firstSentence(t.description),
  category: stageName(t.stage), path: '/plugins/teams/' + t.slug + '/', addHref: catalogHref.teams,
  ctaLabel: 'Open Teams →', icon: null,
});
const skillListing = (s: Skill): Listing => ({
  tab: 'skills', slug: s.slug, name: skillName(s.slug), creator: 'K-Dense', summary: firstSentence(s.description),
  category: s.domain, path: '/plugins/skills/' + s.slug + '/', addHref: catalogHref.skills,
  ctaLabel: 'Open Skills →', icon: null,
});
const connectorListing = (c: Connector): Listing => ({
  tab: 'connectors', slug: c.slug, name: connectorName(c.slug), creator: c.host, summary: c.purpose,
  category: c.domain, path: '/plugins/connectors/' + c.slug + '/', addHref: catalogHref.connectors,
  ctaLabel: 'Open Connectors →', icon: null,
});
const appListing = (a: App): Listing => ({
  tab: 'apps', slug: a.slug, name: a.name, creator: a.creator.name, summary: a.tagline,
  category: appCategories[a.category], path: '/plugins/apps/' + a.slug + '/', addHref: appHref(a),
  ctaLabel: appCta(a), icon: a.icon,
});

const all: Record<Tab, Listing[]> = {
  teams: teams.map(teamListing),
  skills: skills.map(skillListing),
  connectors: connectors.map(connectorListing),
  apps: catalog.order.map((slug) => appListing(appBySlug.get(slug)!)),
};

export const listings = (tab: Tab): Listing[] => all[tab];
export const count = (tab: Tab) => all[tab].length;
export const featured = (tab: Tab): Listing[] =>
  catalog.featured[tab].map((slug) => all[tab].find((l) => l.slug === slug)!);
export const findListing = (tab: Tab, slug: string) => all[tab].find((l) => l.slug === slug);

export function categories(tab: Tab): string[] {
  const present = new Set(all[tab].map((l) => l.category));
  if (tab === 'apps') return appCategoryOrder.map((c) => appCategories[c]).filter((c) => present.has(c));
  return [...present].sort((a, b) => a.localeCompare(b));
}

export function filterListings(items: Listing[], q: string, category: string): Listing[] {
  const needle = q.trim().toLowerCase();
  return items.filter(
    (l) =>
      (!category || l.category === category) &&
      (!needle || (l.name + ' ' + l.summary + ' ' + l.creator).toLowerCase().includes(needle)),
  );
}

export const connectionText = (app: App): string =>
  ({
    oauth: 'Remote MCP · OAuth 2.1',
    key: 'Remote MCP · API key',
    local: 'Runs on your connected machine',
    'cli-guided': 'Set up in your own agent CLI',
    native: 'Built into Lykeion',
  })[app.connection.kind];

export function connectSteps(app: App): { steps: string[]; note: string | null; link: string | null } {
  const c = app.connection;
  const open = 'Open Settings → Connections → Plugins → ' + app.name + '.';
  const availability = 'Choose whether studies in the workspace may use it.';
  switch (c.kind) {
    case 'oauth':
      return {
        steps: [
          open,
          (c.tenant ? 'Enter your tenant name first. ' : '') + 'Press Connect and approve access on ' + app.creator.name + '’s page.',
          availability,
        ],
        note: 'Tokens are sealed on Lykeion’s server with AES-256-GCM. Agents never see them.',
        link: null,
      };
    case 'key': {
      const optional = c.fields.every((f) => f.optional);
      return {
        steps: [
          open,
          'Paste ' + list(c.fields.map((f) => f.label)) + '.' + (optional ? ' A token is optional.' : ''),
          availability,
        ],
        note: 'Keys are sealed on Lykeion’s server with AES-256-GCM. Agents never see them.',
        link: null,
      };
    }
    case 'local':
      return {
        steps: [
          'Make sure each requirement is met on the machine connected to Lykeion: ' + c.requirements.join('; ') + '.',
          open.slice(0, -1) + ' and paste ' + list(c.secretFields.map((f) => f.label)) + '.',
          availability,
        ],
        note: 'Runs on the connected machine that claims each run.',
        link: null,
      };
    case 'cli-guided':
      return {
        steps: [
          app.creator.name + ' admits only these MCP clients today: ' + c.supportedClients.join(', ') + '. Connect it in one of them on your own computer.',
          ...c.steps,
        ],
        note: null,
        link: null,
      };
    case 'native':
      return {
        steps: ['Open Settings → Connections → ' + (c.settingsTab === 'communication' ? 'Communication' : 'Code') + '.'],
        note: null,
        link: '/docs/' + app.slug + '/',
      };
  }
}

export function serverLine(app: App): { label: string; value: string } | null {
  const c = app.connection;
  if (c.kind === 'oauth' && c.tenant) return { label: 'Server URL', value: c.url.replace('{tenant}', '<tenant>') };
  if (c.kind === 'oauth' || c.kind === 'key' || c.kind === 'cli-guided') return { label: 'Server URL', value: c.url };
  if (c.kind === 'local') return { label: 'Command', value: [c.command, ...c.args].join(' ') };
  return null;
}

export const relatedApps = (app: App): Listing[] =>
  all.apps.filter((l) => l.slug !== app.slug && appBySlug.get(l.slug)!.category === app.category).slice(0, 3);

export const getApp = (slug: string) => appBySlug.get(slug);
export const getTeam = (slug: string) => teamBySlug.get(slug);
export const getSkill = (slug: string) => skillBySlug.get(slug);
export const getConnector = (slug: string) => connectorBySlug.get(slug);

export const accessText = (c: Connector) => c.access;

// Titles stay within 60 characters and descriptions within 155; a pattern that is too long drops its suffix.
// Cuts at the last word boundary that fits, so an ellipsis never lands mid-word.
function clip(text: string, max: number): string {
  if (text.length <= max) return text;
  const head = text.slice(0, max - 1);
  const space = head.search(/\s\S*$/);
  return (space > 0 ? head.slice(0, space) : head).replace(/[\s,;:.\-–—]+$/, '') + '…';
}
export function seo(listing: Listing | null, tab: Tab): { title: string; description: string } {
  if (!listing) {
    const t = {
      teams: ['Ready-made research Teams for AI agents | Lykeion', 'Browse the four stage Teams that carry a study through Grounding, Hypotheses, Experimentation and Validation, with their members and skills.'],
      skills: ['Research skills for AI agents in science | Lykeion', 'Browse ' + count('skills') + ' scientific methods that Lykeion agents load on demand, from citation management to exploratory data analysis.'],
      connectors: ['Scientific database connectors | Lykeion', 'Browse ' + count('connectors') + ' scientific databases and literature sources that Lykeion agents can query, with their access terms.'],
      apps: ['Research apps for AI agents in science | Lykeion', 'Connect Notion, Google Drive, Zotero, Dropbox and ' + (count('apps') - 4) + ' more research apps so agents can read your notes and files.'],
    }[tab];
    return { title: clip(t[0], 60), description: clip(t[1], 155) };
  }
  const pattern = {
    apps: listing.name + ' for research agents',
    skills: listing.name + ' skill for research agents',
    connectors: listing.name + ' data connector',
    teams: listing.name + ' for scientific studies',
  }[listing.tab];
  const withSuffix = pattern + ' | Lykeion';
  return { title: clip(withSuffix.length <= 60 ? withSuffix : pattern, 60), description: clip(listing.summary, 155) };
}
