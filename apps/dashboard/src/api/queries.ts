import { computed, toValue, watch, type MaybeRefOrGetter, type Ref } from 'vue';
import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { api, ApiError, uploadForm } from './client';
import { keys } from './keys';
import { workspaceId as ws } from './session';
import type {
  AgentDefinition,
  AgentStudyWork,
  LabChart,
  Laboratory,
  StorageReport,
  AnalyticsReport,
  Autoresearch,
  AutoresearchDetail,
  AutoresearchRun,
  AutoresearchRunDetail,
  ProofDetail,
  ProofRound,
  ProofRow,
  ProofVersion,
  Research,
  ResearchDetail,
  ReviewColumn,
  StandingItem,
  AgentRun,
  Card,
  Comment,
  DecisionItem,
  Invitation,
  LykEvent,
  Me,
  Member,
  Plan,
  StoreTeam,
  TeamDetail,
  RunMessage,
  Runtime,
  StudyProposal,
  StudyRecord,
  StudyReport,
  Token,
  Workspace,
} from './types';

const inWorkspace = computed(() => Boolean(ws.value));

export const useMe = () =>
  useQuery({ queryKey: keys.me, queryFn: () => api<Me>('GET', '/api/me') });
export const useWorkspaces = () =>
  useQuery({
    queryKey: keys.workspaces,
    queryFn: () => api<Workspace[]>('GET', '/api/workspaces'),
  });
export const useTokens = () =>
  useQuery({ queryKey: keys.tokens, queryFn: () => api<Token[]>('GET', '/api/tokens') });

export const useWorkspace = () =>
  useQuery({
    queryKey: computed(() => keys.workspace(ws.value)),
    queryFn: () => api<Workspace>('GET', `/api/workspaces/${ws.value}`),
    enabled: inWorkspace,
  });

// A server without plans, or with plans off, limits nothing.
export const usePlan = () =>
  useQuery({
    queryKey: computed(() => keys.plan(ws.value)),
    queryFn: async ({ queryKey, signal }): Promise<Plan | { on: false }> => {
      try {
        return await api<Plan | { on: false }>(
          'GET',
          `/api/workspaces/${queryKey[1]}/plan`,
          undefined,
          undefined,
          { signal },
        );
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) return { on: false };
        throw e;
      }
    },
    enabled: inWorkspace,
  });

function list<T>(
  key: (ws: string) => readonly unknown[],
  path: string,
  enabled: MaybeRefOrGetter<boolean> = true,
  select?: (rows: T[]) => T[],
) {
  return useQuery({
    queryKey: computed(() => key(ws.value)),
    queryFn: async () => (await api<T[] | null>('GET', path)) ?? [],
    enabled: computed(() => inWorkspace.value && toValue(enabled)),
    select,
  });
}
async function readProposals(workspace: string, signal: AbortSignal) {
  const rows: StudyProposal[] = [];
  let cursor: string | null = null;
  do {
    const query = new URLSearchParams({ limit: '100' });
    if (cursor) query.set('cursor', cursor);
    const page: { items: StudyProposal[]; next_cursor: string | null } = await api(
      'GET',
      `/api/study-proposals?${query}`,
      undefined,
      undefined,
      { workspace, signal },
    );
    rows.push(...page.items);
    cursor = page.next_cursor;
  } while (cursor);
  return rows;
}
export const useStudyProposals = () =>
  useQuery({
    queryKey: computed(() => keys.proposals(ws.value)),
    enabled: inWorkspace,
    queryFn: ({ queryKey, signal }) => readProposals(queryKey[1], signal),
  });

export const useCards = () => list<Card>(keys.cards, '/api/cards');
export const useProofs = (researchId?: MaybeRefOrGetter<string | undefined>) =>
  useQuery({
    queryKey: computed(() => [...keys.proofs(ws.value), 'list', toValue(researchId) ?? '']),
    queryFn: () => {
      const project = toValue(researchId);
      return api<ProofRow[]>(
        'GET',
        '/api/proofs' + (project ? `?research_id=${encodeURIComponent(project)}` : ''),
      );
    },
    enabled: inWorkspace,
  });
