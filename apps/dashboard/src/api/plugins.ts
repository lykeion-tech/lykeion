import { computed } from 'vue';
import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { api } from './client';
import { keys } from './keys';
import { workspaceId } from './session';

export type PluginStatus = 'not_connected' | 'connected' | 'needs_reconnect';
// What the server knows about one app: only field ids that have a saved value, never the values.
export interface PluginState {
  slug: string;
  status: PluginStatus;
  server_id?: string;
  auth_kind?: 'oauth' | 'key' | 'local';
  revision?: number;
  connected_by?: string;
  connected_at?: string;
  tenant?: string;
  saved_fields?: string[];
}
export interface PluginsResponse {
  google_configured: boolean;
  plugins: PluginState[];
}

export const usePlugins = () =>
  useQuery({
    queryKey: computed(() => keys.plugins(workspaceId.value)),
    queryFn: ({ queryKey, signal }) =>
      api<PluginsResponse>('GET', '/api/plugins', undefined, undefined, {
        workspace: queryKey[1] as string,
        signal,
      }),
    enabled: computed(() => Boolean(workspaceId.value)),
  });

// A refused request carries the server's machine-readable code in its body.
export const errorCode = (e: unknown): string => {
  const body = (e as { body?: { code?: unknown } } | null)?.body;
  return typeof body?.code === 'string' ? body.code : '';
};

export function usePluginMutations() {
  const client = useQueryClient();
  async function changed<T>(request: (workspace: string) => Promise<T>): Promise<T> {
    const workspace = workspaceId.value;
    try {
      return await request(workspace);
    } finally {
      // A refusal such as stale_revision also means the list is out of date.
      await Promise.all([
        client.invalidateQueries({ queryKey: keys.plugins(workspace) }),
        client.invalidateQueries({ queryKey: keys.workspaceMCP(workspace) }),
      ]);
    }
  }
  return {
    startOAuth: (slug: string, tenant?: string) =>
      changed((workspace) =>
        api<{ authorize_url: string }>(
          'POST',
          `/api/plugins/${encodeURIComponent(slug)}/oauth/start`,
          tenant ? { tenant } : {},
          undefined,
          { workspace },
        ),
      ),
    saveCredentials: (
      slug: string,
      input: { expected_revision: number; fields: Record<string, string>; tenant?: string },
    ) =>
      changed((workspace) =>
        api<PluginState>(
          'PUT',
          `/api/plugins/${encodeURIComponent(slug)}/credentials`,
          input,
          undefined,
          { workspace },
        ),
      ),
    disconnect: (slug: string, revision: number) =>
      changed((workspace) =>
        api<void>(
          'DELETE',
          `/api/plugins/${encodeURIComponent(slug)}?revision=${revision}`,
          undefined,
          undefined,
          { workspace },
        ),
      ),
  };
}
