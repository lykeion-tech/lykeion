<script setup lang="ts">
import { computed, nextTick, ref } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { api } from '../../api/client';
import { keys } from '../../api/keys';
import {
  uploadAttachment,
  useAllAgents,
  useComments,
  useMe,
  useMembers,
  useProofRounds,
  useRuns,
  useRuntimes,
} from '../../api/queries';
import { workspaceId } from '../../api/session';
import type { Comment, ProofDetail } from '../../api/types';
import { useAttachments } from '../../lib/attachments';
import { transcript } from '../../lib/studies';
import { registerDraftVisit } from '../../state/resource-draft';
import Icon from '../../ui/Icon.vue';
import AgentRunCard from '../runs/AgentRunCard.vue';
import { durationLabel } from '../runs/run-timeline';
import CommentFilePicker from '../studies/CommentFilePicker.vue';
import CommentFiles from '../studies/CommentFiles.vue';
import { deliveryLine, useJustSaved } from '../studies/comment-delivery';
import { proofStageName } from './proof-status';

// Keyed by its proof: it never outlives one.
const props = defineProps<{ proof: ProofDetail }>();
const home = workspaceId.value;
const id = props.proof.id;
const client = useQueryClient();
const me = useMe();
const members = useMembers();
const agents = useAllAgents();
const runtimes = useRuntimes();
const runs = useRuns(id);
const rounds = useProofRounds(id);
const comments = useComments(id);
const reads = [
  { label: 'runs', query: runs },
  { label: 'stages', query: rounds },
  { label: 'comments', query: comments },
];

const agentRuns = computed(() =>
  [...(runs.data.value ?? [])].sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at)),
);
const states: Record<string, string> = {
  queued: 'Queued',
  dispatched: 'Working',
  running: 'Working',
  blocked: 'Needs attention',
  completed: 'Done',
  failed: 'Failed',
  cancelled: 'Cancelled',
};
// What each round is called, by its stage and number.
const roundNames = computed(() => {
  const names = new Map<string, string>();
  const times: Record<string, number> = {};
  for (const run of agentRuns.value) {
    const key = `${run.board_column} ${run.round}`;
    if (names.has(key)) continue;
    const nth = (times[run.board_column] = (times[run.board_column] ?? 0) + 1);
    const round = rounds.data.value?.items.find((r) => `${r.stage} ${r.round}` === key);
    names.set(
      key,
      [
        proofStageName(run.board_column) + (nth > 1 ? `, round ${nth}` : ''),
        round && states[round.status],
        round?.elapsed_seconds != null && durationLabel(round.elapsed_seconds * 1000),
      ]
        .filter(Boolean)
        .join(' · '),
    );
  }
  return names;
});
const entries = computed(() => {
  const answered = new Set(agentRuns.value.map((run) => run.id));
  let last = '';
  return transcript(
    (comments.data.value ?? []).filter((c) => !c.reply_run_id || !answered.has(c.reply_run_id)),
    agentRuns.value,
    [],
  ).map((entry) => {
    if (entry.kind !== 'run') return { entry, heading: '' };
    const key = `${entry.run.board_column} ${entry.run.round}`;
    const heading = key === last ? '' : roundNames.value.get(key)!;
    last = key;
    return { entry, heading };
  });
});
const loading = computed(() => reads.some((r) => r.query.isPending.value));

function name(user: string) {
  const m = members.data.value?.find((x) => x.user_id === user);
  return m ? m.name || m.email : members.data.value ? 'Former member' : '';
}
const { justSaved, saved } = useJustSaved();
const line = (c: Comment) =>
  deliveryLine(c.delivery, {
    working: agentRuns.value.some((r) => ['dispatched', 'running'].includes(r.status)),
    cancelled: c.cancelled,
    files: !!c.attachments?.length,
    justSaved: c.id === justSaved.value,
  });

