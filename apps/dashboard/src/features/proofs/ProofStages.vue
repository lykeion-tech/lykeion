<script setup lang="ts">
import { computed } from 'vue';
import type { ProofDetail } from '../../api/types';
import { proofStageName, proofStages, settled as isSettled } from './proof-status';

const props = defineProps<{ proof: ProofDetail }>();
const settled = computed(() => isSettled(props.proof));
const stages = computed(() => {
  const { steps, approval, check, recheck, stage } = props.proof;
  // A proof that ended without a result no longer says its stage, but what it holds does.
  const reached = recheck ? 3 : approval ? 2 : check ? 1 : 0;
  const at = settled.value
    ? proofStages.length
    : stage === 'done'
      ? reached
      : proofStages.indexOf(stage);
  return proofStages.map((id, i) => {
    const state = i < at ? 'done' : i === at && stage !== 'done' ? 'now' : '';
    let name = proofStageName(id);
    if (id === 'hypotheses' && approval && state === 'done') name = 'Statement approved';
    if (id === 'experimentation' && steps.length)
      name += `, ${steps.filter((s) => s.done).length} of ${steps.length} steps`;
    if (id === 'validation' && settled.value) name = 'Rechecked';
    return { id, name, state };
  });
});
</script>
<template>
  <ol class="proof-stages" aria-label="Stages">
    <li
      v-for="stage in stages"
      :key="stage.id"
      :class="[stage.id, stage.state, { proved: settled && proof.status === 'proved' }]"
      :aria-current="stage.state === 'now' ? 'step' : undefined"
    >
      <i aria-hidden="true" />{{ stage.name
      }}<span v-if="stage.state === 'done'" class="visually-hidden">, done</span>
    </li>
  </ol>
</template>
<style scoped>
.proof-stages {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 16px;
  margin: 0;
  padding: 0;
  list-style: none;
  color: var(--muted);
  font-size: 13px;
  line-height: 20px;
}
li {
  --dot: var(--stage-dot);
  position: relative;
}
i {
  display: inline-block;
  width: 9px;
  height: 9px;
  margin-right: 6px;
  border: 2px solid var(--dot);
  border-radius: 50%;
}
.hypotheses {
  --dot: var(--stage-hypotheses-dot);
}
.experimentation {
  --dot: var(--stage-experimentation-dot);
}
/* Recheck's own colour is green, which waits for Proved. */
.validation.proved {
  --dot: var(--stage-validation-dot);
}
.done i {
  background: var(--dot);
}
.now {
  color: var(--text);
  font-weight: 500;
}
.now i {
  background: linear-gradient(90deg, var(--dot) 50%, transparent 50%);
}
.visually-hidden {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}
</style>
