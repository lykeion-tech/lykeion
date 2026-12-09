import { siteUrl } from './seo';

// The dashboard (/app/) and the server's routes sit behind sign-in or are not pages. Everything else is public.
const disallow = ['/app/', '/api/', '/auth/', '/ws', '/mcp/', '/health', '/readyz'];
const aiCrawlers = ['GPTBot', 'ClaudeBot', 'PerplexityBot', 'Google-Extended'];

// contentsignals.org: search (build a search index and show links and snippets), ai-input (use pages as live input
// to an AI answer), ai-train (train or fine-tune models). Lykeion is open source and wants to be found and cited,
// but does not offer its pages for model training.
export const contentSignal = 'search=yes, ai-input=yes, ai-train=no';

// Next's robots.ts cannot write a Content-Signal line, so robots.txt is built by hand. A crawler with its own
// group ignores the `*` group, so each AI crawler repeats the rules and the signal.
export function robotsTxt(): string {
  const group = (userAgent: string) => [
    `User-Agent: ${userAgent}`,
    `Content-Signal: ${contentSignal}`,
    'Allow: /',
    ...disallow.map(path => `Disallow: ${path}`),
  ].join('\n');
  return `${['*', ...aiCrawlers].map(group).join('\n\n')}\n\nSitemap: ${siteUrl}/sitemap.xml\n`;
}