const list = ref<HTMLElement>();
const text = ref('');
const files = useAttachments(uploadAttachment, 'proof');
const busy = ref(false);
const removing = ref('');
const error = ref('');
registerDraftVisit({
  dirty: () => !!text.value.trim() || files.items.value.length > 0,
  discard: () => {
    text.value = '';
    files.clear();
  },
  identity: () => `${home}:${id}:comment`,
});
const unsendable = computed(
  () =>
    busy.value ||
    files.uploading.value ||
    files.failed.value ||
    (!text.value.trim() && !files.ids.value.length),
);
async function send() {
  if (unsendable.value) return;
  const body = text.value;
  busy.value = true;
  error.value = '';
  try {
    const made = await api<Comment>(
      'POST',
      `/api/cards/${id}/comments`,
      {
        body: body.trim(),
        ...(files.ids.value.length ? { attachment_ids: [...files.ids.value] } : {}),
      },
      undefined,
      { workspace: home },
    );
    files.clear();
    if (text.value === body) text.value = '';
    await client.invalidateQueries({ queryKey: keys.comments(home, id) });
    saved(made?.id);
    await nextTick();
    list.value?.scrollTo?.({ top: list.value.scrollHeight });
  } catch (e) {
    error.value = (e as Error).message;
  } finally {
    busy.value = false;
  }
}
async function remove(comment: string) {
  if (removing.value) return;
  removing.value = comment;
  error.value = '';
  try {
    await api('DELETE', `/api/cards/${id}/comments/${comment}`, undefined, undefined, {
      workspace: home,
    });
    await client.invalidateQueries({ queryKey: keys.comments(home, id) });
  } catch (e) {
    error.value = (e as Error).message;
  } finally {
    removing.value = '';
  }
}
</script>
<template>
  <div class="proof-activity">
    <div ref="list" class="activity-list">
      <template v-for="read in reads" :key="read.label">
        <p v-if="read.query.error.value" class="inline-error" role="alert">
          {{ read.query.error.value.message }}
          <button class="text-button" @click="read.query.refetch()">Retry {{ read.label }}</button>
        </p>
      </template>
      <p v-if="loading" class="activity-note" role="status">Loading activity…</p>
      <p v-else-if="!entries.length" class="activity-note">No activity yet.</p>
      <template
        v-for="{ entry, heading } in entries"
        :key="
          entry.kind === 'run' ? entry.run.id : entry.kind === 'comment' ? entry.comment.id : ''
        "
      >
        <h3 v-if="heading">{{ heading }}</h3>
        <AgentRunCard
          v-if="entry.kind === 'run'"
          :run="entry.run"
          :agent="agents.data.value?.find((a) => a.id === entry.run.agent_id) ?? null"
          :study="proof.title"
          :position="agentRuns.indexOf(entry.run) + 1"
          :runtime="runtimes.data.value?.find((r) => r.id === entry.run.runtime_id)"
          :study-id="id"
          :author-initial="me.data.value ? name(me.data.value.id)[0] : '?'"
          :author-id="me.data.value?.id"
          :cancelling-comment="removing"
          :replies="(comments.data.value ?? []).filter((c) => c.reply_run_id === entry.run.id)"
          :reply-composer="false"
          @cancel-comment="remove"
        />
        <article v-else-if="entry.kind === 'comment'" class="activity-comment">
          <strong>{{ name(entry.comment.author_id) }}</strong>
          <p v-if="entry.comment.body">{{ entry.comment.body }}</p>
          <CommentFiles :comment="entry.comment" :study-id="id" />
          <small v-if="line(entry.comment)">{{ line(entry.comment) }}</small>
        </article>
      </template>
    </div>
    <form v-if="!['stopped', 'not_settled'].includes(proof.status)" @submit.prevent="send">
      <p v-if="error" class="inline-error" role="alert">{{ error }}</p>
      <textarea
        v-model="text"
        rows="2"
        placeholder="Leave a comment…"
        aria-label="Comment"
        @keydown.meta.enter.prevent="send"
        @keydown.ctrl.enter.prevent="send"
      />
      <footer>
        <CommentFilePicker
          :items="files.items.value"
          :error="files.error.value"
          :disabled="busy"
          @pick="files.add"
          @remove="files.remove"
        />
        <button class="round-send" type="submit" aria-label="Send" :disabled="unsendable">
          <Icon name="up" :size="16" />
        </button>
      </footer>
    </form>
  </div>
</template>
<style scoped>
.proof-activity {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-height: 0;
  font-size: 14px;
  line-height: 1.5;
}
.activity-list {
  flex: 1;
  min-height: 0;
  padding: 16px;
  overflow: auto;
}
/* Room for Aristotle's button below the last line, or below the comment box. */
.activity-list:last-child {
  padding-bottom: 80px;
}
.activity-list h3 {
  margin: 20px 0 8px;
  color: var(--muted);
  font-size: 13px;
  font-weight: 500;
}
.activity-list h3:first-child {
  margin-top: 0;
}
.activity-note,
.activity-comment small {
  color: var(--muted);
  font-size: 13px;
}
.activity-comment {
  margin: 16px 0;
}
.activity-comment strong {
  font-weight: 500;
}
.activity-comment p {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.activity-comment small {
  display: block;
  margin-top: 4px;
}
form {
  flex: none;
  margin: 0 16px 80px;
  padding: 8px 12px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--input);
}
form .inline-error {
  margin: 0 0 8px;
}
textarea {
  display: block;
  width: 100%;
  padding: 0;
  border: 0;
  background: none;
  outline: none;
  resize: none;
  font-size: 14px;
  line-height: 22px;
}
form:focus-within {
  border-color: var(--focus-ring-field);
}
footer {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 12px;
}
.round-send {
  flex: none;
  width: 26px;
  height: 26px;
  padding: 0;
}
.round-send:disabled {
  opacity: 0.5;
}
</style>
