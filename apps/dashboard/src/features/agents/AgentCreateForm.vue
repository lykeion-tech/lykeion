<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { api } from '../../api/client';
import { finishRequest, useLibraryMutations } from '../../api/library';
import {
  useAllAgents,
  useConnectorLibrary,
  useMe,
  useRuntimes,
  useSkillLibrary,
  useWorkspaceMCPServers,
} from '../../api/queries';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import type { AgentDefinition, RuntimeSkillInventory } from '../../api/types';
import Modal from '../../ui/Modal.vue';
import Icon from '../../ui/Icon.vue';
import ModelSwitcher from '../coresearch/cowrite/ModelSwitcher.vue';
import '../coresearch/l2.css';
import { modelChoices } from '../coresearch/api';
import { backendLabel, reportedBackends } from '../../lib/backends';
import { columnName, teamStages } from '../../lib/studies';
import { offersOpenRouterKey } from '../../lib/model-list';
import OpenRouterKeyDialog from './OpenRouterKeyDialog.vue';
import SkillChoices from './SkillChoices.vue';
import ConnectorChoices, { connectorChoices } from './ConnectorChoices.vue';
import {
  STAGE_UNSET,
  draftProblems,
  importNotes,
  matchModel,
  matchSkills,
  type ImportedAgent,
} from './agent-import';

const props = defineProps<{ imported?: ImportedAgent }>();
const emit = defineEmits<{ close: []; created: [id: string]; back: [] }>();
const title = props.imported ? 'Import Agent' : 'Create Agent';
const me = useMe(),
  agents = useAllAgents(),
  mutations = useLibraryMutations(),
  runtimes = useRuntimes(),
  client = useQueryClient();
const library = useSkillLibrary(),
  catalogue = useConnectorLibrary(),
  servers = useWorkspaceMCPServers();
const busy = ref(false),
  importing = ref(false),
  error = ref('');
