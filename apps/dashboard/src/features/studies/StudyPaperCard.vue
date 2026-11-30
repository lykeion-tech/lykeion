<script setup lang="ts">
import { computed, ref, toRef } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { RouterLink, useRouter } from 'vue-router';
import { useStudyReport } from '../../api/queries';
import { workspaceId } from '../../api/session';
import { addCardToPaper, createCardPaper, startPaperTurn } from '../../api/coresearch-study';
import { useCoresearchProjects } from '../coresearch/api';
import { useTemplates } from '../coresearch/cowrite/api';
import SelectPicker from '../../ui/SelectPicker.vue';

const props = defineProps<{ cardId: string; studyNumber: number }>();
const client = useQueryClient();
const router = useRouter();
const cardId = toRef(props, 'cardId');
const report = useStudyReport(cardId);
const templates = useTemplates();
const template = ref('arxiv');
// Until the list loads, offer only the default.
const options = computed(() => templates.data.value ?? [{ id: 'arxiv', label: 'arXiv preprint' }]);
const busy = ref<'create' | 'draft' | 'add' | ''>('');
const error = ref('');
const processing = computed(() => report.data.value?.extras === 'pending');
const figures = computed(
  () =>
    report.data.value?.nodes.filter(
      (n) =>
        n.kind === 'output' &&
        ['image/png', 'image/jpeg', 'application/pdf'].includes(n.content_type ?? ''),
    ).length ?? 0,
);
const sources = computed(
  () => report.data.value?.nodes.filter((n) => n.kind === 'paper').length ?? 0,
);

const projects = useCoresearchProjects();
const papers = computed(() =>
  (projects.data.value ?? []).filter((p) => p.mode === 'cowrite' && !p.archived_at),
);
// Same-name papers get their edit date (and time, if the dates also match) so they can be told apart.
const paperLabels = computed(() => {
  const when = (iso: string, time: boolean) => {
    const d = new Date(iso);
    return time ? d.toLocaleString() : d.toLocaleDateString();
  };
  const label = (p: (typeof papers.value)[number], time: boolean) => {
    const same = papers.value.filter((q) => q.name === p.name);
    if (same.length < 2) return p.name;
    const dup = same.some(
      (q) => q !== p && when(q.updated_at, false) === when(p.updated_at, false),
    );
    return `${p.name} · edited ${when(p.updated_at, time || dup)}`;
  };
  return new Map(papers.value.map((p) => [p.id, label(p, false)]));
});
const target = ref('');
const openPaper = ref('');
const draftPrompt = computed(
  () =>
    `Turn reports/study-${props.studyNumber}.md into a full draft in main.tex. Expand every section from the report, use the figures in the project and cite with the keys in references.bib.`,
);
const addPrompt = computed(
  () =>
    `Work reports/study-${props.studyNumber}.md into the paper. Add its methods, results and figures to the right sections, cite with the keys in references.bib, and keep what is already written unless the new study changes it.`,
);

async function run(
  action: 'create' | 'draft' | 'add',
  start: (
    workspace: string,
    card: string,
  ) => Promise<{ project_id: string; conversation_id: string }>,
  prompt?: string,
) {
  if (busy.value || processing.value) return;
  const workspace = workspaceId.value;
  const card = props.cardId;
  const current = () => workspaceId.value === workspace && props.cardId === card;
  busy.value = action;
  error.value = '';
  openPaper.value = '';
  try {
    const paper = await start(workspace, card);
    if (prompt) {
      try {
        await startPaperTurn(workspace, paper.conversation_id, prompt);
      } catch (e) {
        if (current()) {
          error.value = `${action === 'add' ? 'Added to the paper' : 'Created the paper'}, but the agent couldn't start: ${(e as Error).message}`;
          openPaper.value = paper.project_id;
        }
        return;
      }
    }
    // The Cowrite editor mounts on the project route; the conversation route shows only the chat.
    if (current()) await router.push(`/coresearch/${paper.project_id}`);
  } catch (e) {
    if (current()) error.value = (e as Error).message;
  } finally {
    busy.value = '';
  }
}
const create = () => run('create', (ws, card) => createCardPaper(client, ws, card, template.value));
const draft = () =>
  run(
    'draft',
    (ws, card) => createCardPaper(client, ws, card, template.value, true),
    draftPrompt.value,
  );
const add = () =>
  run('add', (ws, card) => addCardToPaper(client, ws, card, target.value), addPrompt.value);
</script>

<template>
  <section id="paper-draft" class="study-paper-card" aria-label="Paper draft">
    <div class="study-paper-body">
      <p class="study-paper-label">Paper draft</p>
      <p>
        A Cowrite project with the question, method, results, figures and recorded sources filled
        in. Only you have access until you invite others.
      </p>
      <p class="study-paper-details">
        Study #{{ studyNumber }} · {{ figures }} figures · {{ sources }} sources
      </p>
    </div>
    <div class="study-paper-actions">
      <button
        type="button"
        class="button primary compact"
        :disabled="!!busy || processing"
        @click="create"
      >
        {{ busy === 'create' ? 'Creating…' : 'Create paper' }}
      </button>
      <button type="button" class="button compact" :disabled="!!busy || processing" @click="draft">
        {{ busy === 'draft' ? 'Drafting…' : 'Draft with agent' }}
      </button>
      <SelectPicker class="study-paper-template">
        <select
          aria-label="Template"
          :value="template"
          :disabled="!!busy || processing"
          @change="template = ($event.target as HTMLSelectElement).value"
        >
          <option v-for="t in options" :key="t.id" :value="t.id">{{ t.label }}</option>
        </select>
      </SelectPicker>
      <span v-if="processing" class="study-paper-label">
        Available when the report finishes processing
      </span>
    </div>
    <div v-if="papers.length" class="study-paper-actions">
      <span class="study-paper-label">Add to paper</span>
      <SelectPicker class="study-paper-template">
        <select
          aria-label="Paper"
          :value="target"
          :disabled="!!busy || processing"
          @change="target = ($event.target as HTMLSelectElement).value"
        >
          <option value="" disabled>Choose a paper</option>
          <option v-for="p in papers" :key="p.id" :value="p.id">{{ paperLabels.get(p.id) }}</option>
        </select>
      </SelectPicker>
      <button
        type="button"
        class="button compact"
        :disabled="!!busy || processing || !target"
        @click="add"
      >
        {{ busy === 'add' ? 'Adding…' : 'Add' }}
      </button>
    </div>
    <p v-if="error" class="study-paper-error" role="alert">
      {{ error }}
      <RouterLink v-if="openPaper" :to="`/coresearch/${openPaper}`">Open paper</RouterLink>
    </p>
  </section>
</template>

<style scoped>
.study-paper-card {
  margin: 12px 0 16px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--input);
  color: var(--text);
  overflow-wrap: anywhere;
}
.study-paper-body {
  padding: 14px;
}
.study-paper-body p {
  margin: 0;
}
.study-paper-label,
.study-paper-body .study-paper-details {
  color: var(--muted);
  font-size: 12px;
}
.study-paper-body .study-paper-details {
  margin-top: 10px;
}
.study-paper-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 9px 14px;
}
.study-paper-template {
  width: 170px;
}
.study-paper-template :deep(.select-picker-trigger) {
  min-height: 28px;
  padding: 0 8px;
}
.study-paper-error {
  margin: 0;
  padding: 0 14px 10px;
  color: var(--error-text);
}
</style>
