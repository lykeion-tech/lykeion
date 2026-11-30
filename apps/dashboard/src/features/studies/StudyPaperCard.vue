<script setup lang="ts">
import { computed, ref, toRef } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { useCardPapers, useStudyReport } from '../../api/queries';
import { workspaceId } from '../../api/session';
import { createCardPaper } from '../../api/coresearch-study';
import { useTemplates } from '../coresearch/cowrite/api';
import SelectPicker from '../../ui/SelectPicker.vue';

const props = defineProps<{ cardId: string; studyNumber: number }>();
const client = useQueryClient();
const cardId = toRef(props, 'cardId');
const report = useStudyReport(cardId);
const papers = useCardPapers(cardId);
const templates = useTemplates();
const template = ref('arxiv');
// Until the list loads, offer only the default.
const options = computed(() => templates.data.value ?? [{ id: 'arxiv', label: 'arXiv preprint' }]);
const busy = ref(false);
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
const latest = computed(() => papers.data.value?.[0]);
const openTo = computed(() =>
  latest.value?.conversation_id
    ? `/coresearch/conversations/${latest.value.conversation_id}`
    : `/coresearch/${latest.value?.project_id}`,
);

async function create() {
  if (busy.value || processing.value) return;
  const workspace = workspaceId.value;
  const card = props.cardId;
  busy.value = true;
  error.value = '';
  try {
    await createCardPaper(client, workspace, card, template.value);
  } catch (e) {
    if (workspaceId.value === workspace && props.cardId === card)
      error.value = (e as Error).message;
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <section id="paper-draft" class="study-paper-card" aria-label="Paper draft">
    <div class="study-paper-body">
      <p class="study-paper-label">{{ latest ? 'Paper' : 'Paper draft' }}</p>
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
        :disabled="busy || processing"
        @click="create"
      >
        {{ busy ? 'Creating…' : 'Create paper' }}
      </button>
      <SelectPicker class="study-paper-template">
        <select
          aria-label="Template"
          :value="template"
          :disabled="busy || processing"
          @change="template = ($event.target as HTMLSelectElement).value"
        >
          <option v-for="t in options" :key="t.id" :value="t.id">{{ t.label }}</option>
        </select>
      </SelectPicker>
      <RouterLink v-if="latest" :to="openTo" class="button compact">Open paper</RouterLink>
      <span v-if="processing" class="study-paper-label">
        Available when the report finishes processing
      </span>
    </div>
    <p v-if="error" class="study-paper-error" role="alert">{{ error }}</p>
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
  border-top: 1px solid var(--border);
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