const draft = ref({
  name: props.imported?.file.name ?? '',
  description: props.imported?.file.description ?? '',
  instructions: props.imported?.file.instructions ?? '',
  harness: props.imported?.harness ?? 'claude',
  model: '',
  stage: props.imported ? STAGE_UNSET : 'grounding',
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
const addingKey = ref(false);
const keyAction = computed(() =>
  offersOpenRouterKey(draft.value.harness, me.data.value?.openrouter_key_set, choices.value)
    ? { label: 'Add an OpenRouter key…', detail: 'Hundreds more models' }
    : undefined,
);
if (props.imported) draft.value.model = matchModel(props.imported.file.model, choices.value);
const stages = computed(() => [
  ...(draft.value.stage === STAGE_UNSET
    ? [{ value: STAGE_UNSET, label: 'Choose a stage', disabled: true }]
    : []),
  ...teamStages.map((stage) => ({ value: stage, label: columnName(stage) })),
  { value: '', label: 'No stage' },
]);
const notes = computed(() =>
  props.imported
    ? importNotes(
        props.imported,
        draft.value.harness !== props.imported.harness ||
          usable.value.some((r) => r.harness === draft.value.harness),
        draft.value.model,
      )
    : [],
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

// An imported agent's skills: the lab's own, those on the computer, and the rest.
const labSkills = computed(() => (library.data.value ?? []).map((s) => s.name));
const matched = computed(() => matchSkills(props.imported?.file.skills ?? [], labSkills.value));
const onComputer = ref<RuntimeSkillInventory[]>([]),
  search = ref<'' | 'looking' | 'failed' | 'skipped'>(''),
  unticked = ref<string[]>([]),
  skillErrors = ref<Record<string, string>>({}),
  arrived = ref<string[]>([]);
const missing = computed(() =>
  matched.value.missing
    .filter((name) => !arrived.value.includes(name))
    .map((name) => {
      const found = onComputer.value.find((s) => s.name.toLowerCase() === name.toLowerCase());
      return { name, key: found?.key ?? '', installed: found?.name ?? name };
    }),
);
const hasArrived = (name: string) =>
  arrived.value.some((other) => other.toLowerCase() === name.toLowerCase());
const ticked = computed(() =>
  missing.value.filter((s) => s.key && !unticked.value.includes(s.key)),
);
const tick = (key: string) =>
  (unticked.value = unticked.value.includes(key)
    ? unticked.value.filter((k) => k !== key)
    : [...unticked.value, key]);
const add = (names: string[]) => (skills.value = [...new Set([...skills.value, ...names])]);
const skillsPath = (runtime: string) => `/api/runtimes/${encodeURIComponent(runtime)}/local-skills`;
async function findSkills() {
  const { runtime = '', harness = '' } = props.imported ?? {};
  if (!runtime || !['claude', 'codex'].includes(harness) || !missing.value.length) return;
  search.value = 'looking';
  try {
    const job = await finishRequest(
      skillsPath(runtime),
      await mutations.listRuntimeSkills(runtime),
      () => open && search.value === 'looking',
    );
    if (search.value !== 'looking') return;
    if (job.status === 'completed') onComputer.value = job.result.skills ?? [];
    search.value = job.status === 'completed' ? '' : 'failed';
  } catch {
    if (search.value === 'looking') search.value = 'failed';
  }
}
/** Copies the ticked skills to the lab; false when one did not arrive. */
async function importSkills() {
  const { runtime = '' } = props.imported ?? {};
  const wanted = ticked.value;
  skillErrors.value = {};
  for (let i = 0; i < wanted.length; i += 10) {
    const group = wanted.slice(i, i + 10);
    try {
      const job = await finishRequest(
        `${skillsPath(runtime)}/import`,
        await mutations.importRuntimeSkills(
          runtime,
          group.map((s) => s.key),
        ),
        () => open,
      );
      for (const { key, name, installed } of group) {
        const item = job.result.items?.find((outcome) => outcome.key === key);
        if (item?.status === 'imported') {
          arrived.value.push(name);
          add([installed]);
        } else
          skillErrors.value[name] = item?.error || job.error || 'This skill could not be imported.';
      }
    } catch (e) {
      for (const { name } of group) skillErrors.value[name] = (e as Error).message;
    }
    if (!open) return false;
  }
  if (!wanted.length) return true;
  await library.refetch();
  // A colleague may have added the same skill meanwhile, or an answer was lost.
  add(matchSkills(Object.keys(skillErrors.value), labSkills.value).found);
  const failures = Object.keys(skillErrors.value).length;
  if (failures)
    error.value =
      'The agent was not created, because a skill did not arrive. Create again to retry, or untick it.';
  return !failures;
}

let open = true;
watch(
  ready,
  (now) => {
    if (!now || !props.imported) return;
    add(matched.value.found);
    void findSkills();
  },
  { immediate: true },
);
onUnmounted(() => (open = false));
// Skills on their way may still arrive in the lab after closing.
const locked = computed(() => busy.value && !importing.value);
function close() {
  if (!locked.value) emit('close');
}
const form = ref<HTMLElement>();
const problems = ref<ReturnType<typeof draftProblems>>({});
watch(
  () => draft.value.stage,
  () => (problems.value.stage = undefined),
);
async function check() {
  problems.value = draftProblems(
    draft.value,
    (agents.data.value ?? []).filter((a) => !a.archived_at).map((a) => a.name),
  );
  await nextTick();
  const first = form.value?.querySelector('.agent-form-problem')?.parentElement;
  first?.querySelector<HTMLElement>('input, textarea, button')?.focus();
  return !first;
}
async function save() {
  if (!(await check())) return;
  const ws = workspaceId.value;
  busy.value = true;
  error.value = '';
  try {
    importing.value = ticked.value.length > 0;
    const complete = await importSkills();
    importing.value = false;
    if (!complete || !open) return;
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
  <Modal :title="title" @close="close">
    <form ref="form" class="directory-form agent-form" @submit.prevent="save">
      <div class="agent-form-heading">
        <div>
          <h2>{{ title }}</h2>
          <p v-if="imported">From {{ backendLabel(imported.harness) }}: {{ imported.source }}</p>
          <p v-else>Create a new AI agent for your workspace.</p>
          <button
            v-if="imported"
            type="button"
            class="text-button"
            :disabled="busy"
            @click="emit('back')"
          >
            Choose another agent
          </button>
        </div>
        <button
          type="button"
          class="icon-button"
          aria-label="Close"
          :disabled="locked"
          @click="close"
        >
          <Icon name="close" :size="16" />
        </button>
      </div>
      <ul v-if="notes.length" class="agent-form-notes" aria-label="About this import">
        <li v-for="note in notes" :key="note">{{ note }}</li>
      </ul>
      <label
        >Name<input
          v-model="draft.name"
          required
          :autofocus="!!imported"
          :maxlength="imported ? undefined : 64"
          aria-label="Agent name"
          :aria-invalid="!!problems.name || undefined"
          aria-describedby="agent-name-problem"
          placeholder="e.g. Deep Research Agent"
        /><small v-if="problems.name" id="agent-name-problem" class="agent-form-problem">{{
          problems.name
        }}</small></label
      >
      <label
        >Description<textarea
          v-if="imported"
          v-model="draft.description"
          rows="3"
          aria-label="Agent description"
          :aria-invalid="!!problems.description || undefined"
          aria-describedby="agent-description-problem"
        /><input
          v-else
          v-model="draft.description"
          maxlength="1000"
          aria-label="Agent description"
          placeholder="What does this agent do?"
        /><small
          v-if="problems.description"
          id="agent-description-problem"
          class="agent-form-problem"
          >{{ problems.description }}</small
        ></label
      >
      <label v-if="imported"
        >Instructions<textarea
          v-model="draft.instructions"
          class="instructions-input"
          aria-label="Agent instructions"
          :aria-invalid="!!problems.instructions || undefined"
          aria-describedby="agent-instructions-problem"
        /><small
          v-if="problems.instructions"
          id="agent-instructions-problem"
          class="agent-form-problem"
          >{{ problems.instructions }}</small
        ></label
      >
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
          <ModelSwitcher v-model="draft.stage" :models="stages" label="Stage" open-up />
        </div>
        <small v-if="problems.stage" class="agent-form-problem" role="alert">{{
          problems.stage
        }}</small>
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
          <ModelSwitcher
            v-model="draft.model"
            :models="choices"
            label="Model"
            :action="keyAction"
            open-up
            @action="addingKey = true"
          />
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
        <ul
          v-if="ready && imported?.file.skills.length"
          class="agent-form-skills"
          aria-label="Its skills"
        >
          <li
            v-for="name in matched.found.filter((n) => skills.includes(n) && !hasArrived(n))"
            :key="name"
          >
            <b>{{ name }}</b> <small>the lab's version</small>
          </li>
          <li v-for="s in missing" :key="s.name">
            <label v-if="s.key"
              ><input
                type="checkbox"
                :checked="!unticked.includes(s.key)"
                :disabled="busy"
                @change="tick(s.key)"
              /><b>{{ s.name }}</b> <small>Import this skill too</small></label
            >
            <template v-else
              ><b>{{ s.name }}</b> <small>not in this lab</small></template
            >
            <small v-if="skillErrors[s.name]" class="agent-form-skill-error" role="alert">{{
              skillErrors[s.name]
            }}</small>
          </li>
        </ul>
        <p v-if="search === 'looking'" class="agent-form-note" role="status">
          Looking for its skills on your computer…
          <button type="button" class="text-button" @click="search = 'skipped'">
            Continue without them
          </button>
        </p>
        <p v-else-if="search === 'failed'" class="agent-form-note" role="alert">
          Could not look for its skills on your computer.
          <button type="button" class="text-button" @click="findSkills">Retry</button>
        </p>
        <p v-if="draft.visibility === 'private' && ticked.length" class="agent-form-note">
          Everyone in this lab will be able to see these skills.
        </p>
        <p v-if="arrived.length" class="agent-form-note" role="status">
          Now in the lab: {{ arrived.join(', ') }}.
        </p>
        <p v-if="customized" class="agent-form-note">
          Connectors added later are not included.
          <template v-if="leftOut.length"
            >Not included, because their name is already in use: {{ leftOut.join(', ') }}.</template
          >
        </p>
      </section>
      <p v-if="error" class="inline-error" role="alert">{{ error }}</p>
      <p v-if="importing" class="agent-form-note" role="status">
        Importing skills from your computer…
      </p>
      <footer>
        <button type="button" class="button" :disabled="locked" @click="close">Cancel</button>
        <button
          class="button primary"
          :disabled="
            busy ||
            !draft.name.trim() ||
            (!!imported && !ready && !failed) ||
            search === 'looking'
          "
        >
          Create
        </button>
      </footer>
    </form>
  </Modal>
  <OpenRouterKeyDialog v-if="addingKey" @close="addingKey = false" />
</template>
<style scoped src="./agent-form.css"></style>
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
  /* The dialog clips what is wider than its fields. */
  --model-list-width: 388px;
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

.agent-form-heading .text-button {
  margin: 4px 0 0 -6px;
  font-size: 13px;
}
.agent-form-notes {
  display: grid;
  gap: 6px;
  margin: 0;
  padding: 10px 12px;
  border-radius: 7px;
  background: var(--input);
  color: var(--text);
  font-size: 13px;
  list-style: none;
  overflow-wrap: anywhere;
}
.agent-form-problem {
  color: var(--error);
  font-size: 12px;
}
.agent-form-skills {
  display: grid;
  gap: 8px;
  margin: 10px 0 0;
  padding: 0;
  font-size: 13px;
  list-style: none;
  overflow-wrap: anywhere;
}
.agent-form-skills b {
  color: var(--text);
  font-weight: 500;
}
.agent-form-skills small {
  color: var(--muted);
}
.agent-form-skills .agent-form-skill-error {
  display: block;
  color: var(--error);
}
.agent-form-skills label {
  flex-direction: row;
  align-items: center;
  gap: 8px;
}
.agent-form-skills input {
  flex: none;
  width: auto;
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
  background: var(--input);
  text-align: left;
  font-size: 13px;
}
.agent-form-choice:not(:first-child),
.agent-form-picker {
  border-top: 1px solid var(--border);
}
.agent-form-choice:hover:not(:disabled) {
  background: color-mix(in srgb, var(--text) 6%, var(--input));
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
