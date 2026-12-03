import { computed, toValue, type MaybeRefOrGetter } from 'vue';
import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { api } from '../../api/client';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import type { Runtime, RuntimeModel, RunMessage } from '../../api/types';
import type {
  ChatRow,
  Cli,
  ProjectRow,
  MessageRow,
  ProjectMember,
  FileRow,
  CellRow,
  EnvironmentRow,
  FileVersion,
  RecordedRun,
  RecordedRunDetail,
} from './types';
export { keys };
export const projectPath = (id: string) => `/api/coresearch/projects/${encodeURIComponent(id)}`;
export const chatPath = (id: string, chat: string) =>
  `${projectPath(id)}/chats/${encodeURIComponent(chat)}`;
export function useCoresearchProjects() {
  return useQuery({
    queryKey: computed(() => keys.coresearchProjects(workspaceId.value)),
    enabled: computed(() => !!workspaceId.value),
    queryFn: async ({ signal }) =>
      (await api<ProjectRow[] | null>('GET', '/api/coresearch/projects', undefined, undefined, {
        signal,
        workspace: workspaceId.value,
      })) ?? [],
  });
}
export function useCoresearchProject(id: MaybeRefOrGetter<string>) {
  return useQuery({
    queryKey: computed(() => keys.coresearchProject(workspaceId.value, toValue(id))),
    enabled: computed(() => !!workspaceId.value && !!toValue(id)),
    queryFn: ({ signal }) =>
      api<ProjectRow>('GET', projectPath(toValue(id)), undefined, undefined, {
        signal,
        workspace: workspaceId.value,
      }),
  });
}
export function useCoresearchChats(id: MaybeRefOrGetter<string>) {
  return useQuery({
    queryKey: computed(() => keys.coresearchChats(workspaceId.value, toValue(id))),
    enabled: computed(() => !!workspaceId.value && !!toValue(id)),
    queryFn: async ({ signal }) =>
      (await api<ChatRow[] | null>(
        'GET',
        `${projectPath(toValue(id))}/chats`,
        undefined,
        undefined,
        { signal, workspace: workspaceId.value },
      )) ?? [],
  });
}
export function ownOnlineClis(runtimes: Runtime[], user: string | undefined): Cli[] {
  if (!user) return [];
  return [
    ...new Set(
      runtimes
        .filter((r) => r.owner_id === user && r.status === 'online' && !r.unhealthy_reason)
        .map((r) => r.harness)
        .filter((cli): cli is Cli => cli === 'claude' || cli === 'codex'),
    ),
  ];
}
// The model menu for a harness: its default first, then the runtime's models.
export function modelChoices(harness: string, models: readonly RuntimeModel[]): RuntimeModel[] {
  if (harness === 'claude')
    return [
      { value: '', label: 'Default (Recommended)' },
      ...models.filter((model) => model.value !== '' && model.value !== 'default'),
    ];
  return models.some((model) => model.value === '') ? [...models] : [{ value: '', label: 'Default' }, ...models];
}
export function useCoresearchMembers(id: MaybeRefOrGetter<string>) {
  return useQuery({
    queryKey: computed(() => keys.coresearchMembers(workspaceId.value, toValue(id))),
    enabled: computed(() => !!workspaceId.value && !!toValue(id)),
    queryFn: async ({ signal }) =>
      (await api<ProjectMember[] | null>(
        'GET',
        `${projectPath(toValue(id))}/members`,
        undefined,
        undefined,
        { signal, workspace: workspaceId.value },
      )) ?? [],
  });
}
export function useCoresearchFiles(id: MaybeRefOrGetter<string>) {
  return useQuery({
    queryKey: computed(() => keys.coresearchFiles(workspaceId.value, toValue(id))),
    enabled: computed(() => !!workspaceId.value && !!toValue(id)),
    queryFn: async ({ signal }) =>
      (await api<FileRow[] | null>(
        'GET',
        `${projectPath(toValue(id))}/files`,
        undefined,
        undefined,
        { signal, workspace: workspaceId.value },
      )) ?? [],
  });
}
export function useCoresearchMessages(
  id: MaybeRefOrGetter<string>,
  chat: MaybeRefOrGetter<string>,
) {
  return useQuery({
    queryKey: computed(() =>
      keys.coresearchMessages(workspaceId.value, toValue(id), toValue(chat)),
    ),
    enabled: computed(() => !!workspaceId.value && !!toValue(id) && !!toValue(chat)),
    queryFn: async ({ signal }) =>
      (await api<MessageRow[] | null>(
        'GET',
        `${chatPath(toValue(id), toValue(chat))}/messages`,
        undefined,
        undefined,
        { signal, workspace: workspaceId.value },
      )) ?? [],
    refetchInterval: (query) =>
      query.state.data?.some((m) => isActiveTurn(m.status)) ? 1500 : false,
  });
}
export const isActiveTurn = (status: string | null | undefined) =>
  ['queued', 'dispatched', 'running'].includes(status ?? '');
