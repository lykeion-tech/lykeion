<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue';
import { api, downloadFile } from '../../api/client';
import { useMe } from '../../api/queries';
import { workspaceId } from '../../api/session';
import type { AgentRun, ProofDetail } from '../../api/types';
import UseInStudy from './UseInStudy.vue';
import { approver, leanName, mathlibName, proofStatusLabel, settled } from './proof-status';

const props = defineProps<{ proof: ProofDetail; runs?: AgentRun[] }>();
const me = useMe();
const viewer = computed(() => me.data.value?.id ?? '');
const checked = computed(() => settled(props.proof));
const line = computed(() => {
  switch (props.proof.status) {
    case 'not_settled':
      return 'This proof ended with the statement neither proved nor disproved.';
    case 'stopped':
      return 'This proof was stopped before it had a result.';
  }
  if (!checked.value) return 'The recheck behind this result can’t be shown.';
  return props.proof.status === 'proved'
    ? 'Lean checked a proof of the approved statement.'
    : 'Lean checked a proof that the approved statement is false.';
});
const lastWords = computed(() =>
  props.proof.status === 'not_settled'
    ? props.runs
        ?.filter(
          (r) =>
            r.board_column === 'experimentation' &&
            ['leader', 'agent'].includes(r.role) &&
            r.answer?.trim(),
        )
        .at(-1)?.answer
    : undefined,
);

const choosing = ref(false);
const attached = ref<{ id: string; name: string }>();
const busy = ref(false);
const error = ref('');
let gone = false;
onUnmounted(() => (gone = true));
async function download(file: 'lean.zip' | 'summary.md') {
  if (busy.value) return;
  const workspace = workspaceId.value;
  const path = `/api/proofs/${props.proof.id}/${file}`;
  busy.value = true;
  error.value = '';
  try {
    // A browser's download shows no refusal, so these small files are asked for first.
    await api('GET', path, undefined, undefined, { workspace, response: 'blob' });
    if (!gone) downloadFile(path, workspace);
  } catch (e) {
    error.value = (e as Error).message;
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <section class="proof-result" aria-label="Result">
    <div>
      <h2 :class="{ proved: proof.status === 'proved' && checked }">
        {{ proofStatusLabel(proof, viewer) }}
      </h2>
      <p>{{ line }}</p>
      <div v-if="checked || proof.status === 'not_settled'" class="result-files">
        <button
          v-if="checked"
          type="button"
          class="button"
          :disabled="busy"
          @click="download('lean.zip')"
        >
          Download Lean files
        </button>
        <button type="button" class="button" :disabled="busy" @click="download('summary.md')">
          Download summary
        </button>
        <button v-if="checked" type="button" class="button" @click="choosing = true">
          Use in a study
        </button>
      </div>
      <p v-if="attached" class="attached" role="status">
        Attached to
        <RouterLink :to="'/studies/' + attached.id">{{ attached.name }}</RouterLink
        >.
      </p>
      <p v-if="error" class="inline-error" role="alert">{{ error }}</p>
    </div>
    <UseInStudy
      v-if="choosing"
      :proof="proof"
      @close="choosing = false"
      @attached="
        (study) => {
          attached = study;
          choosing = false;
        }
      "
    />
    <ul v-if="checked">
      <li>Rechecked from scratch in a clean environment</li>
      <li>Same statement and definitions {{ approver(proof, viewer) }} approved</li>
      <li>Nothing in the final proof is left unfinished</li>
      <li>Uses only Lean’s standard axioms</li>
      <li>{{ leanName(proof.lean_version) }}, {{ mathlibName(proof) }}</li>
    </ul>
    <figure v-else-if="lastWords">
      <figcaption>An agent wrote this. Lean didn’t check it.</figcaption>
      <blockquote>{{ lastWords }}</blockquote>
    </figure>
  </section>
</template>
<style scoped>
.proof-result {
  display: flex;
  flex-wrap: wrap;
  gap: 16px 40px;
  width: 100%;
}
.proof-result > * {
  flex: 1 1 280px;
  min-width: 0;
}
h2 {
  margin: 0 0 4px;
  font-size: 20px;
  font-weight: 600;
}
h2.proved {
  color: var(--stage-validation-dot);
}
ul {
  margin: 0;
  padding-left: 18px;
  list-style: disc;
}
.result-files {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 12px;
}
.button:disabled {
  opacity: 0.5;
}
.attached {
  margin-top: 12px;
  overflow-wrap: anywhere;
}
.attached a {
  text-decoration: underline;
}
figure {
  margin: 0;
}
figcaption {
  color: var(--muted);
  font-size: 13px;
}
blockquote {
  max-height: 320px;
  margin: 6px 0 0;
  padding-left: 12px;
  border-left: 2px solid var(--border);
  white-space: pre-wrap;
  overflow: auto;
  overflow-wrap: anywhere;
}
</style>
