import { existsSync, readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { GET as llms } from './llms.txt/route';

const read = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf8');
const publicFile = (url: string) => `../../public${new URL(url).pathname}`;
const router = read('../../../../server/internal/handler/router.go');

// Each card and the Go file that builds its server. The test fails when a tool, name, version or route drifts.
const servers = [
  { card: 'https://app.lykeion.tech/.well-known/mcp/server-card.json', go: '../../../../server/internal/sources/hosted.go', scope: /RequireScope\(service\.ScopeRole, service\.ScopeReport, service\.ScopeCoresearch\)\)\.Handle\("\/mcp\/sources"/ },
  { card: 'https://app.lykeion.tech/.well-known/mcp/lab/server-card.json', go: '../../../../server/internal/labmemory/tools.go', scope: /RequireScope\(service\.ScopeAristotle\)\)\.Handle\("\/mcp\/lab"/ },
];
const catalog = JSON.parse(read('../../public/.well-known/ai-catalog.json'));

describe.each(servers)('$card', ({ card: url, go, scope }) => {
  const card = JSON.parse(read(publicFile(url)));
  const source = read(go);

  it('names, versions and describes the server in the SEP-2127 shape', () => {
    expect(card.$schema).toBe('https://static.modelcontextprotocol.io/schemas/v1/server-card.schema.json');
    expect(card.name).toMatch(/^tech\.lykeion\/[a-z]+$/);
    expect(card.description.length).toBeGreaterThan(0);
    expect(card.description.length).toBeLessThanOrEqual(100);
    expect(card.remotes).toEqual([expect.objectContaining({ type: 'streamable-http', url: card.transport.endpoint })]);
    expect(card._meta['tech.lykeion/ai-catalog']).toBe('https://app.lykeion.tech/.well-known/ai-catalog.json');
  });

  it('matches the Go server: name, version, endpoint, run-token auth and tools', () => {
    const tools = [...source.matchAll(/mcp\.AddTool\(srv, &mcp\.Tool\{Name: "(\w+)", Description: "([^"]+)"/g)].map(match => match[1]);
    expect(tools.length).toBeGreaterThan(0);
    expect(card.tools.map((tool: { name: string }) => tool.name).sort()).toEqual([...tools].sort());
    expect(source).toContain(`mcp.Implementation{Name: "${card.serverInfo.name}", Version: "${card.serverInfo.version}"}`);
    expect(card.version).toBe(card.serverInfo.version);
    expect(source).toContain('StreamableHTTPOptions{Stateless: true}');
    expect(new URL(card.transport.endpoint).origin).toBe('https://app.lykeion.tech');
    expect(router).toMatch(new RegExp(`AgentRunAuth\\(h\\.Store\\), middleware\\.${scope.source}`));
    expect(router).toContain(`Handle("${new URL(card.transport.endpoint).pathname}"`);
  });

  it('says the endpoint needs a run token, never an open connection', () => {
    expect(card.authentication).toMatchObject({ required: true, schemes: ['bearer'] });
    expect(card.remotes[0].headers).toEqual([expect.objectContaining({ name: 'Authorization', isRequired: true, isSecret: true })]);
    for (const tool of card.tools) expect(tool.inputSchema.type).toBe('object');
  });

  it('is listed in the AI Catalog and linked from llms.txt', async () => {
    expect(catalog.entries).toContainEqual({ identifier: `urn:air:lykeion.tech:mcp:${card.name.split('/')[1]}`, type: 'application/mcp-server-card+json', url });
    expect(await llms().text()).toContain(url);
  });
});

it('lists exactly the published cards in the AI Catalog', () => {
  expect(catalog.specVersion).toBe('1.0');
  expect(catalog.entries.map((entry: { url: string }) => entry.url).sort()).toEqual(servers.map(server => server.card).sort());
  for (const entry of catalog.entries) expect(existsSync(new URL(publicFile(entry.url), import.meta.url))).toBe(true);
});
