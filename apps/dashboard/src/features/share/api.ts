import { computed, type Ref } from 'vue';
import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { api, ApiError } from '../../api/client';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import type { StandingItem } from '../../api/types';

export type ShareKind = 'study' | 'conversation';

export interface ShareLink {
  url: string;
  taken_at: string;
}

// Assistant text, or the titles of a group of consecutive tool calls.
export interface ShareEntry {
  type: 'text' | 'steps';
  text?: string;
  titles?: string[];
}

export interface ShareRun {
  stage: string;
  round: number;
  role: string;
  agent: string;
  status: string;
  entries: ShareEntry[];
  finding: string | null;
  hand_in_status: string | null;
  sources?: StandingItem[];
}

// A shared chat as of taken_at, as GET /api/shared/{token} answers it.
export interface ShareSnapshot {
  version: number;
  kind: ShareKind;
  title: string;
  workspace: string;
  shared_by: string;
  taken_at: string;
  runs?: ShareRun[];
  messages?: { kind: string; body: string }[];
}

export const sharedDate = (iso: string) =>
  new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });

const source = (kind: ShareKind, id: string) =>
  new URLSearchParams({ source_kind: kind, source_id: id });

// The live share of a source; null when it is not shared.
export function shareLinkQuery(ws: string, kind: ShareKind, id: string) {
  return {
    queryKey: keys.share(ws, kind, id),
    queryFn: async ({ signal }: { signal?: AbortSignal }) => {
      try {
        return await api<ShareLink>(
          'GET',
          `/api/shares?${source(kind, id)}`,
          undefined,
          undefined,
          {
            workspace: ws,
            signal,
          },
        );
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) return null;
        throw e;
      }
    },
  };
}

export function useShareLink(
  kind: Ref<ShareKind>,
  id: Ref<string>,
  enabled: Ref<boolean> = computed(() => true),
) {
  return useQuery(
    computed(() => ({
      ...shareLinkQuery(workspaceId.value, kind.value, id.value),
      enabled: !!workspaceId.value && !!id.value && enabled.value,
    })),
  );
}

export function useShareMutations() {
  const client = useQueryClient();
  return {
    // Shares the source as of now; an existing share keeps its link. The caller
    // passes the workspace it read, so a switch mid-request can't change it.
    async put(ws: string, kind: ShareKind, id: string) {
      const link = await api<ShareLink>(
        'PUT',
        '/api/shares',
        { source_kind: kind, source_id: id },
        undefined,
        { workspace: ws },
      );
      await client.invalidateQueries({ queryKey: keys.share(ws, kind, id) });
      return link;
    },
    async remove(ws: string, kind: ShareKind, id: string) {
      await api('DELETE', `/api/shares?${source(kind, id)}`, undefined, undefined, {
        workspace: ws,
      });
      await client.invalidateQueries({ queryKey: keys.share(ws, kind, id) });
    },
  };
}