export const useProof = (id: MaybeRefOrGetter<string>) =>
  ofCard<ProofDetail>(id, keys.proof, (p) => `/api/proofs/${encodeURIComponent(p)}`);
// The rounds with a run, newest first. Below the proof's key, so that whatever
// refreshes the proof refreshes them.
export const useProofRounds = (id: MaybeRefOrGetter<string>) =>
  ofCard<{ items: ProofRound[] }>(
    id,
    (w, p) => [...keys.proof(w, p), 'runs'],
    (p) => `/api/proofs/${encodeURIComponent(p)}/runs?limit=100`,
  );
export const useProofVersions = (enabled: MaybeRefOrGetter<boolean> = true) =>
  list<ProofVersion>((w) => [...keys.proofs(w), 'versions'], '/api/proofs/versions', enabled);
export const useRuntimes = () => list<Runtime>(keys.runtimes, '/api/runtimes');
export const useMembers = () =>
  useQuery({
    queryKey: computed(() => keys.members(ws.value)),
    queryFn: () => api<Member[]>('GET', `/api/workspaces/${ws.value}/members`),
    enabled: inWorkspace,
  });
export const useInvitations = (enabled: MaybeRefOrGetter<boolean>) =>
  useQuery({
    queryKey: computed(() => keys.invitations(ws.value)),
    queryFn: () => api<Invitation[]>('GET', `/api/workspaces/${ws.value}/invitations`),
    enabled: computed(() => inWorkspace.value && toValue(enabled)),
  });
export const useDecisions = (history: MaybeRefOrGetter<boolean>) => {
  const me = useMe();
  return useQuery({
    queryKey: computed(() => [...keys.decisions(ws.value, toValue(history)), me.data.value?.id ?? '']),
    queryFn: async ({ queryKey, signal }) =>
      (await api<DecisionItem[] | null>(
        'GET',
        queryKey[3] === 'history' ? '/api/decisions?view=history' : '/api/decisions?view=open',
        undefined, undefined, { workspace: queryKey[1], signal },
      )) ?? [],
    enabled: computed(() => inWorkspace.value && !!me.data.value?.id),
  });
};
export const useDecisionCount = () => {
  const me = useMe();
  return useQuery({
    queryKey: computed(() => [...keys.decisionCount(ws.value), me.data.value?.id ?? '']),
    queryFn: ({ queryKey, signal }) => api<{ open: number; due_soon: number }>('GET', '/api/decisions/count', undefined, undefined, { workspace: queryKey[1], signal }),
    enabled: computed(() => inWorkspace.value && !!me.data.value?.id),
    gcTime: 0,
  });
};

// Reads what each sidebar page opens with as soon as the workspace is known, and
// keeps it until the workspace changes, so a page opens on its content instead of
// a loading notice. Keys and paths match the hooks above. An event only marks
// these stale: the page rereads behind what it already shows.
export function useWarmPages() {
  const client = useQueryClient();
  const me = useMe();
  function warm<T>(
    queryKey: readonly unknown[],
    queryFn: (context: { signal: AbortSignal }) => Promise<T>,
  ) {
    void client.prefetchQuery({ queryKey, queryFn, gcTime: Infinity });
  }
  function warmList(workspace: string, queryKey: readonly unknown[], path: string) {
    warm(
      queryKey,
      async ({ signal }) =>
        (await api<unknown[] | null>('GET', path, undefined, undefined, { workspace, signal })) ??
        [],
    );
  }
  watch(
    ws,
    (w) => {
      if (!w) return;
      warmList(w, [...keys.proofs(w), 'list', ''], '/api/proofs');
      warmList(w, keys.researches(w), '/api/researches');
      warmList(w, keys.members(w), `/api/workspaces/${w}/members`);
      warmList(w, keys.agents(w), agentsPath);
      warmList(w, keys.runtimes(w), '/api/runtimes');
      warmList(w, keys.teams(w), teamsPath('', ''));
      warmList(w, keys.coresearchProjects(w), '/api/coresearch/projects');
      warm(keys.proposals(w), ({ signal }) => readProposals(w, signal));
    },
    { immediate: true },
  );
  // Decisions are kept per person.
  watch(
    [ws, () => me.data.value?.id],
    ([w, id]) => {
      if (!w || !id) return;
      warmList(w, [...keys.decisions(w, false), id], '/api/decisions?view=open');
      warmList(w, [...keys.decisions(w, true), id], '/api/decisions?view=history');
    },
    { immediate: true },
  );
}

