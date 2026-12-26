<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { ApiError } from '../../api/client';
import { useProofs } from '../../api/queries';
import { workspaceId } from '../../api/session';
import Icon from '../../ui/Icon.vue';
import NewProof from './NewProof.vue';
import ProofStatus from './ProofStatus.vue';

const props = defineProps<{ projectId?: string }>();
const proofs = useProofs(() => props.projectId);
const creating = ref(false);
const needsUpgrade = computed(
  () => proofs.error.value instanceof ApiError && proofs.error.value.status === 404,
);
watch(workspaceId, () => (creating.value = false), { flush: 'sync' });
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
            </tr>
          </tbody>
        </table>
      </template>
    </template>
    <NewProof v-if="creating" :project-id="projectId" @close="creating = false" />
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
.proof-table td {
  padding-block: 10px;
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
