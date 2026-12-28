<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { api, ApiError, downloadFile } from '../../api/client';
import { keys } from '../../api/keys';
import { useMe, useProof, useRunMessages, useRuns, useWorkspace } from '../../api/queries';
import { workspaceId } from '../../api/session';
import type { DecisionItem, ProofDetail } from '../../api/types';
import { formatSize } from '../../lib/attachments';
import { stopReason, studyNumber, whoAnswers } from '../../lib/studies';
import { confirmDiscard, guardResourceDrafts } from '../../state/resource-draft';
import Icon from '../../ui/Icon.vue';
import Modal from '../../ui/Modal.vue';
import SurfacePane from '../../ui/SurfacePane.vue';
import { isRefusal, useDecide } from '../decisions/decide';
import InlineRename from '../coresearch/cowrite/InlineRename.vue';
import ProofActivity from './ProofActivity.vue';
import ProofApproval from './ProofApproval.vue';
import ProofPairs from './ProofPairs.vue';
import ProofResult from './ProofResult.vue';
import ProofStages from './ProofStages.vue';
import ProofStatus from './ProofStatus.vue';
import { asksThis, recheckNotice, rowGroups } from './proof-status';

const props = defineProps<{ id: string }>();
const client = useQueryClient();
const me = useMe();
const workspace = useWorkspace();
const proof = useProof(() => props.id);
const missing = computed(
  () => proof.error.value instanceof ApiError && proof.error.value.status === 404,
);
const number = computed(() =>
  proof.data.value ? studyNumber(workspace.data.value, proof.data.value) : '',
);
const viewer = computed(() => me.data.value?.id ?? '');
// A file attached when the proof was created downloads as a study's files do.
const downloadAttachment = (file: string) =>
  downloadFile(
    `/api/cards/${encodeURIComponent(props.id)}/attachments/${encodeURIComponent(file)}`,
    workspaceId.value,
  );

const ended = computed(
  () =>
    proof.data.value?.stage === 'done' ||
    ['proved', 'disproved', 'not_settled', 'stopped'].includes(proof.data.value?.status ?? ''),
);
// The server refuses a change in Background and after the end. A statement that
// waits for approval has its own Ask for changes.
const canChange = computed(
  () =>
    !!proof.data.value?.may_approve &&
    !ended.value &&
    proof.data.value.stage !== 'grounding' &&
    proof.data.value.status !== 'approval',
);

const runs = useRuns(() => props.id);
const active = computed(() =>
  runs.data.value?.filter((r) => ['dispatched', 'running'].includes(r.status)).at(-1),
);
// After a person stops the lead, only a new message restarts its stage (the
// server's followUp). A run that lost its machine names a reason, and waits for one.
const stopped = computed(() => {
  const lead = runs.data.value?.filter((r) => ['leader', 'agent'].includes(r.role)).at(-1);
  return (
    lead?.status === 'cancelled' &&
    !lead.cancel_reason &&
    lead.board_column === proof.data.value?.stage
  );
});
// Setup comes before an agent says anything, so nothing is read after that.
const messages = useRunMessages(active, () => !!active.value && !active.value.latest_text);
const setup = computed(() => {
  const last = active.value && messages.data.value?.at(-1)?.content;
  const said = last as { type?: unknown; message?: unknown } | null | undefined;
  return said?.type === 'lean_setup' && typeof said.message === 'string' ? said.message : '';
});