// A card's own reads; a card id of '' disables them.
function ofCard<T>(
  id: MaybeRefOrGetter<string>,
  key: (ws: string, id: string) => readonly unknown[],
  path: (id: string) => string,
) {
  return useQuery({
    queryKey: computed(() => key(ws.value, toValue(id))),
    queryFn: () => api<T>('GET', path(toValue(id))),
    enabled: computed(() => inWorkspace.value && Boolean(toValue(id))),
  });
}
export const useCard = (id: MaybeRefOrGetter<string>) =>
  ofCard<Card>(id, keys.card, (c) => `/api/cards/${c}`);
export const useCardReview = (
  id: MaybeRefOrGetter<string>,
  enabled: MaybeRefOrGetter<boolean> = true,
) =>
  useQuery({
    queryKey: computed(() => [...keys.recordsAll(ws.value, toValue(id)), 'review']),
    queryFn: async () =>
      (await api<{ columns: ReviewColumn[] }>('GET', `/api/cards/${toValue(id)}/review`)).columns,
    enabled: computed(() => inWorkspace.value && Boolean(toValue(id)) && toValue(enabled)),
  });
export const useStanding = (
  id: MaybeRefOrGetter<string>,
  column: MaybeRefOrGetter<string>,
  round: MaybeRefOrGetter<number>,
  enabled: MaybeRefOrGetter<boolean>,
) =>
  useQuery({
    queryKey: computed(() => [
      ...keys.recordsAll(ws.value, toValue(id)),
      'standing',
      toValue(column),
      toValue(round),
    ]),
    queryFn: async () =>
      (
        await api<{ items: StandingItem[] }>(
          'GET',
          `/api/cards/${toValue(id)}/standing?column=${toValue(column)}&round=${toValue(round)}`,
        )
      ).items,
    enabled: computed(() => inWorkspace.value && Boolean(toValue(id)) && toValue(enabled)),
  });
export const useStudyReport = (cardId: Ref<string | undefined>) =>
  useQuery({
    queryKey: computed(() => keys.studyReport(ws.value, cardId.value ?? '')),
    queryFn: () => api<StudyReport>('GET', `/api/cards/${cardId.value}/report`),
    enabled: computed(() => inWorkspace.value && Boolean(cardId.value)),
    // Concepts, links and Jev's checks arrive after the report; look again
    // until neither is pending.
    refetchInterval: (query) =>
      query.state.data?.extras === 'pending' || query.state.data?.checks === 'pending'
        ? 15_000
        : false,
  });
export const useComments = (id: MaybeRefOrGetter<string>) =>
  ofCard<Comment[]>(id, keys.comments, (c) => `/api/cards/${c}/comments`);
export const useCardEvents = (id: MaybeRefOrGetter<string>) =>
  useQuery({
    queryKey: computed(() => keys.events(ws.value, toValue(id))),
    queryFn: async ({ signal }) => {
      const workspace = ws.value;
      const card = toValue(id);
      const events: LykEvent[] = [];
      let after = 0;
      while (true) {
        const page =
          (await api<LykEvent[] | null>('GET', `/api/cards/${card}/events?after=${after}`)) ?? [];
        // Cancellation fences subsequent pages even when fetch has not aborted.
        if (signal.aborted || ws.value !== workspace || toValue(id) !== card)
          throw new Error('Study history read cancelled');
        events.push(...page);
        if (page.length < 500) return events;
        after = page[page.length - 1]!.id;
      }
    },
    enabled: computed(() => inWorkspace.value && Boolean(toValue(id))),
  });
