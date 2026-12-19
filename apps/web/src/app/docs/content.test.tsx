import { describe, expect, it } from 'vitest';
import { articles, getArticle } from './content';
import { articleContent } from './docs-shell';
import ArticlePage, { generateStaticParams as articleParams } from './[slug]/page';
import { GET, generateStaticParams as markdownParams } from './[slug]/markdown/route';
import { windowsSetupCopy } from '../../../../dashboard/src/features/machines/windows-setup-copy';

// Every string the Windows setup shows, so the guide can't drift from the app.
function strings(value: unknown): string[] {
  if (typeof value === 'string') return [value];
  return Object.values(value as object).flatMap(strings);
}

describe('documentation source and static routes', () => {
  it('has a nonempty registry with unique slugs and exact lookups', () => {
    expect(articles.length).toBeGreaterThan(0);
    expect(new Set(articles.map(article => article.slug)).size).toBe(articles.length);
    for (const article of articles) expect(getArticle(article.slug)).toBe(article);
    expect(getArticle('missing-article')).toBeUndefined();
  });
  it('generates every article and Markdown route', () => {
    const params = articles.map(({ slug }) => ({ slug }));
    expect(articleParams()).toEqual(params);
    expect(markdownParams()).toEqual(params);
  });
  it('exports the exact canonical Markdown with a text content type', async () => {
    for (const article of articles) {
      const response = await GET(new Request('https://example.com'), { params: Promise.resolve({ slug: article.slug }) });
      expect(response.headers.get('content-type')).toBe('text/markdown; charset=utf-8');
      expect(await response.text()).toBe(article.markdown);
    }
  });
  it('rejects unknown article and Markdown routes', async () => {
    const props = { params: Promise.resolve({ slug: 'missing-article' }) };
    await expect(ArticlePage(props)).rejects.toThrow('NEXT_HTTP_ERROR_FALLBACK;404');
    expect((await GET(new Request('https://example.com'), props)).status).toBe(404);
  });
  it('escapes raw HTML while rendering links and fenced code', () => {
    const html = articleContent('<script>alert(1)</script>\n\n[Welcome](/docs/welcome/)\n\n```sh\nlyk --help\n```').html;
    expect(html).not.toContain('<script>');
    expect(html).toContain('&lt;script&gt;');
    expect(html).toContain('<a href="/docs/welcome/">Welcome</a>');
    expect(html).toContain('<pre tabindex="0" role="region" aria-label="Code example"><code class="language-sh">lyk --help\n</code></pre>');
    expect(articleContent('[unsafe](javascript:alert(1))').html).not.toContain('href="javascript:');
  });
});

describe('Windows setup guide', () => {
  const guide = getArticle('windows-setup');
  it('is published at /docs/windows-setup/', () => {
    expect(guide?.title).toBe('Set up Lykeion on Windows');
    expect(articleParams()).toContainEqual({ slug: 'windows-setup' });
  });
  it('has a heading for every anchor the app and download page link to', () => {
    const ids = articleContent(guide!.markdown).headings.map(heading => heading.id);
    const anchors = [
      ...Object.values(windowsSetupCopy.states).map(state => state.anchor),
      'unsigned', 'agent-sign-in', 'files', 'updates', 'uninstall', 'it-admins',
    ];
    for (const anchor of anchors) expect(ids, anchor).toContain(anchor);
  });
  it('quotes every message of the Windows setup verbatim', () => {
    const { guide: link, ...copy } = windowsSetupCopy;
    expect(link.url).toBe('https://app.lykeion.tech/docs/windows-setup/');
    for (const text of strings(copy).filter(text => !Object.values(windowsSetupCopy.states).some(state => state.anchor === text)))
      expect(guide!.markdown, text).toContain(text);
  });
  it('gives install commands that work without sudo, and plain status lines', () => {
    for (const text of [
      'curl -fsSL https://claude.ai/install.sh | bash',
      'npm install -g --prefix ~/.local @openai/codex',
      'EACCES',
      'expected to work, not yet tested',
      "Once an agent is installed, the Machines page lists it; check that it's signed in.",
      'a Windows drive is mounted under `/mnt`',
      'Windows interop or drive mounts are on in this WSL distro, so agents could leave the sandbox. In the Lykeion app, run setup again from the Machines page; elsewhere, turn off [interop] and [automount] in /etc/wsl.conf.',
      'The same refusal applies to the Linux `lyk` CLI in any other WSL distribution',
    ]) expect(guide!.markdown, text).toContain(text);
    expect(getArticle('connect-machine')!.markdown).toContain('points Windows users to the desktop app');
  });
  it('no longer calls Windows unsupported on any page', () => {
    for (const article of articles) expect(article.markdown, article.slug).not.toContain('Native Windows agent execution is not supported');
  });
});
