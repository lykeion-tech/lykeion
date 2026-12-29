<script setup lang="ts">
import { computed, ref } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { saveBuiltInTeams } from '../../../api/built-in-teams';
import { useAllTeams, useWorkspaces } from '../../../api/queries';
import { workspaceId } from '../../../api/session';
import { builtInTeams } from '../../../lib/built-in-teams';
import BuiltInTeamList from '../../teams/BuiltInTeamList.vue';

const client = useQueryClient();
const store = useAllTeams();
const workspaces = useWorkspaces();
const isAdmin = computed(() =>
  ['owner', 'admin'].includes(
    workspaces.data.value?.find((w) => w.id === workspaceId.value)?.role ?? '',
  ),
);
const teams = computed(() => builtInTeams(store.data.value ?? []));
// What is being saved shows at once, and goes back if the server refuses it.
const saving = ref<Record<string, boolean>>();
const off = computed(
  () =>
    new Set(
      teams.value
        .filter((team) => saving.value?.[team.id] ?? team.turned_off)
        .map((team) => team.id),
    ),
);
const error = ref('');
async function save(turnedOff: Record<string, boolean>) {
  saving.value = turnedOff;
  error.value = '';
  try {
    await saveBuiltInTeams(client, workspaceId.value, turnedOff);
  } catch (e) {
    error.value = (e as Error).message;
  } finally {
    saving.value = undefined;
  }
}
const setAll = (value: boolean) =>
  save(
    Object.fromEntries(
      teams.value
        .filter((team) => off.value.has(team.id) !== value)
        .map((team) => [team.id, value]),
    ),
  );
</script>
<template>
  <p v-if="error" class="inline-error" role="alert">{{ error }}</p>
  <BuiltInTeamList
    v-if="store.data.value"
    :teams="teams"
    :off="off"
    :disabled="!!saving"
    :readonly="!isAdmin"
    @toggle="save({ [$event]: !off.has($event) })"
    @all="setAll"
  />
  <p v-else-if="store.error.value" class="inline-error" role="alert">
    {{ store.error.value.message }}
    <button class="text-button" @click="store.refetch()">Retry</button>
  </p>
  <p v-else role="status">Loading Teams…</p>
  <p v-if="store.data.value && !isAdmin" class="muted">
    Only workspace owners and admins can change these.
  </p>
</template>
