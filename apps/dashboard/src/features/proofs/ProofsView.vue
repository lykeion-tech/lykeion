<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { api, ApiError } from '../../api/client';
import { keys } from '../../api/keys';
import { useProofs } from '../../api/queries';
import { workspaceId } from '../../api/session';
import type { ProofRow } from '../../api/types';
import Icon from '../../ui/Icon.vue';
import Modal from '../../ui/Modal.vue';
import NewProof from './NewProof.vue';
import ProofStatus from './ProofStatus.vue';

const props = defineProps<{ projectId?: string }>();
const client = useQueryClient();
const proofs = useProofs(() => props.projectId);
const creating = ref(false);
const needsUpgrade = computed(
  () => proofs.error.value instanceof ApiError && proofs.error.value.status === 404,
);
const deleting = ref<ProofRow | null>(null);
const deleteBusy = ref(false);
const deleteError = ref('');
let visit = 0;
watch(
  workspaceId,
  () => {
    visit++;
    creating.value = deleteBusy.value = false;
    deleting.value = null;
    deleteError.value = '';
  },
  { flush: 'sync' },
);
function requestDelete(proof: ProofRow) {
  deleteError.value = '';
  deleting.value = proof;
}
async function deleteProof() {
  const proof = deleting.value;
  if (!proof || deleteBusy.value) return;
  const own = visit;
  const home = workspaceId.value;
  deleteBusy.value = true;
  deleteError.value = '';
  let failure = '';
  try {
    await api('DELETE', `/api/cards/${proof.id}`, undefined, undefined, { workspace: home });
    // Nothing of it is left to read again.
    for (const queryKey of [keys.proof(home, proof.id), ['ws', home, 'card', proof.id]])
      client.removeQueries({ queryKey });
    await Promise.all(
      [keys.proofs(home), keys.decisionsAll(home), keys.decisionCount(home)].map((queryKey) =>
        client.invalidateQueries({ queryKey }),
      ),
    );
  } catch (e) {
    failure = (e as Error).message;
  }
  if (own !== visit) return; // another workspace is open by now
  deleteBusy.value = false;
  if (failure) deleteError.value = failure;
  else deleting.value = null;
}
</script>
<template>
  <section class="directory-page directory-table-page">
    <p v-if="needsUpgrade" class="agent-none" role="status">
      Update your Lykeion server to use proofs.
    </p>
    <p v-else-if="proofs.error.value" class="inline-error" role="alert">
      {{ proofs.error.value.message }}
      <button class="text-button" @click="proofs.refetch()">Retry</button>
    </p>
    <p v-else-if="proofs.isPending.value" class="agent-none" role="status">Loading proofs…</p>
    <template v-if="!needsUpgrade && proofs.data.value">
      <div v-if="!proofs.data.value.length" class="directory-empty">
        <Icon name="sigma" :size="30" />
        <p>Prove a theorem and have Lean check it.</p>
        <button class="button primary" @click="creating = true">
          <Icon name="plus" :size="14" />New proof
        </button>
      </div>
      <template v-else>
        <Teleport defer :to="projectId ? '#project-view-actions' : '#page-header-actions'">
          <button
            class="button primary directory-header-action"
            :class="{ compact: projectId }"
            @click="creating = true"
          >
            <Icon name="plus" :size="14" />New proof
          </button>
        </Teleport>
        <table class="directory-data-table proof-table" aria-label="Proofs">
          <thead>
            <tr>
              <th scope="col">Theorem</th>
              <th scope="col">Status</th>
              <th scope="col">Assigned to</th>
              <th scope="col" aria-label="Actions"></th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="p in proofs.data.value" :key="p.id">
              <td>
                <RouterLink :to="'/proofs/' + p.id" :title="p.title"
                  ><span>{{ p.title }}</span></RouterLink
                >
                <small v-if="p.status === 'waiting' && p.waiting">{{ p.waiting }}</small>
              </td>
              <td><ProofStatus :proof="p" /></td>
              <td class="table-secondary">{{ p.assignee?.name || 'Unassigned' }}</td>
              <td>
                <button
                  type="button"
                  class="icon-button directory-delete"
                  :aria-label="`Delete proof ${p.title}`"
                  title="Delete proof"
                  @click="requestDelete(p)"
                >
                  <Icon name="trash" :size="15" />
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </template>
    </template>
    <NewProof v-if="creating" :project-id="projectId" @close="creating = false" />
    <Modal
      v-if="deleting"
      class="directory-delete-modal"
      :title="`Delete ${deleting.title}?`"
      :before-close="() => !deleteBusy"
      @close="deleting = null"
    >
      <div class="directory-delete-dialog">
        <h2>Delete {{ deleting.title }}?</h2>
        <p>
          Any work on this proof stops, and its statement, steps, files, runs and messages are
          deleted. Files already added to a study are kept. This cannot be undone.
        </p>
        <p v-if="deleteError" class="inline-error" role="alert">{{ deleteError }}</p>
        <footer>
          <button class="button" :disabled="deleteBusy" @click="deleting = null">Cancel</button>
          <button class="button danger" :disabled="deleteBusy" @click="deleteProof">
            {{ deleteBusy ? 'Deleting…' : 'Delete proof' }}
          </button>
        </footer>
      </div>
    </Modal>
  </section>
</template>
<style src="../../ui/directory.css" />
<style src="../../ui/directory-table.css" />
<style scoped>
.proof-table th:first-child,
.proof-table td:first-child {
  width: 56%;
  padding-left: 20px;
}
.proof-table th:last-child,
.proof-table td:last-child {
  width: 60px;
  padding-inline: 8px 20px;
  text-align: right;
}
.proof-table td {
  padding-block: 10px;
}
.proof-table td:last-child {
  padding-block: 8px;
}
.proof-table td:first-child {
  white-space: normal;
}
.proof-table td:first-child a > span {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  white-space: normal;
}
.proof-table small {
  color: var(--muted);
  font-size: 13px;
}
@media (max-width: 700px) {
  .proof-table th:nth-child(3),
  .proof-table td:nth-child(3) {
    display: none;
  }
  .proof-table th:nth-child(2),
  .proof-table td:nth-child(2) {
    width: 172px;
    padding-inline: 8px;
    text-overflow: clip;
  }
  .proof-table th:first-child,
  .proof-table td:first-child {
    width: auto;
    padding-right: 8px;
  }
}
</style>
