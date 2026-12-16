<script setup lang="ts">
import { computed } from 'vue';
import { useQuery } from '@tanstack/vue-query';
import { api, ApiError } from '../../api/client';
import { lazyRecordedMarkdown } from '../../ui/lazy-recorded-markdown';
import { agentDisplayName } from '../../lib/agent-name';
import { columnName, studyDisplayTitle } from '../../lib/studies';
import StandingSources from '../runs/StandingSources.vue';
import { sharedDate, type ShareSnapshot } from './api';
import '../coresearch/l2.css';

const props = defineProps<{ token: string }>();
const RecordedMarkdown = lazyRecordedMarkdown();

// The reader may belong to no workspace, so the key and request carry none.
const shared = useQuery(
  computed(() => ({
    queryKey: ['shared', props.token],
    queryFn: ({ signal }: { signal?: AbortSignal }) =>
      api<ShareSnapshot>(
        'GET',
        `/api/shared/${encodeURIComponent(props.token)}`,
        undefined,
        undefined,
        { workspace: '', signal },
      ),
    enabled: !!props.token,
  })),
);
const gone = computed(
  () =>
    !props.token || (shared.error.value instanceof ApiError && shared.error.value.status === 404),
);
const snapshot = computed(() => shared.data.value);
</script>
<template>
  <main class="coresearch shared-chat">
    <p v-if="gone" class="type-body shared-notice" role="status">This link is no longer shared.</p>
    <p v-else-if="shared.isError.value" class="type-body shared-notice" role="alert">
      Could not load this chat.
      <button type="button" class="button" @click="shared.refetch()">Try again</button>
    </p>
    <p v-else-if="!snapshot" class="type-body shared-notice" role="status">Loading…</p>
    <article v-else>
      <header class="shared-header">
        <h1 class="type-title text-fg">{{ studyDisplayTitle(snapshot.title) }}</h1>
        <p class="type-meta text-fg-muted">
          Shared by {{ snapshot.shared_by }} from {{ snapshot.workspace }} ·
          {{ sharedDate(snapshot.taken_at) }}
        </p>
      </header>
      <template v-if="snapshot.kind === 'study'">
        <p v-if="!snapshot.runs?.length" class="type-body text-fg-muted">No runs yet.</p>
        <section
          v-for="(run, i) in snapshot.runs"
          :key="i"
          class="shared-run"
          :aria-label="`${columnName(run.stage)} · ${agentDisplayName(run.agent)}`"
        >
          <h2 class="type-caption text-fg-muted">
            {{ columnName(run.stage) }} · {{ agentDisplayName(run.agent) }}
          </h2>
          <template v-for="(entry, j) in run.entries" :key="j">
            <RecordedMarkdown
              v-if="entry.type === 'text'"
              class="lyk-reading"
              :content="entry.text ?? ''"
            />
            <ul v-else class="shared-steps">
              <li v-for="(title, k) in entry.titles" :key="k" class="type-small text-fg-muted">
                {{ title }}
              </li>
            </ul>
          </template>
          <p v-if="run.finding" class="type-body shared-finding">{{ run.finding }}</p>
          <StandingSources
            v-if="run.sources?.length"
            :items="run.sources"
            :column="run.stage"
            :round="run.round"
            card-id=""
            run-id=""
          />
        </section>
      </template>
      <template v-else>
        <template v-for="(message, i) in snapshot.messages" :key="i">
          <p v-if="message.kind === 'turn'" class="type-body shared-turn">{{ message.body }}</p>
          <RecordedMarkdown v-else class="lyk-reading shared-reply" :content="message.body" />
        </template>
      </template>
    </article>
  </main>
</template>
<style scoped>
.shared-chat {
  box-sizing: border-box;
  width: min(100%, 760px);
  margin: 0 auto;
  padding: 40px 20px 64px;
  overflow-wrap: anywhere;
}
.shared-notice {
  text-align: center;
  margin-top: 30vh;
}
.shared-header {
  margin-bottom: 24px;
}
.shared-header h1,
.shared-header p {
  margin: 0 0 6px;
}
.shared-run {
  padding: 16px 0;
  border-top: 1px solid var(--hairline);
}
.shared-run h2 {
  margin: 0 0 8px;
}
.shared-steps {
  margin: 6px 0;
  padding: 0;
  list-style: none;
}
.shared-finding {
  margin: 10px 0 0;
  font-weight: 600;
}
.shared-turn {
  margin: 20px 0 8px auto;
  width: fit-content;
  max-width: 85%;
  padding: 8px 12px;
  border-radius: 12px;
  border: 1px solid var(--hairline-strong);
  background: var(--surface-2);
  color: var(--ink);
  white-space: pre-wrap;
}
</style>