export function useCoresearchSteps(
  id: MaybeRefOrGetter<string>,
  chat: MaybeRefOrGetter<string>,
  run: MaybeRefOrGetter<string>,
  active: MaybeRefOrGetter<boolean>,
) {
  return useQuery({
    queryKey: computed(() =>
      keys.coresearchSteps(workspaceId.value, toValue(id), toValue(chat), toValue(run)),
    ),
    enabled: computed(
      () => !!workspaceId.value && !!toValue(id) && !!toValue(chat) && !!toValue(run),
    ),
    queryFn: async ({ signal }) =>
      (await api<RunMessage[] | null>(
        'GET',
        `${chatPath(toValue(id), toValue(chat))}/turns/${encodeURIComponent(toValue(run))}/steps`,
        undefined,
        undefined,
        { signal, workspace: workspaceId.value },
      )) ?? [],
    refetchInterval: computed(() => (toValue(active) ? 1000 : false)),
  });
}
export function useCoresearchCells(id: MaybeRefOrGetter<string>, chat: MaybeRefOrGetter<string>) {
  return useQuery({
    queryKey: computed(() => keys.coresearchCells(workspaceId.value, toValue(id), toValue(chat))),
    enabled: computed(() => !!workspaceId.value && !!toValue(id) && !!toValue(chat)),
    queryFn: async ({ signal }) =>
      (await api<CellRow[] | null>(
        'GET',
        `${chatPath(toValue(id), toValue(chat))}/cells`,
        undefined,
        undefined,
        { signal, workspace: workspaceId.value },
      )) ?? [],
    refetchInterval: 1500,
  });
}
export function useCoresearchEnvironment(id: MaybeRefOrGetter<string>) {
  return useQuery({
    queryKey: computed(() => keys.coresearchEnvironment(workspaceId.value, toValue(id))),
    enabled: computed(() => !!workspaceId.value && !!toValue(id)),
    queryFn: ({ signal }) =>
      api<EnvironmentRow>('GET', `${projectPath(toValue(id))}/environment`, undefined, undefined, {
        signal,
        workspace: workspaceId.value,
      }),
    refetchInterval: 1500,
  });
}

export const filePath = (project: string, file: string) =>
  `${projectPath(project)}/files/${encodeURIComponent(file)}`;