function situation(p: ProofDetail): string {
  const who = p.assignee?.name ? `${p.assignee.name} is` : 'Agents are';
  if (['background', 'statement', 'proving', 'rechecking'].includes(p.status)) {
    if (setup.value) return setup.value;
    if (!active.value && runs.data.value?.some((r) => r.status === 'queued'))
      return 'Queued. Work starts when a machine takes it.';
    if (!active.value && p.status !== 'rechecking' && stopped.value)
      return 'Its last run was stopped. Send a message in Activity to go on.';
    if (!active.value && p.status !== 'rechecking')
      return runs.data.value ? 'No agent is working on this proof right now.' : '';
  }
  switch (p.status) {
    case 'background':
      return `${who} looking for related work in Mathlib and the literature.`;
    case 'statement':
      return `${who} writing the statement in Lean. ${p.may_approve ? 'You approve' : `${p.owner_name} approves`} it before proof work starts.`;
    case 'approval':
      if (!asksThis(p)) return 'This statement was checked again after its approval was asked for.';
      return p.may_approve
        ? 'This statement waits for your approval.'
        : `This statement waits for approval by ${p.owner_name}.`;
    case 'proving':
      return `${who} working on the proof.${p.steps.length || p.refused ? '' : ' Steps appear after the first check.'}`;
    case 'rechecking':
      return 'The proof is being checked again from scratch against the approved statement. This can take up to 60 minutes.';
    case 'parked':
      return p.may_approve
        ? 'This proof is parked. Agents go on once you tell them how.'
        : `This proof is parked until ${p.owner_name} goes on with it.`;
    case 'waiting':
      return (
        p.waiting ||
        p.open_decision?.text ||
        'This proof is waiting, and no reason was given. Activity shows its latest work.'
      );
  }
  return 'Update Lykeion to see where this proof stands.';
}
const now = computed(() => (proof.data.value ? situation(proof.data.value) : ''));
const decision = computed(() => (ended.value ? null : proof.data.value?.open_decision));
const draft = computed(() => (proof.data.value?.approval ? null : proof.data.value?.check));
// Once it was stopped, only what explains the older steps still on the page. One
// that isn't settled shows what the agents say, and nothing of Lean's.
const refused = computed(() => {
  const p = proof.data.value;
  if (!p || p.status === 'not_settled') return null;
  return !ended.value || p.steps.length ? p.refused : null;
});
const groups = computed(() =>
  proof.data.value ? rowGroups(proof.data.value, viewer.value, !!active.value) : [],
);
const recheckSays = computed(() => (proof.data.value ? recheckNotice(proof.data.value) : ''));
const recheckRaw = computed(() => {
  const r = proof.data.value?.recheck;
  return [r?.reason, r?.messages].filter(Boolean).join('\n');
});

const busy = ref(false);
const error = ref('');
const { busy: answering, decide } = useDecide();
const held = computed(() => busy.value || answering.value);
const renaming = ref(false);
const renameError = ref('');
const saving = ref(false); // a new title, which holds up no other control
const titleField = ref('');
let titleBefore = '';
const heading = ref<HTMLElement>();
const pane = ref(false);
const paneFocused = ref(false);
const dialogs = {
  // The answer to the Decision that asks for approval.
  redo: {
    title: 'Ask for changes',
    label: 'What should change?',
    submit: 'Ask for changes',
    path: null,
  },
  change: {
    title: 'Change the statement',
    label: 'What should change?',
    submit: 'Change the statement',
    path: (id: string) => `/api/proofs/${id}/statement/change`,
  },
  resume: {
    title: 'Go on with this proof',
    label: 'What should agents do next?',
    submit: 'Go on',
    path: (id: string) => `/api/cards/${id}/redo`,
  },
};
const dialog = ref<keyof typeof dialogs | ''>('');
const note = ref('');
const noteError = ref('');
let visit = 0;
watch(
  [workspaceId, () => props.id],
  () => {
    visit++;
    busy.value =
      answering.value =
      saving.value =
      renaming.value =
      pane.value =
      paneFocused.value =
        false;
    error.value = renameError.value = noteError.value = note.value = dialog.value = '';
  },
  { flush: 'sync' },
);

// Sends one change and reloads what it touches; answers why it was refused.
async function send(
  method: string,
  path: string,
  body: unknown,
  flag = busy,
): Promise<string | undefined> {
  const own = visit;
  const home = workspaceId.value;
  const id = props.id;
  flag.value = true;
  let failure = '';
  try {
    await api(method, path, body, undefined, { workspace: home });
  } catch (e) {
    failure = (e as Error).message;
  }
  for (const queryKey of [
    keys.proof(home, id),
    keys.proofs(home),
    keys.card(home, id),
    keys.decisionsAll(home),
    keys.decisionCount(home),
  ])
    void client.invalidateQueries({ queryKey });
  if (own !== visit) return undefined; // another proof is open by now
  flag.value = false;
  return failure;
}

