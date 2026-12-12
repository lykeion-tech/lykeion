import { articles } from '../docs/content';
import { compareIndex, comparisons } from '../compare/content';
import { guides, guidesIndex } from '../guides/content';
import { listings, tabs } from '../plugins/content';
import { absoluteUrl, githubUrl } from '../../seo';

export const dynamic = 'force-static';

// llmstxt.org format. The docs, comparison and guide lists are generated from the same content as the pages so they
// cannot drift. Every docs article is also available as plain Markdown at /docs/<slug>/markdown/.
export function GET() {
  const docs = articles.map(a => `- [${a.title}](${absoluteUrl(`/docs/${a.slug}/markdown/`)}): ${a.description}`);
  const compare = [
    `- [${compareIndex.title}](${absoluteUrl('/compare/')}): ${compareIndex.intro}`,
    ...Object.entries(comparisons).map(([slug, c]) => `- [${c.name} vs. Lykeion](${absoluteUrl(`/compare/${slug}/`)}): ${c.intro} Updated ${c.modified}.`),
  ];
  const guideLines = [
    `- [${guidesIndex.title}](${absoluteUrl('/guides/')}): ${guidesIndex.intro}`,
    ...Object.entries(guides).map(([slug, g]) => `- [${g.title}](${absoluteUrl(`/guides/${slug}/`)}): ${g.intro} Updated ${g.modified}.`),
  ];
  const plugins = [
    ...tabs.map(tab => `- [Plugins: ${tab.label}](${absoluteUrl(tab.path)}): ${listings(tab.id).length} ${tab.noun} that Lykeion agents can use.`),
    ...listings('apps').map(app => `- [${app.name}](${absoluteUrl(app.path)}): ${app.summary.replace(/\.$/, '')}.`),
  ];
  const body = `# Lykeion

> Lykeion is an open-source research lab where AI agents carry out scientific work and people steer it. Every question becomes a study, and every claim an agent keeps cites a recorded source.

Researchers set the direction and keep the judgment. Agents carry studies forward inside a shared workspace, and evidence and outputs stay attached to the work. A study moves across four stages (Grounding, Hypotheses, Experimentation and Validation) and advances only when its gate passes: the server checks what it can verify mechanically, and Jev's review (under the owner's own key, or the lab's on the Lab plan) or the owner's approval covers the rest. Lykeion is open-source software under the GNU AGPL v3 and has a web app and a desktop app for macOS and Linux.

## Product

- [Lykeion app and website](${absoluteUrl('/')}): the research lab
- [Pricing](${absoluteUrl('/#pricing')}): hosted plans are Researcher ($0, one person), Group ($39 a month or $390 a year, up to 5 people), Lab ($79 a month or $790 a year, up to 10 people, with Jev) and Enterprise (custom)
- [Download](${absoluteUrl('/download/')}): desktop app for macOS and Linux
- [About](${absoluteUrl('/about/')}): the thinking behind Lykeion and the name
- [Contact and demo requests](${absoluteUrl('/contact-sales/')})

## Source code

- [GitHub repository](${githubUrl}): source code, issues and releases
- [README](${githubUrl}#readme): overview, how a study works and how to run Lykeion locally
- [Contributing guide](${githubUrl}/blob/main/CONTRIBUTING.md)
- [Licence (AGPL-3.0)](${githubUrl}/blob/main/LICENSE)

## For agents

- [AI Catalog](${absoluteUrl('/.well-known/ai-catalog.json')}): lists Lykeion's two MCP Server Cards. Both servers are internal: only agent runs that Lykeion starts hold a token for them.
- [Sources MCP Server Card](${absoluteUrl('/.well-known/mcp/server-card.json')}): literature and dataset search (OpenAlex, Europe PMC, arXiv, GEO) for research agent runs
- [Lab MCP Server Card](${absoluteUrl('/.well-known/mcp/lab/server-card.json')}): search and read a workspace's lab records and lessons, for Aristotle agent runs
- [sitemap.xml](${absoluteUrl('/sitemap.xml')}) and [robots.txt](${absoluteUrl('/robots.txt')}): the crawl policy allows search and AI answers, and opts out of AI training
- In a browser that supports WebMCP, the home page offers read-only tools to search and read the documentation and comparisons.

## Documentation

${docs.join('\n')}

## Comparisons

${compare.join('\n')}

## Guides

${guideLines.join('\n')}

## Plugins

${plugins.join('\n')}
`;
  return new Response(body, { headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
}
