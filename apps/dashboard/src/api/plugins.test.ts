import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { QueryClient } from '@tanstack/vue-query';
import { effectScope } from 'vue';
import { keys } from './keys';
import { invalidationsFor } from './realtime';
import { errorCode, usePluginMutations } from './plugins';
import { workspaceId } from './session';
import type { LykEvent } from './types';

const call = vi.fn();
vi.mock('./client', () => ({ api: (...a: unknown[]) => call(...a) }));
vi.mock('@tanstack/vue-query', async (original) => {
  const actual = await original<typeof import('@tanstack/vue-query')>();
  return { ...actual, useQueryClient: () => client };
});
let client: QueryClient;
beforeEach(() => {
  client = new QueryClient();
  workspaceId.value = 'w1';
  call.mockReset().mockResolvedValue({ authorize_url: 'https://vendor.example/a' });
});
afterEach(() => {
  workspaceId.value = '';
});

const event = (type: string): LykEvent => ({
  id: 1,
  workspace_id: 'w1',
  card_id: null,
  type,
  actor_type: 'user',
  actor_id: null,
  payload: {},
  created_at: '2026-12-12T10:00:00Z',
});

describe('plugins api', () => {
  it('keys the list under the workspace', () => {
    expect(keys.plugins('w1')).toEqual(['ws', 'w1', 'plugins']);
  });
  it('refreshes the list and the MCP server list on a plugin event', () => {
    expect(invalidationsFor('w1', event('plugin.connected'))).toEqual([
      keys.plugins('w1'),
      keys.workspaceMCP('w1'),
    ]);
    expect(invalidationsFor('w2', event('plugin.connected'))).toEqual([]);
  });
  it('reads the machine-readable code of a refusal', () => {
    expect(errorCode({ body: { code: 'name_conflict' } })).toBe('name_conflict');
    expect(errorCode(new Error('x'))).toBe('');
    expect(errorCode(null)).toBe('');
  });
  it('sends each mutation to its endpoint and refreshes both lists', async () => {
    const spy = vi.spyOn(client, 'invalidateQueries');
    const m = effectScope().run(() => usePluginMutations())!;
    await m.startOAuth('benchling', 'acme');
    expect(call).toHaveBeenLastCalledWith(
      'POST',
      '/api/plugins/benchling/oauth/start',
      { tenant: 'acme' },
      undefined,
      { workspace: 'w1' },
    );
    await m.startOAuth('notion');
    expect(call).toHaveBeenLastCalledWith(
      'POST',
      '/api/plugins/notion/oauth/start',
      {},
      undefined,
      { workspace: 'w1' },
    );
    await m.saveCredentials('wandb', { expected_revision: 2, fields: { apiKey: 'k' } });
    expect(call).toHaveBeenLastCalledWith(
      'PUT',
      '/api/plugins/wandb/credentials',
      { expected_revision: 2, fields: { apiKey: 'k' } },
      undefined,
      { workspace: 'w1' },
    );
    await m.disconnect('wandb', 3);
    expect(call).toHaveBeenLastCalledWith(
      'DELETE',
      '/api/plugins/wandb?revision=3',
      undefined,
      undefined,
      { workspace: 'w1' },
    );
    expect(spy).toHaveBeenCalledWith({ queryKey: keys.plugins('w1') });
    expect(spy).toHaveBeenCalledWith({ queryKey: keys.workspaceMCP('w1') });
  });
  it('refreshes the lists even when the server refuses', async () => {
    call.mockRejectedValue({ body: { code: 'stale_revision' } });
    const spy = vi.spyOn(client, 'invalidateQueries');
    const m = effectScope().run(() => usePluginMutations())!;
    await expect(m.disconnect('wandb', 1)).rejects.toMatchObject({
      body: { code: 'stale_revision' },
    });
    expect(spy).toHaveBeenCalledWith({ queryKey: keys.plugins('w1') });
  });
});