// A card's runs. Each carries its latest text and last activity, which no
// event announces, so while a run is live the listing polls; this one read
// stands in for every run's message history on the study page.
export const useRuns = (id: MaybeRefOrGetter<string>) =>
  useQuery({
    queryKey: computed(() => keys.runs(ws.value, toValue(id))),
    queryFn: () => api<AgentRun[]>('GET', `/api/cards/${toValue(id)}/runs`),
    enabled: computed(() => inWorkspace.value && Boolean(toValue(id))),
    refetchInterval: (query) =>
      query.state.data?.some((r) => ['dispatched', 'running'].includes(r.status)) ? 5000 : false,
  });

// One kind's live records from every column of the study.
export const useKindRecords = (
  id: MaybeRefOrGetter<string>,
  kind: string,
  enabled: MaybeRefOrGetter<boolean> = true,
) =>
  useQuery({
    queryKey: computed(() => [...keys.recordsAll(ws.value, toValue(id)), 'kind', kind]),
    queryFn: async () =>
      (await api<StudyRecord[] | null>(
        'GET',
        `/api/cards/${toValue(id)}/records?kind=${encodeURIComponent(kind)}`,
      )) ?? [],
    enabled: computed(() => inWorkspace.value && Boolean(toValue(id)) && toValue(enabled)),
  });

// Script history includes superseded attempts. The kind-only endpoint returns
// live records, so read each stage's existing history endpoint instead.
export const useNotebookRecords = (id: MaybeRefOrGetter<string>) =>
  useQuery({
    queryKey: computed(() => [...keys.recordsAll(ws.value, toValue(id)), 'notebook']),
    queryFn: async ({ signal }) => {
      const workspace = ws.value;
      const card = toValue(id);
      const records = await Promise.all(
        ['grounding', 'hypotheses', 'experimentation', 'validation'].map(
          async (column) =>
            (await api<StudyRecord[] | null>(
              'GET',
              `/api/cards/${encodeURIComponent(card)}/records?column=${column}&all=1`,
              undefined,
              undefined,
              { workspace, signal },
            )) ?? [],
        ),
      );
      return records.flat();
    },
    enabled: computed(() => inWorkspace.value && Boolean(toValue(id))),
  });

// A run's messages, every attempt's in order, so an earlier attempt stays
// readable after a retry. The cache is keyed by the current attempt so a retry
// reads afresh. No event announces a message, so while the run is live the
// query polls; a settled run's messages never change.
export const useRunMessages = (
  run: MaybeRefOrGetter<AgentRun | undefined>,
  open: MaybeRefOrGetter<boolean>,
) => {
  const client = useQueryClient();
  const query = useQuery({
    queryKey: computed(() =>
      keys.runMessages(ws.value, toValue(run)?.id ?? '', toValue(run)?.attempt ?? 0),
    ),
    queryFn: async () => {
      const { id } = toValue(run)!;
      const messages: RunMessage[] = [];
      let last = { attempt: 0, seq: 0 };
      while (true) {
        const page = await api<RunMessage[]>(
          'GET',
          `/api/agent-runs/${id}/messages?after_attempt=${last.attempt}&after=${last.seq}`,
        );
        messages.push(...page);
        if (page.length < 500) return messages;
        last = page[page.length - 1]!;
      }
    },
    enabled: computed(() => {
      const r = toValue(run);
      return inWorkspace.value && toValue(open) && Boolean(r && r.attempt > 0);
    }),
    refetchInterval: computed(() =>
      ['dispatched', 'running'].includes(toValue(run)?.status ?? '') ? 2000 : false,
    ),
  });
  // A terminal transition can arrive before the next message poll. Discard any
  // unfinished live snapshot and read the final output for this same attempt.
  watch(
    () => {
      const r = toValue(run);
      return [ws.value, r?.id, r?.attempt, r?.status] as const;
    },
    async (current, previous, onCleanup) => {
      let active = true;
      onCleanup(() => {
        active = false;
      });
      const [workspace, id, attempt, status] = current;
      if (
        !workspace ||
        !id ||
        !attempt ||
        !toValue(open) ||
        current.slice(0, 3).some((value, i) => value !== previous[i]) ||
        !['dispatched', 'running'].includes(previous[3] ?? '') ||
        !['completed', 'failed', 'cancelled'].includes(status ?? '')
      )
        return;
      await client.cancelQueries({
        queryKey: keys.runMessages(workspace, id, attempt),
        exact: true,
      });
      const r = toValue(run);
      if (
        active &&
        ws.value === workspace &&
        r?.id === id &&
        r.attempt === attempt &&
        r.status === status &&
        toValue(open)
      ) {
        void query.refetch();
      }
    },
  );
  return query;
};

