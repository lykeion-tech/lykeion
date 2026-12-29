<script setup lang="ts">
import { computed } from 'vue';
import type { StoreTeam } from '../../api/types';
import {
  builtInCount,
  teamAgentLabels,
  teamSummary,
  turnedOffNote,
} from '../../lib/built-in-teams';
import { teamDisplayParts } from '../../lib/team-name';

const props = defineProps<{
  teams: StoreTeam[];
  off: ReadonlySet<string>;
  // Presses do nothing for now. The rows keep their focus, unlike disabled buttons.
  disabled?: boolean;
  // Shows the choice to someone who can't change it.
  readonly?: boolean;
}>();
const emit = defineEmits<{ toggle: [id: string]; all: [off: boolean] }>();
const anyOn = computed(() => props.teams.some((team) => !props.off.has(team.id)));
const color = (stage: string) =>
  stage === 'proof' ? 'var(--primary)' : `var(--stage-${stage}-dot, var(--stage-dot))`;
</script>
<template>
  <div class="built-in-teams">
    <div class="bar">
      <span role="status">{{ builtInCount(teams, off) }}</span>
      <button
        v-if="!readonly && teams.length"
        class="text-button"
        type="button"
        :aria-disabled="disabled"
        @click="disabled || emit('all', anyOn)"
      >
        {{ anyOn ? 'Turn all off' : 'Turn all on' }}
      </button>
    </div>
    <component
      :is="readonly ? 'div' : 'button'"
      v-for="team in teams"
      :key="team.id"
      class="built-in-team"
      :class="{ off: off.has(team.id) }"
      v-bind="
        readonly
          ? {}
          : {
              type: 'button',
              role: 'switch',
              'aria-label': teamDisplayParts(team.name).label,
              'aria-describedby': `built-in-team-${team.id}`,
              'aria-checked': !off.has(team.id),
              'aria-disabled': disabled,
            }
      "
      @click="readonly || disabled || emit('toggle', team.id)"
    >
      <span class="stage" :style="{ background: color(team.stage) }" />
      <span class="body">
        <b>{{ teamDisplayParts(team.name).label }}</b>
        <span :id="`built-in-team-${team.id}`" class="summary">{{
          off.has(team.id) ? turnedOffNote(team) : teamSummary(team)
        }}</span>
        <span v-if="!off.has(team.id)" class="agents"
          ><span v-for="label in teamAgentLabels(team.manifest)" :key="label">{{
            label
          }}</span></span
        >
      </span>
      <span v-if="readonly" class="state">{{ off.has(team.id) ? 'Off' : 'On' }}</span>
      <span v-else class="switch"><span /></span>
    </component>
  </div>
</template>
<style scoped>
.built-in-teams {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  min-height: 32px;
  font-size: 13px;
  color: var(--muted);
}
.bar .text-button {
  padding-inline: 0;
}
.built-in-team {
  display: flex;
  align-items: flex-start;
  gap: 14px;
  width: 100%;
  padding: 13px 14px;
  border: 1px solid var(--border);
  border-radius: 8px;
  color: var(--text);
  text-align: left;
}
button.built-in-team:hover {
  background: var(--input);
}
.stage {
  flex: none;
  width: 9px;
  height: 9px;
  margin-top: 6px;
  border-radius: 50%;
}
.off .stage {
  opacity: 0.45;
}
.body {
  flex: 1;
  min-width: 0;
  font-size: 13.5px;
}
.body b {
  display: block;
  font-weight: 500;
}
.off b {
  color: var(--muted);
}
.summary {
  display: block;
  margin-top: 2px;
  font-size: 13px;
  color: var(--muted);
}
.off .summary {
  color: var(--text);
}
.agents {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  margin-top: 9px;
}
.agents span {
  padding: 2px 8px;
  border-radius: 5px;
  background: var(--canvas);
  font-size: 12px;
}
.state {
  font-size: 13px;
  color: var(--muted);
}
.switch {
  flex: none;
  width: 32px;
  height: 20px;
  padding: 2px;
  border: 1px solid var(--muted);
  border-radius: 10px;
  background: var(--input);
  color: var(--muted);
}
.switch span {
  display: block;
  width: 14px;
  height: 14px;
  border-radius: 50%;
  background: currentColor;
}
[aria-checked='true'] .switch {
  border-color: var(--primary);
  background: var(--primary);
  color: var(--on-primary);
}
[aria-checked='true'] .switch span {
  margin-left: auto;
}
</style>
