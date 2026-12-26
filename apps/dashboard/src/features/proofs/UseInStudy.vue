<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { api, ApiError } from '../../api/client';
import { keys } from '../../api/keys';
import { useCards, useWorkspace } from '../../api/queries';
import { workspaceId } from '../../api/session';
import type { ProofDetail } from '../../api/types';
import { matchesWords } from '../../lib/search';
import { studyDisplayTitle, studyNumber } from '../../lib/studies';
import { notify } from '../../state/notice';
import Icon from '../../ui/Icon.vue';
import Modal from '../../ui/Modal.vue';

const props = defineProps<{ proof: ProofDetail }>();
const emit = defineEmits<{ close: []; attached: [study: { id: string; name: string }] }>();
const client = useQueryClient();
const cards = useCards();
const workspace = useWorkspace();
const home = workspaceId.value;
watch(workspaceId, () => emit('close'), { flush: 'sync' });
let gone = false;
onUnmounted(() => (gone = true));

const search = ref('');
const picked = ref('');
const studies = computed(() =>
  (cards.data.value ?? [])
    .map((c) => {
      const number = studyNumber(workspace.data.value, c);
      return { id: c.id, number, name: `${number} ${studyDisplayTitle(c.title)}` };
    })
    .filter((c) => matchesWords(c.name, search.value)),
);
const study = computed(() => studies.value.find((c) => c.id === picked.value));

const busy = ref(false);
const error = ref('');
async function copy(file: string, name: string) {
  const data = await api<Blob>(
    'GET',
    `/api/proofs/${props.proof.id}/${file}`,
    undefined,
    undefined,
    { workspace: home, response: 'blob' },
  );
  const form = new FormData();
  form.append('file', data, name);
  return (
    await api<{ id: string }>('POST', '/api/attachments', form, undefined, { workspace: home })
  ).id;
}
async function attach() {
  const to = study.value;
  if (busy.value || !to) return;
  busy.value = true;
  error.value = '';
  let linking = false;
  try {
    const name = `proof-${props.proof.number}`;
    const ids = await Promise.all([
      copy('lean.zip', `${name}.zip`),
      copy('summary.md', `${name}-summary.md`),
    ]);
    if (gone || workspaceId.value !== home) return;
    // One request attaches both files or neither. The server deletes uploads
    // that no study takes.
    linking = true;
    await api('POST', `/api/cards/${to.id}/attachments`, { attachment_ids: ids }, undefined, {
      workspace: home,
    });
    void client.invalidateQueries({ queryKey: keys.card(home, to.id) });
    if (gone) notify(`Attached to ${to.name}.`);
    else emit('attached', to);
  } catch (e) {
    const status = e instanceof ApiError ? e.status : 0;
    if (linking && status === 404) {
      error.value = gone
        ? `The files weren’t attached: ${to.number} is no longer available.`
        : 'This study is no longer available. Choose another.';
      void cards.refetch();
    } else if (linking && (!status || status >= 500))
      error.value = `Couldn’t tell whether the files were attached. Check the files of ${to.number} before you try again.`;
    else error.value = `The files weren’t attached: ${(e as Error).message}`;
    if (gone && linking) notify(error.value);
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <Modal
    v-slot="{ close }"
    title="Use in a study"
    class="use-in-study"
    :before-close="() => !busy"
    @close="emit('close')"
  >
    <form @submit.prevent="attach">
      <header>
        <h2>Use in a study</h2>
        <button type="button" class="icon-button" aria-label="Close" @click="close">
          <Icon name="close" :size="15" />
        </button>
      </header>
      <p>Attaches the Lean files and a summary. Agents can use them from their next run.</p>
      <input
        v-model="search"
        type="search"
        autofocus
        aria-label="Search studies"
        placeholder="Search studies…"
        :disabled="busy"
      />
      <p v-if="cards.isPending.value" role="status">Loading studies…</p>
      <p v-else-if="!cards.data.value" role="alert">
        Couldn’t load studies.
        <button type="button" class="text-button" @click="cards.refetch()">Retry</button>
      </p>
      <p v-else-if="!studies.length">
        {{ cards.data.value.length ? 'No matching studies.' : 'No studies yet.' }}
      </p>
      <fieldset v-else :disabled="busy" aria-label="Study">
        <label v-for="s in studies" :key="s.id">
          <input v-model="picked" type="radio" name="use-in-study" :value="s.id" />
          <span>{{ s.name }}</span>
        </label>
      </fieldset>
      <p v-if="error" class="error" role="alert">{{ error }}</p>
      <footer>
        <button type="submit" class="button primary compact" :disabled="busy || !study">
          {{ busy ? 'Attaching…' : 'Attach files' }}
        </button>
      </footer>
    </form>
  </Modal>
</template>
<style scoped>
.use-in-study {
  width: 480px;
}
form {
  display: flex;
  flex-direction: column;
  gap: 12px;
  max-height: 80vh;
  padding: 16px 20px;
}
header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}
h2 {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
}
p {
  margin: 0;
  color: var(--muted);
  font-size: 13px;
}
.error {
  color: var(--error-text);
}
input[type='search'] {
  padding: 7px 10px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--input);
  color: var(--text);
}
fieldset {
  min-width: 0;
  max-height: 280px;
  margin: 0;
  padding: 0;
  border: 0;
  overflow: auto;
}
label {
  display: flex;
  gap: 8px;
  padding: 7px 8px;
  border-radius: 6px;
  cursor: pointer;
}
label:hover {
  background: var(--hover);
}
label span {
  min-width: 0;
  overflow-wrap: anywhere;
}
footer {
  display: flex;
  justify-content: flex-end;
}
</style>