export function useCoresearchVersions(
  id: MaybeRefOrGetter<string>,
  file: MaybeRefOrGetter<string>,
) {
  return useQuery({
    queryKey: computed(() =>
      keys.coresearchVersions(workspaceId.value, toValue(id), toValue(file)),
    ),
    enabled: computed(() => !!workspaceId.value && !!toValue(id) && !!toValue(file)),
    queryFn: async ({ signal }) =>
      (await api<FileVersion[] | null>(
        'GET',
        `${filePath(toValue(id), toValue(file))}/versions`,
        undefined,
        undefined,
        { signal, workspace: workspaceId.value },
      )) ?? [],
  });
}
export function useCoresearchContent(
  id: MaybeRefOrGetter<string>,
  file: MaybeRefOrGetter<string>,
  n: MaybeRefOrGetter<number>,
  maxBytes: MaybeRefOrGetter<number> = 32 * 1024 * 1024,
) {
  return useQuery({
    queryKey: computed(() => {
      const key = keys.coresearchContent(workspaceId.value, toValue(id), toValue(file), toValue(n));
      const limit = toValue(maxBytes);
      return limit === 32 * 1024 * 1024 ? key : ([...key, 'maxBytes', limit] as const);
    }),
    enabled: computed(
      () => !!workspaceId.value && !!toValue(id) && !!toValue(file) && toValue(n) > 0,
    ),
    staleTime: Infinity,
    queryFn: ({ signal, queryKey }) =>
      api<Blob>(
        'GET',
        `${filePath(queryKey[3], queryKey[5])}/versions/${queryKey[6]}/content`,
        undefined,
        undefined,
        {
          signal,
          workspace: queryKey[1],
          response: 'blob',
          maxBytes: queryKey.length === 7 ? 32 * 1024 * 1024 : queryKey[8],
        },
      ),
  });
}
export function useCoresearchRuns(id: MaybeRefOrGetter<string>) {
  return useQuery({
    queryKey: computed(() => keys.coresearchRuns(workspaceId.value, toValue(id))),
    enabled: computed(() => !!workspaceId.value && !!toValue(id)),
    queryFn: async ({ signal }) =>
      (await api<RecordedRun[] | null>(
        'GET',
        `${projectPath(toValue(id))}/runs`,
        undefined,
        undefined,
        { signal, workspace: workspaceId.value },
      )) ?? [],
    refetchInterval: (q) =>
      q.state.data?.some((r) => ['queued', 'running'].includes(r.status)) ? 1500 : false,
  });
}
export function useCoresearchRun(id: MaybeRefOrGetter<string>, key: MaybeRefOrGetter<string>) {
  return useQuery({
    queryKey: computed(() => keys.coresearchRun(workspaceId.value, toValue(id), toValue(key))),
    enabled: computed(() => !!workspaceId.value && !!toValue(id) && !!toValue(key)),
    queryFn: ({ signal }) =>
      api<RecordedRunDetail>(
        'GET',
        `${projectPath(toValue(id))}/runs/${encodeURIComponent(toValue(key))}`,
        undefined,
        undefined,
        { signal, workspace: workspaceId.value },
      ),
    refetchInterval: (q) =>
      ['queued', 'running'].includes(q.state.data?.status ?? '') ? 1500 : false,
  });
}
export function useProducingTurn(id: MaybeRefOrGetter<string>, run: MaybeRefOrGetter<string>) {
  const client = useQueryClient();
  return useQuery({
    queryKey: computed(() =>
      keys.coresearchProducingTurn(workspaceId.value, toValue(id), toValue(run)),
    ),
    enabled: computed(() => !!workspaceId.value && !!toValue(id) && !!toValue(run)),
    queryFn: async ({ signal }) => {
      const ws = workspaceId.value,
        project = toValue(id),
        target = toValue(run);
      const chats = await client.fetchQuery({
        queryKey: keys.coresearchChats(ws, project),
        staleTime: 30_000,
        queryFn: () =>
          api<ChatRow[]>('GET', `${projectPath(project)}/chats`, undefined, undefined, {
            signal,
            workspace: ws,
          }),
      });
      // Sequential scheduling bounds concurrent requests to one and stops at the exact turn.
      for (const chat of chats ?? []) {
        signal.throwIfAborted();
        try {
          const messages = await client.fetchQuery({
            queryKey: keys.coresearchMessages(ws, project, chat.id),
            staleTime: 30_000,
            queryFn: () =>
              api<MessageRow[]>(
                'GET',
                `${chatPath(project, chat.id)}/messages`,
                undefined,
                undefined,
                { signal, workspace: ws },
              ),
          });
          const turn = messages?.find((m) => m.kind === 'turn' && m.agent_run_id === target);
          if (turn)
            return {
              turn,
              replies: messages.filter((m) => m.agent_run_id === target && m.id !== turn.id),
            };
        } catch (error) {
          if (signal.aborted) throw error;
        }
      }
      return null;
    },
    staleTime: 30_000,
  });
}
