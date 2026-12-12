import { absoluteUrl, githubUrl } from './seo';

// WebMCP (https://webmachinelearning.github.io/webmcp/): a page hands read-only tools to the browser's AI agent
// through `modelContext.registerTool()`. The draft puts `modelContext` on `document`; Chrome's early preview put it on
// `navigator`. Both are feature-detected, and a browser with neither does nothing.
// The docs and comparison text is large, so each tool loads it with a dynamic import on first use and the home page
// bundle stays small.

type Json = Record<string, unknown>;
type ToolResult = { content: { type: 'text'; text: string }[]; structuredContent: Json };

export type WebMcpTool = {
  name: string;
  title: string;
  description: string;
  inputSchema: Json;
  annotations: { readOnlyHint: true };
  execute: (input: Json) => Promise<ToolResult>;
};

export type ModelContextLike = {
  registerTool: (tool: WebMcpTool, options?: { signal?: AbortSignal }) => unknown;
  unregisterTool?: (name: string) => void;
};

function result(data: Json): ToolResult {
  return { content: [{ type: 'text', text: JSON.stringify(data) }], structuredContent: data };
}

function text(input: Json, key: string) {
  const value = input[key];
  if (typeof value !== 'string' || !value.trim()) throw new Error(`${key} must be a non-empty string.`);
  return value.trim();
}

const docsUrl = (slug: string) => absoluteUrl(`/docs/${slug}/`);
const compareUrl = (slug: string) => absoluteUrl(`/compare/${slug}/`);
const guideUrl = (slug: string) => absoluteUrl(`/guides/${slug}/`);
const pluginTabs = ['teams', 'skills', 'connectors', 'apps'] as const;

const readOnly = { readOnlyHint: true } as const;

