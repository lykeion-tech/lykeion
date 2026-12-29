<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { api } from '../../api/client';
import {
  useConnectorLibrary,
  useMe,
  useRuntimes,
  useSkillLibrary,
  useWorkspaceMCPServers,
} from '../../api/queries';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import type { AgentDefinition } from '../../api/types';
import Modal from '../../ui/Modal.vue';
import Icon from '../../ui/Icon.vue';
import ModelSwitcher from '../coresearch/cowrite/ModelSwitcher.vue';
import '../coresearch/l2.css';
import { modelChoices } from '../coresearch/api';
import { reportedBackends } from '../../lib/backends';
import { columnName, teamStages } from '../../lib/studies';
import SkillChoices from './SkillChoices.vue';
import ConnectorChoices, { connectorChoices } from './ConnectorChoices.vue';

const emit = defineEmits<{ close: []; created: [id: string] }>();
const me = useMe(),
  runtimes = useRuntimes(),
  client = useQueryClient();
const library = useSkillLibrary(),
  catalogue = useConnectorLibrary(),
  servers = useWorkspaceMCPServers();
const busy = ref(false),
  error = ref('');
const draft = ref({
  name: '',
  description: '',
  instructions: '',
  harness: 'claude',
  model: '',
  stage: 'grounding' as string,
  visibility: 'workspace' as 'workspace' | 'private',
});
const usable = computed(() =>
  (runtimes.data.value ?? []).filter(
    (r) => r.owner_id === me.data.value?.id && r.status === 'online',
  ),
);
const harnessChoices = computed(() =>
  reportedBackends(
    usable.value.filter((r) => !r.unhealthy_reason).map((r) => r.harness),
    draft.value.harness,
  ).map((backend) => ({ value: backend.id, label: backend.label })),
);
const choices = computed(() =>
  modelChoices(
    draft.value.harness,
    usable.value.find((r) => r.harness === draft.value.harness)?.models ?? [],
  ),
);
function pickHarness(harness: string) {
  if (harness === draft.value.harness) return;
  draft.value.harness = harness;
  draft.value.model = '';
}

// An agent saved without a choice uses every connector the lab has, now and later.
// Any choice saves the connectors offered today.
const picker = ref<'' | 'skills' | 'connectors'>(''),
  skills = ref<string[]>([]),
  picked = ref<string[] | null>(null);
const libraries = [library, catalogue, servers];
const ready = computed(() => libraries.every((query) => query.data.value !== undefined));
const failed = computed(() => !ready.value && libraries.some((query) => query.isError.value));
const reload = () => libraries.forEach((query) => query.isError.value && void query.refetch());
const every = computed(() =>
  connectorChoices(catalogue.data.value ?? [], servers.data.value ?? []),
);
const connectors = computed({
  get: () => every.value.filter((c) => picked.value?.includes(c.name) ?? true),
  set: (value) =>
    (picked.value = value.length === every.value.length ? null : value.map((c) => c.name)),
});
const customized = computed(
  () => skills.value.length > 0 || connectors.value.length < every.value.length,
);
const leftOut = computed(() =>
  (servers.data.value ?? [])
    .filter((server) => !every.value.some((c) => c.workspace === server.id))
    .map((server) => server.name),
);
const summary = (names: string[], noun: string) =>
  names.length > 3 ? `${names.length} ${noun}` : names.join(', ');
const connectorSummary = computed(() =>
  !customized.value
    ? 'All connectors'
    : connectors.value.length === every.value.length
      ? `All ${every.value.length} current connectors`
      : summary(
          connectors.value.map((c) => c.name),
          'connectors',
        ) || 'None',
);

