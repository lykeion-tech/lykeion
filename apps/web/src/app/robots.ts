import type { MetadataRoute } from 'next';
import { siteUrl } from '../seo';

export const dynamic = 'force-static';

// The dashboard (/app/) and the server's routes sit behind sign-in or are not pages. Everything else is public.
const disallow = ['/app/', '/api/', '/auth/', '/ws', '/mcp/', '/health', '/readyz'];
const aiCrawlers = ['GPTBot', 'ClaudeBot', 'PerplexityBot', 'Google-Extended'];

// A crawler with its own group ignores the `*` group, so each AI crawler repeats the rules.
export default function robots(): MetadataRoute.Robots {
  return {
    rules: [
      { userAgent: '*', allow: '/', disallow },
      ...aiCrawlers.map(userAgent => ({ userAgent, allow: '/', disallow })),
    ],
    sitemap: `${siteUrl}/sitemap.xml`,
  };
}
