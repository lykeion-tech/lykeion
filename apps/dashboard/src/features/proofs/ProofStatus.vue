<script setup lang="ts">
import { computed } from 'vue';
import { useMe } from '../../api/queries';
import type { ProofDetail, ProofRow } from '../../api/types';
import { proofStatusLabel, proofTone } from './proof-status';

defineProps<{ proof: ProofRow | ProofDetail }>();
const me = useMe();
const viewer = computed(() => me.data.value?.id ?? '');
const chips: Record<string, string> = {
  proved: 'chip-done',
  disproved: 'chip-in_review',
  needed: 'chip-working',
  running: 'proof-running',
};
</script>
<template>
  <span
    class="chip"
    :class="chips[proofTone(proof, viewer)]"
    :title="proofStatusLabel(proof, viewer)"
    >{{ proofStatusLabel(proof, viewer) }}</span
  >
</template>
<style scoped>
.chip {
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  vertical-align: middle;
}
.proof-running {
  background: var(--stage-experimentation-bg);
  color: color-mix(in srgb, var(--stage-experimentation-dot) 30%, var(--text));
}
</style>
