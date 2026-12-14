import { expect, it, vi } from 'vitest';
import { guides } from './guides/content';
import { findModelContext, registerWebMcpTools, webMcpTools, type ModelContextLike, type WebMcpTool } from '../webmcp';

function fakeContext() {
  const registered = new Map<string, WebMcpTool>();
  const context: ModelContextLike = {
    registerTool: vi.fn((tool: WebMcpTool, options?: { signal?: AbortSignal }) => {
      if (registered.has(tool.name)) throw new DOMException('duplicate', 'InvalidStateError');
      registered.set(tool.name, tool);
      options?.signal?.addEventListener('abort', () => registered.delete(tool.name));
      return Promise.resolve();
    }),
  };
  return { context, registered };
}

const tool = (name: string) => webMcpTools.find(t => t.name === name)!;
const data = async <T>(name: string, input: Record<string, unknown> = {}) => (await tool(name).execute(input)).structuredContent as T;
type Hit = { slug: string; url: string };

it('gives every tool a name, description, input schema, read-only hint and execute callback', () => {
  for (const t of webMcpTools) {
    expect(t.name).toMatch(/^[A-Za-z0-9_.-]{1,128}$/);
    expect(t.description.length).toBeGreaterThan(20);
    expect(t.inputSchema.type).toBe('object');
    expect(t.annotations).toEqual({ readOnlyHint: true });
    expect(typeof t.execute).toBe('function');
  }
  expect(new Set(webMcpTools.map(t => t.name)).size).toBe(webMcpTools.length);
});

it('registers every tool on navigator.modelContext or document.modelContext, and removes them on cleanup', () => {
  for (const host of ['navigator', 'document'] as const) {
    const { context, registered } = fakeContext();
    const stop = registerWebMcpTools(findModelContext({ [host]: { modelContext: context } }));
    expect([...registered.keys()]).toEqual(webMcpTools.map(t => t.name));
    stop();
    expect(registered.size).toBe(0);
  }
});

it('does nothing, and throws nothing, in a browser without WebMCP', () => {
  expect(findModelContext({ navigator: {}, document: {} })).toBeUndefined();
  expect(findModelContext({})).toBeUndefined();
  expect(() => registerWebMcpTools(findModelContext({ navigator: {} }))()).not.toThrow();
});

it('skips a tool the browser refuses and registers the rest', () => {
  const { context, registered } = fakeContext();
  registered.set('list_docs', tool('list_docs'));
  expect(() => registerWebMcpTools(context)).not.toThrow();
  expect(registered.size).toBe(webMcpTools.length);
});

it('searches the docs, ranking title matches first, and reads an article', async () => {
  const found = await data<{ results: Hit[] }>('search_docs', { query: 'machine', limit: 3 });
  expect(found.results.length).toBeGreaterThan(0);
  expect(found.results.length).toBeLessThanOrEqual(3);
  expect(found.results[0]).toMatchObject({ url: expect.stringMatching(/^https:\/\/app\.lykeion\.tech\/docs\/.+\/$/) });
  const article = await data<{ markdown: string }>('get_docs_article', { slug: found.results[0].slug });
  expect(article.markdown).toMatch(/^# /);
  await expect(tool('get_docs_article').execute({ slug: 'nope' })).rejects.toThrow(/list_docs/);
  await expect(tool('search_docs').execute({})).rejects.toThrow(/query/);
  expect((await data<{ articles: Hit[] }>('list_docs')).articles.length).toBeGreaterThan(5);
});

it('lists and reads comparisons', async () => {
  const list = await data<{ comparisons: Hit[] }>('list_comparisons');
  expect(list.comparisons.map((c) => c.slug)).toEqual(['claude-science', 'google-co-scientist', 'openscience', 'k-dense-byok', 'elicit', 'multica', 'uncountable', 'sapio-sciences']);
  const one = await data<{ table: object[]; source: { url: string } }>('get_comparison', { slug: 'elicit' });
  expect(one.table[0]).toHaveProperty('Lykeion');
  expect(one.source.url).toMatch(/^https:/);
  await expect(tool('get_comparison').execute({ slug: 'x' })).rejects.toThrow(/list_comparisons/);
});

it('lists and reads guides', async () => {
  const list = await data<{ guides: (Hit & { kind: string; question: string })[] }>('list_guides');
  expect(list.guides.map(g => g.slug)).toEqual(Object.keys(guides));
  expect(list.guides[0]).toMatchObject({ kind: 'Explainer', url: 'https://app.lykeion.tech/guides/what-is-an-ai-co-scientist/' });
  const one = await data<{ summary: string; table: { rows: object[] } | null; sections: { paragraphs: string[] }[]; faq: object[]; sources: { checked: string }[] }>('get_guide', { slug: 'self-hosted-ai-research-agents' });
  expect(one.summary).toBe(guides['self-hosted-ai-research-agents'].summary);
  expect(one.table?.rows.length).toBeGreaterThan(0);
  expect(one.sections.length).toBe(guides['self-hosted-ai-research-agents'].sections.length);
  expect(one.faq.length).toBeGreaterThan(0);
  expect(one.sources[0].checked).toMatch(/^\d{4}-\d{2}-\d{2}$/);
  await expect(tool('get_guide').execute({ slug: 'x' })).rejects.toThrow(/list_guides/);
});

it('lists plugins by tab, category and search words', async () => {
  const apps = await data<{ total: number; plugins: Hit[] }>('list_plugins', { tab: 'apps' });
  expect(apps.total).toBe(15);
  expect(apps.plugins[0]).toMatchObject({ slug: 'notion', url: 'https://app.lykeion.tech/plugins/apps/notion/' });
  const storage = await data<{ plugins: Hit[] }>('list_plugins', { tab: 'apps', category: 'Storage' });
  expect(storage.plugins.map(p => p.slug)).toEqual(['google-drive', 'dropbox']);
  expect((await data<{ total: number }>('list_plugins', { tab: 'skills' })).total).toBe(125);
  expect((await data<{ plugins: Hit[] }>('list_plugins', { tab: 'connectors', q: 'pubmed' })).plugins.map(p => p.slug)).toContain('pubmed');
  await expect(tool('list_plugins').execute({ tab: 'x' })).rejects.toThrow(/tab must be/);
});

it('returns the start links as text content and structured data', async () => {
  const result = await tool('get_started').execute({});
  expect(JSON.parse(result.content[0].text)).toEqual(result.structuredContent);
  expect(result.structuredContent).toMatchObject({ links: { sign_in: 'https://app.lykeion.tech/app/#/signin', source_code: 'https://github.com/lykeion-tech/lykeion' } });
});