export const useResearches = () => list<Research>(keys.researches, '/api/researches');
export const useResearch = (id: MaybeRefOrGetter<string>) =>
  ofCard<ResearchDetail>(id, keys.research, (r) => `/api/researches/${r}`);
export const useAutoresearches = () => list<Autoresearch>(keys.autoresearches, '/api/autoresearch');
export const useAutoresearch = (id: MaybeRefOrGetter<string>) =>
  ofCard<AutoresearchDetail>(id, keys.autoresearch, (a) => `/api/autoresearch/${a}`);
export const useAutoresearchRuns = (id: MaybeRefOrGetter<string>) =>
  ofCard<AutoresearchRun[]>(id, keys.autoresearchRuns, (a) => `/api/autoresearch/${a}/runs`);
export const useLabChart = () =>
  useQuery({
    queryKey: computed(() => keys.labChart(ws.value)),
    queryFn: ({ signal }) => api<LabChart>('GET', '/api/lab-chart', undefined, undefined, { signal }),
    enabled: inWorkspace,
  });
export const useLaboratories = () =>
  useQuery({ queryKey: keys.laboratories, queryFn: () => api<Laboratory[]>('GET', '/api/laboratories') });
// Teams and agents are read with those the workspace turned off, which past work
// still names. A server that doesn't mark any has them all on.
const agentsPath = '/api/agents?include=turned_off';
const teamsPath = (domain: string, stage: string) =>
  `/api/teams?${new URLSearchParams({ domain, stage, include: 'turned_off' })}`;
const turnedOn = <T extends { turned_off?: boolean }>(rows: T[]) =>
  rows.filter((row) => !row.turned_off);
// The agents someone can choose. To name one in past work, use useAllAgents.
export const useAgents = () =>
  list<AgentDefinition>(keys.agents, agentsPath, true, turnedOn<AgentDefinition>);
export const useAllAgents = () => list<AgentDefinition>(keys.agents, agentsPath);
export const useAgentWork = (id: MaybeRefOrGetter<string>) =>
  ofCard<AgentStudyWork[]>(id, keys.agentWork, (agent) => `/api/agents/${agent}/work`);
export function useAgent(id: MaybeRefOrGetter<string>) {
  const client = useQueryClient();
  return useQuery({
    queryKey: computed(() => keys.agent(ws.value, toValue(id))),
    queryFn: async () => {
      const workspace = ws.value;
      const agent = toValue(id);
      try {
        return await api<AgentDefinition>('GET', `/api/agents/${agent}`);
      } catch (error) {
        if (error instanceof ApiError && [403, 404].includes(error.status)) {
          client.setQueryData(keys.agent(workspace, agent), null);
          client.setQueryData<AgentDefinition[]>(keys.agents(workspace), (old) =>
            old?.filter((a) => a.id !== agent),
          );
        }
        throw error;
      }
    },
    enabled: computed(() => inWorkspace.value && Boolean(toValue(id))),
    retry: false,
  });
}