let open = true;
onUnmounted(() => (open = false));
function close() {
  if (!busy.value) emit('close');
}
async function save() {
  const ws = workspaceId.value;
  busy.value = true;
  error.value = '';
  try {
    const saved = await api<AgentDefinition>('POST', '/api/agents', {
      ...draft.value,
      ...(customized.value ? { skills: skills.value, connectors: connectors.value } : {}),
    });
    if (!open) return;
    void client.invalidateQueries({ queryKey: keys.agents(ws) });
    emit('created', saved.id);
  } catch (e) {
    error.value = (e as Error).message;
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <Modal title="Create Agent" @close="close">
    <form class="directory-form agent-form" @submit.prevent="save">
      <div class="agent-form-heading">
        <div>
          <h2>Create Agent</h2>
          <p>Create a new AI agent for your workspace.</p>
        </div>
        <button
          type="button"
          class="icon-button"
          aria-label="Close"
          :disabled="busy"
          @click="close"
        >
          <Icon name="close" :size="16" />
        </button>
      </div>
      <label
        >Name<input
          v-model="draft.name"
          required
          maxlength="64"
          aria-label="Agent name"
          placeholder="e.g. Deep Research Agent"
      /></label>
      <label
        >Description<input
          v-model="draft.description"
          maxlength="1000"
          aria-label="Agent description"
          placeholder="What does this agent do?"
      /></label>
      <fieldset class="agent-visibility">
        <legend>Visibility</legend>
        <div class="agent-visibility-options">
          <label :class="{ selected: draft.visibility === 'workspace' }"
            ><input v-model="draft.visibility" type="radio" value="workspace" /><span
              ><b>Workspace</b><small>All members can assign</small></span
            ></label
          >
          <label :class="{ selected: draft.visibility === 'private' }"
            ><input v-model="draft.visibility" type="radio" value="private" /><span
              ><b>Private</b><small>Only you can assign</small></span
            ></label
          >
        </div>
      </fieldset>
      <div class="new-agent-model-field">
        <span>Stage</span>
        <div class="coresearch new-agent-model-picker">
          <ModelSwitcher
            v-model="draft.stage"
            :models="[
              ...teamStages.map((stage) => ({ value: stage, label: columnName(stage) })),
              { value: '', label: 'No stage' },
            ]"
            label="Stage"
            open-up
          />
        </div>
      </div>
      <div class="new-agent-model-field">
        <span>Harness</span>
        <div class="coresearch new-agent-model-picker">
          <ModelSwitcher
            :model-value="draft.harness"
            :models="harnessChoices"
            label="Harness"
            open-up
            @update:model-value="pickHarness"
          />
        </div>
      </div>
      <div class="new-agent-model-field">
        <span>Model</span>
        <div class="coresearch new-agent-model-picker new-agent-model-picker--compact">
          <ModelSwitcher v-model="draft.model" :models="choices" label="Model" open-up />
        </div>
      </div>
      <section class="agent-form-customize" aria-labelledby="new-agent-customize">
        <h3 id="new-agent-customize">Customize</h3>
        <p v-if="failed" role="alert">
          Could not load skills and connectors.
          <button type="button" class="text-button" @click="reload">Retry</button>
        </p>
        <div class="agent-form-choices">
          <button
            type="button"
            class="agent-form-choice"
            :disabled="busy || !ready"
            :aria-expanded="picker === 'skills'"
            @click="picker = picker === 'skills' ? '' : 'skills'"
          >
            <b>Skills</b> <span>{{ skills.length ? summary(skills, 'skills') : 'None yet' }}</span
            ><Icon name="down" :size="12" />
          </button>
          <div v-if="picker === 'skills'" class="agent-form-picker">
            <SkillChoices v-model="skills" :disabled="busy" />
          </div>
          <button
            type="button"
            class="agent-form-choice"
            :disabled="busy || !ready"
            :aria-expanded="picker === 'connectors'"
            @click="picker = picker === 'connectors' ? '' : 'connectors'"
          >
            <b>Connectors</b> <span>{{ connectorSummary }}</span
            ><Icon name="down" :size="12" />
          </button>
          <div v-if="picker === 'connectors'" class="agent-form-picker">
            <ConnectorChoices v-model="connectors" :disabled="busy" />
          </div>
        </div>
        <p v-if="customized" class="agent-form-note">
          Connectors added later are not included.
          <template v-if="leftOut.length"
            >Not included, because their name is already in use: {{ leftOut.join(', ') }}.</template
          >
        </p>
      </section>
      <p v-if="error" class="inline-error" role="alert">{{ error }}</p>
      <footer>
        <button type="button" class="button" :disabled="busy" @click="close">Cancel</button>
        <button class="button primary" :disabled="busy || !draft.name.trim()">Create</button>
      </footer>
    </form>
  </Modal>
</template>
<style scoped>
.new-agent-model-field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.coresearch.new-agent-model-picker {
  height: auto;
  background: transparent;
  --surface-1: var(--surface);
  --surface-2: var(--input);
  --ink: var(--text);
  --ink-subtle: var(--muted);
  --ink-tertiary: var(--muted);
  --hairline-strong: var(--border);
  --type-body: 14px;
  --type-small: 13px;
  --type-meta: 12px;
}
.new-agent-model-picker :deep(.cli-switcher),
.new-agent-model-picker :deep(.cli-pill) {
  width: 100%;
}
.new-agent-model-picker :deep(.cli-pill) {
  justify-content: space-between;
  background: var(--input);
  color: var(--text);
  height: 37px;
  padding: 8px 10px;
  border-radius: 5px;
  font-weight: 400;
}
.coresearch.new-agent-model-picker :deep(.cli-chevron) {
  color: var(--text);
}
.new-agent-model-picker
  :deep(.cli-menu:is([aria-label='Stage options'], [aria-label='Harness options'])) {
  width: 200px;
  max-width: 100%;
}
.new-agent-model-picker--compact :deep(.cli-switcher) {
  width: fit-content;
  max-width: 100%;
}
.new-agent-model-picker--compact :deep(.cli-pill) {
  gap: 8px;
}
.new-agent-model-picker--compact :deep(.cli-menu) {
  left: 0;
  right: auto;
  max-width: calc(100vw - 64px);
}

.agent-form {
  width: 100%;
  max-width: none;
  margin: 0;
  gap: 14px;
}
.agent-form-heading {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}
.agent-form-heading p {
  margin-top: 4px;
  color: var(--muted);
  font-size: 13px;
}
.agent-visibility {
  border: 0;
  padding: 0;
  min-width: 0;
}
.agent-visibility legend,
.new-agent-model-field > span {
  color: var(--muted);
  font-size: 13px;
  margin-bottom: 6px;
}
.agent-visibility-options {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px;
}
.agent-visibility-options label {
  flex-direction: row;
  align-items: center;
  gap: 8px;
  padding: 10px;
  border: 1px solid var(--border);
  border-radius: 7px;
  color: var(--text);
  cursor: pointer;
}
.agent-visibility-options label.selected {
  border-color: var(--text);
  background: var(--input);
}
.agent-visibility-options input {
  width: auto;
  flex: none;
}
.agent-visibility-options b,
.agent-visibility-options small {
  display: block;
}
.agent-visibility-options small {
  color: var(--muted);
  font-size: 13px;
  margin-top: 2px;
}

.agent-form-customize h3 {
  margin: 0 0 6px;
  color: var(--muted);
  font-size: 13px;
  font-weight: 400;
}
.agent-form-customize > p {
  margin: 0 0 8px;
  font-size: 13px;
}
.agent-form-customize > .agent-form-note {
  margin: 8px 0 0;
  color: var(--muted);
}
.agent-form-choices {
  border: 1px solid var(--border);
  border-radius: 7px;
  overflow: hidden;
}
.agent-form-choice {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 10px;
  text-align: left;
  font-size: 13px;
}
.agent-form-choice:not(:first-child),
.agent-form-picker {
  border-top: 1px solid var(--border);
}
.agent-form-choice:hover:not(:disabled) {
  background: var(--input);
}
.agent-form-choice:focus-visible {
  outline-offset: -2px;
}
.agent-form-choice:disabled {
  opacity: 0.6;
}
.agent-form-choice b {
  flex: none;
  font-weight: 500;
}
.agent-form-choice span {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  text-align: right;
  color: var(--muted);
}
.agent-form-choice[aria-expanded='true'] svg {
  transform: rotate(180deg);
}
.agent-form-picker {
  padding: 12px 10px;
}
</style>