async function rename(title: string) {
  renameError.value = '';
  await closeRename();
  // An agent may have named the proof since, which an untouched field leaves be.
  if (title === titleBefore) return;
  const key = keys.proof(workspaceId.value, props.id);
  const path = `/api/cards/${props.id}/properties`;
  const failure = await send('PATCH', path, { title }, saving);
  if (failure === '') client.setQueryData<ProofDetail>(key, (p) => p && { ...p, title });
  else if (failure) {
    renameError.value = failure;
    titleField.value = title;
    await openRename(!!heading.value?.contains(document.activeElement));
  }
}
async function startRename() {
  if (saving.value) return;
  titleBefore = titleField.value = proof.data.value!.title;
  await openRename(true);
}
async function openRename(focus: boolean) {
  renaming.value = true;
  await nextTick();
  if (focus) heading.value?.querySelector('input')?.focus();
}
async function cancelRename() {
  renameError.value = '';
  await closeRename();
}
async function closeRename() {
  // Focus goes back only from the field itself, not from wherever a click took it.
  const inside = heading.value?.contains(document.activeElement);
  renaming.value = false;
  await nextTick();
  if (inside) heading.value?.querySelector('button')?.focus();
}

async function stop() {
  if (held.value) return;
  if (!confirm(`Stop ${number.value}? A stopped proof can’t be started again.`)) return;
  const own = visit;
  const home = workspaceId.value;
  const id = props.id;
  busy.value = true;
  error.value = '';
  let stopped = false;
  let failure = '';
  try {
    const card = await api<{ state?: string }>(
      'POST',
      `/api/cards/${id}/stop`,
      { reason: stopReason('') },
      undefined,
      { workspace: home },
    );
    stopped = card?.state === 'stopped';
  } catch (e) {
    failure = (e as Error).message;
  }
  // The runs say whether the last run was cancelled, which decides the page's
  // words, so they are read again with the proof.
  await Promise.all(
    [
      keys.proof(home, id),
      keys.proofs(home),
      keys.card(home, id),
      keys.runs(home, id),
      keys.decisionsAll(home),
      keys.decisionCount(home),
    ].map((queryKey) => client.invalidateQueries({ queryKey })),
  );
  // A stopped proof can't go on, so the page says Stopped even when the read
  // that follows still answers with the proof as it was.
  if (stopped)
    client.setQueryData<ProofDetail>(keys.proof(home, id), (p) =>
      p && p.status !== 'stopped' ? { ...p, status: 'stopped', stage: 'done' } : p,
    );
  if (own !== visit) return;
  if (failure) error.value = failure;
  busy.value = false;
}

type Asked = { item: DecisionItem; sha?: string };
const asked = (): Asked | undefined => {
  const p = proof.data.value;
  return p?.status === 'approval' && p.open_decision
    ? { item: p.open_decision, sha: p.check?.statement_sha256 }
    : undefined;
};
// Answers what was asked about the statement this person read; as send does,
// it answers why that failed.
async function answer(about: Asked, option: 'approve' | 'redo', guidance?: string) {
  const own = visit;
  const home = workspaceId.value;
  const failure = await decide(about.item, option, guidance);
  if (own !== visit) return undefined;
  if (!failure) return '';
  const open = () => asked()?.item.id === about.item.id;
  // The question still stands, or couldn't be read again.
  if (isRefusal(failure) || proof.error.value || open()) return failure.message;
  // An earlier try may have been taken though its response was lost.
  const approved = () => {
    const a = proof.data.value?.approval;
    return a?.statement_sha256 === about.sha ? a : undefined;
  };
  const already = 'You already approved this statement.';
  if (option === 'approve' && approved()?.approved_by === viewer.value) return already;
  const past = await api<DecisionItem[]>(
    'GET',
    '/api/decisions?view=history',
    undefined,
    undefined,
    { workspace: home },
  ).catch(() => []);
  if (own !== visit) return undefined;
  const item = past.find((d) => d.id === about.item.id);
  if (!item) return 'This question is no longer open.';
  if (item.status === 'decided') {
    const mine = item.decided_by === viewer.value && item.chosen_option === option;
    if (mine && option === 'approve') return already;
    if (mine && item.guidance === guidance) return '';
    if (option === 'redo') return 'This question was already answered.';
  }
  const unused = `so your ${option === 'approve' ? 'approval' : 'note'} wasn’t used.`;
  if (proof.data.value?.check?.statement_sha256 !== about.sha)
    return `The statement changed, ${unused}`;
  if (approved()) return `The statement was already approved, ${unused}`;
  if (asked()) return `You were asked again about the same statement, ${unused}`;
  return `The statement no longer waits for an answer, ${unused}`;
}
async function approve() {
  const about = asked();
  if (held.value || !about) return;
  error.value = '';
  error.value = (await answer(about, 'approve')) || error.value;
}
let noteAbout: Asked | undefined; // the question the note answers