const teamStore = (
  domain: MaybeRefOrGetter<string>,
  stage: MaybeRefOrGetter<string>,
  select?: (rows: StoreTeam[]) => StoreTeam[],
) =>
  useQuery({
    queryKey: computed(() => keys.teams(ws.value, toValue(domain), toValue(stage))),
    queryFn: async () =>
      (await api<StoreTeam[] | null>('GET', teamsPath(toValue(domain), toValue(stage)))) ?? [],
    enabled: inWorkspace,
    select,
  });
// The store: built-in Teams and the caller's own, without the ones turned off.
export const useTeams = (domain: MaybeRefOrGetter<string>, stage: MaybeRefOrGetter<string>) =>
  teamStore(domain, stage, turnedOn<StoreTeam>);
export const useAllTeams = () => teamStore('', '');

export const useTeam = (id: MaybeRefOrGetter<string>) =>
  useQuery({
    queryKey: computed(() => keys.team(ws.value, toValue(id))),
    queryFn: () => api<TeamDetail>('GET', `/api/teams/${toValue(id)}`),
    enabled: computed(() => inWorkspace.value && !!toValue(id)),
  });

// Compatibility names share exactly the same library query contracts.
export {
  useSkillLibrary,
  useSkillLibrary as useSkills,
  useSkillDetail,
  useSkillFile,
  useConnectorLibrary,
  useConnectorLibrary as useConnectors,
  useWorkspaceMCPServers,
  useRuntimeSkillRequest,
  useLibraryMutations,
} from './library';

export const useAutoresearchRun = (id: MaybeRefOrGetter<string>) =>
  useQuery({
    queryKey: computed(() => keys.autoresearchRun(ws.value, toValue(id))),
    queryFn: ({ queryKey, signal }) =>
      api<AutoresearchRunDetail>(
        'GET',
        `/api/autoresearch-runs/${encodeURIComponent(queryKey[3])}`,
        undefined,
        undefined,
        { workspace: queryKey[1], signal },
      ),
    enabled: computed(() => inWorkspace.value && Boolean(toValue(id))),
    retry: false,
  });

// Adds a Team for the caller and answers the agents it created.
export const addTeam = (id: string) => api<AgentDefinition[]>('POST', `/api/teams/${id}/add`);

export const useStorage = () => {
  const me = useMe();
  return useQuery({
    queryKey: computed(() => [...keys.storage(ws.value), me.data.value?.id ?? '']),
    queryFn: ({ queryKey, signal }) =>
      api<StorageReport>('GET', '/api/storage', undefined, undefined, {
        workspace: queryKey[1],
        signal,
      }),
    enabled: computed(() => inWorkspace.value && Boolean(me.data.value?.id)),
    refetchInterval: 30_000,
  });
};
export const useAnalytics = (
  scope: MaybeRefOrGetter<string>,
  cadence: MaybeRefOrGetter<string>,
  range: MaybeRefOrGetter<string>,
) => {
  const me = useMe();
  return useQuery({
    queryKey: computed(() => [
      ...keys.analytics(ws.value),
      me.data.value?.timezone ?? '',
      toValue(scope),
      toValue(cadence),
      toValue(range),
    ]),
    queryFn: ({ queryKey, signal }) => {
      const params = new URLSearchParams({
        scope: queryKey[4],
        cadence: queryKey[5],
        range: queryKey[6],
      });
      return api<AnalyticsReport>('GET', `/api/analytics?${params}`, undefined, undefined, {
        workspace: queryKey[1],
        signal,
      });
    },
    enabled: computed(() => inWorkspace.value && Boolean(me.data.value)),
    refetchInterval: 30_000,
  });
};
// Uploads one file for a study that does not exist yet.
export function uploadAttachment(
  file: File,
  onProgress: (fraction: number) => void,
): Promise<{ id: string; name: string; size_bytes: number }> {
  const form = new FormData();
  form.append('file', file);
  return uploadForm('/api/attachments', form, onProgress);
}
