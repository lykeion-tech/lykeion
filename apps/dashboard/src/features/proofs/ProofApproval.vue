<script setup lang="ts">
import { computed } from 'vue';
import type { ProofDetail } from '../../api/types';

const props = defineProps<{ proof: ProofDetail; busy: boolean }>();
defineEmits<{ approve: []; changes: [] }>();
// The question is about one check. No other statement can be approved with it.
const asksThis = computed(() => {
  const { check, open_decision: asked } = props.proof;
  return (
    !!check?.accepted &&
    asked?.statement_check === check.key &&
    asked.statement_sha256 === check.statement_sha256
  );
});
</script>
<template>
  <footer class="proof-approval">
    <p v-if="!proof.may_approve">Waiting for {{ proof.owner_name }}</p>
    <template v-else>
      <p v-if="asksThis">
        <strong>Does the Lean say what you meant?</strong> Proof work starts once you approve. If
        the statement changes later, you’ll be asked again.
      </p>
      <p v-else>
        The statement was checked again after you were asked, so you can’t approve it here. Ask for
        changes to be asked again.
      </p>
      <div>
        <button type="button" class="button" :disabled="busy" @click="$emit('changes')">
          Ask for changes
        </button>
        <button
          v-if="asksThis"
          type="button"
          class="button primary"
          :disabled="busy"
          @click="$emit('approve')"
        >
          Approve statement
        </button>
      </div>
    </template>
  </footer>
</template>
<style scoped>
.proof-approval {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 16px;
  /* Room for Aristotle’s button at the right. */
  padding: 12px 72px 12px 20px;
  border-top: 1px solid var(--border);
  font-size: 14px;
  line-height: 1.5;
}
p {
  flex: 1 1 300px;
  margin: 0;
  color: var(--muted);
  overflow-wrap: anywhere;
}
strong {
  color: var(--text);
  font-weight: 500;
}
div {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.button:disabled {
  opacity: 0.5;
}
</style>