function openDialog(kind: keyof typeof dialogs) {
  note.value = noteError.value = '';
  noteAbout = asked();
  dialog.value = kind;
}
async function submitNote() {
  const guidance = note.value.trim();
  if (!dialog.value || held.value || !guidance) return;
  noteError.value = '';
  const { path } = dialogs[dialog.value];
  const about = noteAbout;
  let failure: string | undefined;
  if (path) failure = await send('POST', path(props.id), { guidance });
  else if (about) failure = await answer(about, 'redo', guidance);
  if (failure === '') dialog.value = '';
  else if (failure) {
    noteError.value = failure;
    const next = asked();
    if (about && next && next.item.id !== about.item.id) {
      noteAbout = next;
      noteError.value += ' Send it again if it still applies.';
    }
  }
}
const mayCloseDialog = async () => !held.value && (!note.value.trim() || (await confirmDiscard()));

async function togglePane(open: boolean) {
  // A comment being written lives in the pane.
  if (open || (await guardResourceDrafts())) pane.value = open;
}
</script>
<template>
  <p v-if="missing" class="center-empty" role="alert">This proof isn’t available.</p>
  <p v-else-if="!proof.data.value && proof.error.value" class="inline-error" role="alert">
    {{ proof.error.value.message }}
    <button class="text-button" @click="proof.refetch()">Retry</button>
  </p>
  <p v-else-if="!proof.data.value" class="center-empty" role="status">Loading proof…</p>
  <section v-else class="proof-page" aria-label="Proof">
    <div class="proof-main">
      <header class="study-heading proof-heading">
        <RouterLink to="/proofs" class="icon-button" aria-label="Back to proofs">
          <Icon name="back" />
        </RouterLink>
        <span class="proof-number">{{ number }}</span>
        <h1 ref="heading">
          <InlineRename
            v-if="renaming"
            :title="titleField"
            label="Proof title"
            maxlength="200"
            @commit="rename"
            @cancel="cancelRename"
          />
          <button
            v-else-if="proof.data.value.may_approve"
            type="button"
            title="Rename"
            @click="startRename"
          >
            {{ proof.data.value.title }}
          </button>
          <template v-else>{{ proof.data.value.title }}</template>
        </h1>
        <div class="proof-actions">
          <button
            v-if="canChange"
            type="button"
            class="button compact"
            :disabled="held"
            @click="openDialog('change')"
          >
            Change the statement
          </button>
          <button
            v-if="!ended"
            type="button"
            class="button compact proof-stop"
            :disabled="held"
            @click="stop"
          >
            Stop
          </button>
          <button
            type="button"
            class="button primary compact"
            :aria-expanded="pane"
            @click="togglePane(!pane)"
          >
            Activity
          </button>
        </div>
      </header>
      <div class="proof-progress">
        <ProofStages :proof="proof.data.value" />
        <ProofStatus :proof="proof.data.value" />
      </div>
      <p v-if="renameError" class="inline-error" role="alert">{{ renameError }}</p>
      <p v-if="error" class="inline-error" role="alert">{{ error }}</p>
      <p v-if="proof.error.value" class="inline-error" role="alert">
        {{ proof.error.value.message }}
        <button class="text-button" @click="proof.refetch()">Retry</button>
      </p>
      <div class="proof-scroll">
        <div class="proof-now">
          <ProofResult
            v-if="
              ['proved', 'disproved', 'not_settled', 'stopped'].includes(proof.data.value.status)
            "
            :key="id"
            :proof="proof.data.value"
            :runs="runs.data.value"
          />
          <p v-else-if="now" role="status">{{ now }}</p>
          <p v-if="runs.error.value" class="inline-error" role="alert">
            {{ runs.error.value.message }}
            <button class="text-button" @click="runs.refetch()">Retry</button>
          </p>
          <p v-if="decision && proof.data.value.status !== 'approval' && now !== decision.text">
            {{ decision.text }}
          </p>
          <p v-if="decision?.can_answer && proof.data.value.status !== 'approval'">
            <RouterLink :to="'/decisions/' + decision.id">Answer in Decisions</RouterLink>
          </p>
          <p v-else-if="decision && proof.data.value.status !== 'approval'" class="proof-aside">
            {{ whoAnswers(decision) }}
          </p>
          <p v-if="(now + (decision?.text ?? '')).includes('Storage settings')">
            <RouterLink to="/settings/storage">Storage settings</RouterLink>
          </p>
          <button
            v-if="proof.data.value.status === 'parked' && proof.data.value.may_approve"
            type="button"
            class="button"
            :disabled="held"
            @click="openDialog('resume')"
          >
            Go on
          </button>
          <template v-if="draft && !draft.accepted">
            <p>Lean didn’t accept the latest draft.</p>
            <details v-if="draft.messages">
              <summary>Lean’s messages</summary>
              <pre>{{ draft.messages }}</pre>
            </details>
          </template>
          <template v-if="recheckSays">
            <p>{{ recheckSays }}</p>
            <details v-if="recheckRaw">
              <summary>Details of the recheck</summary>
              <pre>{{ recheckRaw }}</pre>
            </details>
          </template>
          <template v-if="refused">
            <p>
              The newest version doesn’t build.{{
                proof.data.value.steps.length
                  ? ' These steps are from the last version that did.'
                  : ''
              }}
            </p>
            <details v-if="refused.messages">
              <summary>Lean’s messages</summary>
              <pre>{{ refused.messages }}</pre>
            </details>
          </template>
          <details v-if="proof.data.value.approval || draft">
            <summary>What was asked</summary>
            <pre :class="{ words: proof.data.value.asked_in === 'words' }">{{
              proof.data.value.asked
            }}</pre>
          </details>
        </div>
        <section v-if="proof.data.value.attachments?.length" class="proof-files">
          <small>Attached files</small>
          <ul aria-label="Attached files">
            <li v-for="file in proof.data.value.attachments" :key="file.id">
              <button type="button" @click="downloadAttachment(file.id)">{{ file.name }}</button>
              <span>{{ formatSize(file.size_bytes) }}</span>
            </li>
          </ul>
        </section>
        <ProofPairs :groups="groups" />
      </div>
      <ProofApproval
        v-if="proof.data.value.status === 'approval'"
        :proof="proof.data.value"
        :busy="held"
        @approve="approve"
        @changes="openDialog('redo')"
      />
    </div>
    <SurfacePane
      :open="pane"
      active="activity"
      :focused="paneFocused"
      :surfaces="[{ id: 'activity', label: 'Activity', icon: 'chart' }]"
      single
      hide-title
      width-key="lykeion.proof-activity-width"
      @update:open="togglePane"
      @update:focused="paneFocused = $event"
    >
      <ProofActivity :key="`${workspaceId}:${id}`" :proof="proof.data.value" />
    </SurfacePane>
    <Modal
      v-if="dialog"
      :title="dialogs[dialog].title"
      class="proof-note"
      :before-close="mayCloseDialog"
      @close="dialog = ''"
    >
      <template #default="{ close }">
        <form @submit.prevent="submitNote">
          <h2>{{ dialogs[dialog].title }}</h2>
          <p v-if="dialog === 'change'">
            {{
              proof.data.value.approval
                ? 'Proof work on the current statement stops. You approve the new one before proof work starts again.'
                : 'Work on the current draft stops. You approve the new statement before proof work starts.'
            }}
          </p>
          <label>
            {{ dialogs[dialog].label }}
            <textarea
              v-model="note"
              autofocus
              rows="5"
              @keydown.meta.enter.prevent="submitNote"
              @keydown.ctrl.enter.prevent="submitNote"
            />
          </label>
          <p v-if="noteError" class="inline-error" role="alert">{{ noteError }}</p>
          <footer>
            <button type="button" class="button" :disabled="held" @click="close">Cancel</button>
            <button type="submit" class="button primary" :disabled="held || !note.trim()">
              {{ dialogs[dialog].submit }}
            </button>
          </footer>
        </form>
      </template>
    </Modal>
  </section>
