import { readFileSync } from 'node:fs';
import { expect, it } from 'vitest';
import { GET as llms } from './llms.txt/route';

const read = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf8');
const card = JSON.parse(read('../../public/.well-known/mcp/server-card.json'));

it('names, versions and describes the server in the SEP-2127 shape', () => {
  expect(card.$schema).toBe('https://static.modelcontextprotocol.io/schemas/v1/server-card.schema.json');
  expect(card.name).toMatch(/^[a-zA-Z0-9.-]+\/[a-zA-Z0-9._-]+$/);
  expect(card.version).toMatch(/^\d+\.\d+\.\d+$/);
  expect(card.description.length).toBeGreaterThan(0);
  expect(card.description.length).toBeLessThanOrEqual(100);
  expect(card.remotes).toEqual([expect.objectContaining({ type: 'streamable-http', url: 'https://app.lykeion.tech/mcp/sources' })]);
});

it('matches the Go server: name, version, endpoint and tools', () => {
  const hosted = read('../../../../server/internal/sources/hosted.go');
  const router = read('../../../../server/internal/handler/router.go');
  const tools = [...hosted.matchAll(/mcp\.AddTool\(srv, &mcp\.Tool\{Name: "(\w+)"/g)].map(match => match[1]);
  expect(tools.length).toBeGreaterThan(0);
  expect(card.tools.map((tool: { name: string }) => tool.name).sort()).toEqual([...tools].sort());
  expect(hosted).toContain(`mcp.Implementation{Name: "${card.serverInfo.name}", Version: "${card.serverInfo.version}"}`);
  expect(card.serverInfo.version).toBe(card.version);
  expect(router).toContain(`Handle("${new URL(card.transport.endpoint).pathname}"`);
  expect(card.transport.endpoint).toBe(card.remotes[0].url);
});

it('says the endpoint needs a run token, never an open connection', () => {
  expect(card.authentication).toMatchObject({ required: true, schemes: ['bearer'] });
  expect(card.remotes[0].headers).toEqual([expect.objectContaining({ name: 'Authorization', isRequired: true, isSecret: true })]);
  for (const tool of card.tools) expect(tool.inputSchema.type).toBe('object');
});

it('is linked from llms.txt', async () => {
  expect(await llms().text()).toContain('https://app.lykeion.tech/.well-known/mcp/server-card.json');
});