export const webMcpTools: WebMcpTool[] = [
  {
    name: 'search_docs',
    title: 'Search the Lykeion documentation',
    description: 'Find Lykeion documentation articles whose title, description or text contain every word of the query. Returns each match with its slug, a link and its Markdown link; open one with get_docs_article.',
    inputSchema: {
      type: 'object',
      properties: {
        query: { type: 'string', description: 'Search words, for example "connect a machine" or "study stages".' },
        limit: { type: 'integer', minimum: 1, maximum: 20, description: 'Most results to return. Defaults to 8.' },
      },
      required: ['query'],
    },
    annotations: readOnly,
    async execute(input) {
      const query = text(input, 'query');
      const limit = typeof input.limit === 'number' ? Math.min(20, Math.max(1, Math.floor(input.limit))) : 8;
      const [{ articles }, { searchArticles }] = await Promise.all([import('./app/docs/content'), import('./app/docs/search')]);
      const lower = query.toLowerCase();
      const matches = searchArticles(articles, query)
        .sort((a, b) => Number(b.title.toLowerCase().includes(lower)) - Number(a.title.toLowerCase().includes(lower)));
      return result({
        query,
        total: matches.length,
        results: matches.slice(0, limit).map(a => ({ slug: a.slug, title: a.title, section: a.section, description: a.description, url: docsUrl(a.slug), markdown_url: absoluteUrl(`/docs/${a.slug}/markdown/`) })),
      });
    },
  },
  {
    name: 'list_docs',
    title: 'List the Lykeion documentation',
    description: 'List every documentation article with its slug, section, title and description, in reading order.',
    inputSchema: { type: 'object', properties: {} },
    annotations: readOnly,
    async execute() {
      const { articles } = await import('./app/docs/content');
      return result({ articles: articles.map(a => ({ slug: a.slug, section: a.section, title: a.title, description: a.description, url: docsUrl(a.slug) })) });
    },
  },
  {
    name: 'get_docs_article',
    title: 'Read a Lykeion documentation article',
    description: 'Return one documentation article as Markdown. Get the slug from search_docs or list_docs.',
    inputSchema: {
      type: 'object',
      properties: { slug: { type: 'string', description: 'The article slug, for example "quickstart".' } },
      required: ['slug'],
    },
    annotations: readOnly,
    async execute(input) {
      const slug = text(input, 'slug');
      const { getArticle } = await import('./app/docs/content');
      const article = getArticle(slug);
      if (!article) throw new Error(`No documentation article has the slug "${slug}". Use list_docs or search_docs to find one.`);
      return result({ slug: article.slug, title: article.title, section: article.section, url: docsUrl(article.slug), markdown: article.markdown });
    },
  },
  {
    name: 'list_comparisons',
    title: 'List comparisons with other research tools',
    description: 'List the pages that compare Lykeion with other AI research tools: each tool\'s name, a one-sentence intro and a link.',
    inputSchema: { type: 'object', properties: {} },
    annotations: readOnly,
    async execute() {
      const { comparisons } = await import('./app/compare/content');
      return result({ comparisons: Object.entries(comparisons).map(([slug, c]) => ({ slug, name: c.name, intro: c.intro, url: compareUrl(slug) })) });
    },
  },
  {
    name: 'get_comparison',
    title: 'Read a comparison with another research tool',
    description: 'Return one comparison in full: a summary, the side-by-side table (aspect, the other tool, Lykeion), the discussion sections and the source the other tool\'s details come from. Get the slug from list_comparisons.',
    inputSchema: {
      type: 'object',
      properties: { slug: { type: 'string', description: 'The comparison slug, for example "elicit".' } },
      required: ['slug'],
    },
    annotations: readOnly,
    async execute(input) {
      const slug = text(input, 'slug');
      const { comparisons } = await import('./app/compare/content');
      const item = (comparisons as Record<string, (typeof comparisons)[keyof typeof comparisons]>)[slug];
      if (!item) throw new Error(`No comparison has the slug "${slug}". Use list_comparisons to find one.`);
      return result({
        slug,
        name: item.name,
        url: compareUrl(slug),
        summary: item.summary,
        table: item.rows.map(([aspect, other, lykeion]) => ({ aspect, [item.name]: other, Lykeion: lykeion })),
        sections: item.sections.map(([title, ...paragraphs]) => ({ title, paragraphs })),
        source: { label: item.sourceLabel, url: item.source },
      });
    },
  },
  {
    name: 'list_guides',
    title: 'List guides on AI agents in science',
    description: 'List the guides that answer common questions about AI agents in science: each guide\'s name, type, the question it answers, a one-sentence intro and a link.',
    inputSchema: { type: 'object', properties: {} },
    annotations: readOnly,
    async execute() {
      const { guides } = await import('./app/guides/content');
      return result({ guides: Object.entries(guides).map(([slug, g]) => ({ slug, name: g.name, kind: g.kind, question: g.question, intro: g.intro, url: guideUrl(slug) })) });
    },
  },
  {
    name: 'get_guide',
    title: 'Read a guide on AI agents in science',
    description: 'Return one guide in full: a summary, its table if it has one, the sections, the frequently asked questions and the sources with the date each was checked. Get the slug from list_guides.',
    inputSchema: {
      type: 'object',
      properties: { slug: { type: 'string', description: 'The guide slug, for example "what-is-an-ai-co-scientist".' } },
      required: ['slug'],
    },
    annotations: readOnly,
    async execute(input) {
      const slug = text(input, 'slug');
      const { guides } = await import('./app/guides/content');
      const item = (guides as Record<string, (typeof guides)[keyof typeof guides]>)[slug];
      if (!item) throw new Error(`No guide has the slug "${slug}". Use list_guides to find one.`);
      return result({
        slug,
        name: item.name,
        url: guideUrl(slug),
        summary: item.summary,
        table: 'table' in item ? { title: item.table.title, columns: item.table.head, rows: item.table.rows.map(([a, b, c]) => ({ [item.table.head[0]]: a, [item.table.head[1]]: b, [item.table.head[2]]: c })) } : null,
        sections: item.sections.map(([title, ...paragraphs]) => ({ title, paragraphs })),
        faq: item.faq.map(([question, answer]) => ({ question, answer })),
        sources: item.sources.map(s => ({ label: s.label, url: s.url, checked: s.checked, supports: s.supports })),
      });
    },
  },
  {
    name: 'list_plugins',
    title: 'List Lykeion plugins',
    description: 'List the Teams, Skills, Connectors and research apps that Lykeion agents can use. Filter by category or by words in the name, summary or creator. Returns each match with its name, tagline and link.',
    inputSchema: {
      type: 'object',
      properties: {
        tab: { type: 'string', enum: [...pluginTabs], description: 'Which list to read.' },
        category: { type: 'string', description: 'Only entries in this category, for example "Storage".' },
        q: { type: 'string', description: 'Only entries whose name, summary or creator contains this text.' },
      },
      required: ['tab'],
    },
    annotations: readOnly,
    async execute(input) {
      const tab = pluginTabs.find(t => t === input.tab);
      if (!tab) throw new Error('tab must be one of ' + pluginTabs.join(', ') + '.');
      const [{ listings }, { filterListings }] = await Promise.all([import('./app/plugins/content'), import('./app/plugins/listing')]);
      const category = typeof input.category === 'string' ? input.category : '';
      const q = typeof input.q === 'string' ? input.q : '';
      const matches = filterListings(listings(tab), q, category);
      return result({ tab, total: matches.length, plugins: matches.map(m => ({ slug: m.slug, name: m.name, tagline: m.summary, category: m.category, url: absoluteUrl(m.path) })) });
    },
  },
  {
    name: 'get_started',
    title: 'How to start with Lykeion',
    description: 'Return the links for trying Lykeion: sign in to the web app, download the desktop app, read the first-study guide, view the source code, or ask the team for a demo. Nothing is submitted or changed.',
    inputSchema: { type: 'object', properties: {} },
    annotations: readOnly,
    async execute() {
      return result({
        about: 'Lykeion is an open-source research lab where AI agents carry out scientific work and people steer it. It is open-source software under the GNU AGPL v3.',
        links: {
          sign_in: absoluteUrl('/app/#/signin'),
          download_desktop_app: absoluteUrl('/download/'),
          first_study_guide: docsUrl('quickstart'),
          documentation: absoluteUrl('/docs/'),
          source_code: githubUrl,
          book_a_demo: absoluteUrl('/contact-sales/'),
        },
      });
    },
  },
];

// The page's model context, or undefined where the browser has no WebMCP.
export function findModelContext(scope: { navigator?: unknown; document?: unknown } = globalThis): ModelContextLike | undefined {
  for (const host of [scope.navigator, scope.document]) {
    const context = (host as { modelContext?: ModelContextLike } | undefined)?.modelContext;
    if (context && typeof context.registerTool === 'function') return context;
  }
  return undefined;
}

// Registers every tool and returns a function that removes them again. Nothing here throws: a tool the browser
// refuses (for example a name that is already registered) is skipped.
export function registerWebMcpTools(context = findModelContext()): () => void {
  if (!context) return () => {};
  const controller = new AbortController();
  const registered: string[] = [];
  for (const tool of webMcpTools) {
    try {
      const pending = context.registerTool(tool, { signal: controller.signal });
      if (pending && typeof (pending as Promise<unknown>).catch === 'function') (pending as Promise<unknown>).catch(() => {});
      registered.push(tool.name);
    } catch { /* skipped */ }
  }
  return () => {
    controller.abort();
    for (const name of registered) {
      try { context.unregisterTool?.(name); } catch { /* already gone */ }
    }
  };
}