</template>
<style scoped>
.proof-page {
  position: relative;
  display: flex;
  flex: 1;
  min-height: 0;
  overflow: hidden;
}
.proof-main {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
}
.proof-heading {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 8px;
  padding: 10px 20px 4px;
  font-size: 14px;
}
.proof-number {
  color: var(--muted);
  white-space: nowrap;
}
.proof-heading h1 {
  flex: 1 1 240px;
  min-width: 0;
  margin: 0;
  font-size: 14px;
  font-weight: 500;
  line-height: 20px;
  overflow-wrap: anywhere;
}
.proof-heading h1 button {
  max-width: 100%;
  padding: 3px 6px;
  border-radius: 5px;
  font: inherit;
  text-align: left;
  overflow-wrap: anywhere;
}
.proof-heading h1 button:hover {
  background: var(--hover);
}
.proof-heading h1 :deep(input) {
  width: 100%;
  padding: 3px 6px;
  border: 0;
  border-radius: 5px;
  background: var(--input);
  color: inherit;
  font: inherit;
}
.proof-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-left: auto;
}
.proof-stop {
  color: var(--danger-text);
}
.proof-progress {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 6px 16px;
  padding: 16px 20px;
  border-bottom: 1px solid var(--border);
}
.proof-scroll {
  flex: 1;
  min-height: 0;
  padding-bottom: 80px;
  overflow: auto;
}
.proof-now {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
  padding: 16px 20px;
  font-size: 14px;
  line-height: 1.5;
}
.proof-now > * {
  max-width: 100%;
}
.proof-now p {
  white-space: pre-line;
  overflow-wrap: anywhere;
}
.proof-now a {
  color: var(--primary-text);
}
.proof-now a:hover {
  text-decoration: underline;
}
.proof-now .proof-aside,
.proof-now summary {
  color: var(--muted);
  font-size: 13px;
}
.proof-now summary {
  cursor: pointer;
}
.proof-now pre {
  margin: 8px 0 0;
  padding: 12px;
  border-radius: 6px;
  background: var(--input);
  font:
    12px/1.6 ui-monospace,
    monospace;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.proof-now pre.words {
  font: inherit;
}
.proof-files {
  padding: 0 20px 16px;
  font-size: 13px;
}
.proof-files > small,
.proof-files span {
  color: var(--muted);
}
.proof-files ul {
  list-style: none;
  padding: 0;
  margin: 8px 0 0;
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.proof-files li {
  display: flex;
  gap: 6px;
  padding: 5px 8px;
  border: 1px solid var(--border);
  border-radius: 5px;
  overflow-wrap: anywhere;
}
.proof-files button {
  color: var(--primary);
  text-align: left;
}
.proof-note {
  width: 520px;
}
.proof-note form {
  display: grid;
  gap: 12px;
  padding: 20px;
  font-size: 14px;
  line-height: 1.5;
}
.proof-note h2 {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
}
.proof-note label {
  display: grid;
  gap: 6px;
}
.proof-note textarea {
  width: 100%;
  padding: 8px 10px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--input);
  color: inherit;
  font: inherit;
  resize: vertical;
}
.proof-note .inline-error {
  margin: 0;
}
.proof-note footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
.proof-note .button:disabled {
  opacity: 0.5;
}
</style>
