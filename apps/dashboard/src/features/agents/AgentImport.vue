<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue';
import { useMe, useRuntimes } from '../../api/queries';
import { finishRequest, useLibraryMutations } from '../../api/library';
import type { LocalAgent, LocalAgentRequest } from '../../api/types';
import { backendLabel, backends } from '../../lib/backends';
import Modal from '../../ui/Modal.vue';
import Icon from '../../ui/Icon.vue';
import SelectPicker from '../../ui/SelectPicker.vue';
import { providerOf, type ImportedAgent } from './agent-import';

const emit = defineEmits<{ picked: [ImportedAgent]; close: [] }>();
const me = useMe(),
  runtimes = useRuntimes(),
  mutations = useLibraryMutations();
// Hermes keeps no agent files: its agents already run with the person's own profile.
// Lykeion can't read Grok Build's agent files.
const importable = backends.filter((b) => b.id !== 'hermes' && b.id !== 'grok');
const computers = computed(() =>
  (runtimes.data.value ?? []).filter(
    (r) => r.owner_id === me.data.value?.id && importable.some((b) => b.id === r.harness),
  ),
);
const runtimeId = ref(''),
  runtime = computed(() => computers.value.find((r) => r.id === runtimeId.value));
const agents = ref<LocalAgent[]>([]),
  folders = ref<string[]>(),
  chosen = ref('');
const file = ref<File>(),
  provider = ref(''),
  fileInput = ref<HTMLInputElement>();
const looking = ref(false),
  reading = ref(false),
  listError = ref(''),
  error = ref('');

// Each new choice, and leaving, makes an answer still on its way too late.
let turn = 0;
onUnmounted(() => turn++);

const MAX_BYTES = 256 * 1024;
const path = (id: string) => `/api/runtimes/${encodeURIComponent(id)}/local-agents`;
async function answered(own: number, id: string, request: Promise<LocalAgentRequest>) {
  const job = await finishRequest(path(id), await request, () => own === turn);
  if (own === turn && job.status !== 'completed')
    throw new Error(job.status === 'timeout' ? 'This computer did not answer in time.' : job.error);
  return job.result;
}

function pickComputer(event: Event) {
  runtimeId.value = (event.target as HTMLSelectElement).value;
  file.value = undefined;
  error.value = '';
  void look();
}
async function look() {
  const own = ++turn,
    current = runtime.value;
  agents.value = [];
  folders.value = undefined;
  chosen.value = '';
  listError.value = '';
  reading.value = false;
  looking.value = !!current;
  if (!current) return;
  try {
    // It may have been updated since the list was read.
    if (!current.agent_import) await runtimes.refetch();
    if (own !== turn || !runtime.value?.agent_import) return;
    const found = await answered(own, current.id, mutations.listLocalAgents(current.id));
    if (own !== turn) return;
    agents.value = found.agents ?? [];
    folders.value = found.folders ?? [];
  } catch (e) {
    if (own === turn) listError.value = (e as Error).message;
  } finally {
    if (own === turn) looking.value = false;
  }
}
function pickFile(event: Event) {
  const input = event.target as HTMLInputElement,
    picked = input.files?.[0];
  if (!picked) return;
  chosen.value = '';
  error.value = picked.size > MAX_BYTES ? 'This file is larger than 256 KB.' : '';
  file.value = error.value ? undefined : picked;
  provider.value = providerOf(picked.name);
  input.value = '';
}
function pickAgent() {
  file.value = undefined;
  error.value = '';
}

const ready = computed(() => !!(file.value ? provider.value : chosen.value && !looking.value));
async function next() {
  const own = ++turn;
  looking.value = false;
  reading.value = true;
  error.value = '';
  try {
    const imported = file.value
      ? await fromFile(file.value)
      : await fromComputer(
          own,
          agents.value.find((a) => a.key === chosen.value)!,
        );
    if (own === turn) emit('picked', imported);
  } catch (e) {
    if (own === turn) error.value = (e as Error).message;
  } finally {
    if (own === turn) reading.value = false;
  }
}
async function fromComputer(own: number, listed: LocalAgent): Promise<ImportedAgent> {
  const { id, harness } = runtime.value!;
  const { agent } = await answered(own, id, mutations.readLocalAgent(id, listed.key));
  return { file: agent!, harness, source: listed.source_path, runtime: id };
}
async function fromFile(picked: File): Promise<ImportedAgent> {
  const harness = provider.value;
  let text: string;
  try {
    text = new TextDecoder('utf-8', { fatal: true }).decode(await picked.arrayBuffer());
  } catch {
    throw new Error('This file is not plain text.');
  }
  return {
    file: await mutations.readAgentFile(harness, picked.name, text),
    harness,
    source: picked.name,
    runtime: '',
  };
}
</script>
<template>
  <Modal title="Import Agent" class="agent-import" @close="emit('close')">
    <form class="directory-form agent-form" @submit.prevent="next">
      <div class="agent-form-heading">
        <div>
          <h2>Import Agent</h2>
          <p>Copy an agent from your computer.</p>
        </div>
        <button type="button" class="icon-button" aria-label="Close" @click="emit('close')">
          <Icon name="close" :size="16" />
        </button>
      </div>

      <p v-if="runtimes.isSuccess.value && !computers.length" class="import-note">
        Connect a computer to find its agents.
      </p>
      <SelectPicker v-else class="import-choice">
        <select
          :value="runtimeId"
          aria-label="Import from"
          :disabled="reading"
          @change="pickComputer"
        >
          <option value="">Choose a computer</option>
          <option
            v-for="r in computers"
            :key="r.id"
            :value="r.id"
            :disabled="r.status !== 'online'"
          >
            {{ r.custom_name || r.device_name }} · {{ backendLabel(r.harness)
            }}{{ r.status === 'online' ? '' : ' · Offline' }}
          </option>
        </select>
      </SelectPicker>
      <p v-if="looking" class="import-note" role="status">Looking for agents…</p>
      <p v-else-if="runtime && !runtime.agent_import" class="import-note" role="status">
        Update Lykeion on this computer to find its agents.
      </p>
      <p v-else-if="listError" class="import-note" role="alert">
        {{ listError }} <button type="button" class="text-button" @click="look">Retry</button>
      </p>
      <p v-else-if="folders && !agents.length" class="import-note" role="status">
        No agents found{{ folders.length ? ` in ${folders.join(' or ')}` : '' }}.
      </p>
      <fieldset
        v-if="agents.length"
        class="import-agents"
        :disabled="reading"
        aria-label="Agents on this computer"
      >
        <label v-for="a in agents" :key="a.key" :class="{ selected: chosen === a.key && !file }">
          <input
            v-model="chosen"
            type="radio"
            name="local-agent"
            :value="a.key"
            :disabled="!!a.error"
            @change="pickAgent"
          />
          <span
            ><b>{{ a.name }}</b
            ><small v-if="a.error">{{ a.error }}</small
            ><small v-else-if="a.description" class="import-description">{{ a.description }}</small
            ><small>{{ a.source_path }}</small></span
          >
        </label>
      </fieldset>

      <div class="import-or">or</div>
      <div class="import-file">
        <input
          ref="fileInput"
          type="file"
          accept=".md,.toml,.json"
          hidden
          aria-label="Agent file"
          @change="pickFile"
        />
        <button
          type="button"
          class="button import-choice"
          :disabled="reading"
          @click="fileInput?.click()"
        >
          Choose an agent file
        </button>
        <small v-if="file">{{ file.name }}</small>
      </div>
      <label v-if="file && !providerOf(file.name)"
        >Which provider is it from?<SelectPicker>
          <select v-model="provider" aria-label="Which provider is it from?" :disabled="reading">
            <option value="">Choose a provider</option>
            <option v-for="b in importable" :key="b.id" :value="b.id">{{ b.label }}</option>
          </select>
        </SelectPicker></label
      >

      <p v-if="error" class="inline-error" role="alert">{{ error }}</p>
      <footer>
        <button type="button" class="button" @click="emit('close')">Cancel</button>
        <button class="button primary" :disabled="!ready || reading">
          {{ reading ? 'Reading…' : 'Continue' }}
        </button>
      </footer>
    </form>
  </Modal>
</template>
<style scoped src="./agent-form.css"></style>
<style scoped>
/* Found agents show descriptions and paths, which need the usual width. */
.modal.agent-import:not(:has(.import-agents)) {
  width: 320px;
}
.agent-form footer {
  justify-content: flex-start;
}
.import-note {
  margin: 0;
  color: var(--muted);
  font-size: 13px;
  overflow-wrap: anywhere;
}
.import-agents {
  min-width: 0;
  max-height: 280px;
  margin: 0;
  padding: 0;
  overflow-y: auto;
  border: 1px solid var(--border);
  border-radius: 7px;
}
.import-agents label {
  flex-direction: row;
  align-items: flex-start;
  gap: 10px;
  padding: 10px;
  color: var(--text);
}
.import-agents label + label {
  border-top: 1px solid var(--border);
}
.import-agents label.selected {
  background: var(--input);
}
.import-agents label:has(input:disabled) {
  color: var(--muted);
}
.import-agents input {
  flex: none;
  width: auto;
  margin-top: 3px;
}
.import-agents span {
  min-width: 0;
}
.import-agents b {
  font-weight: 500;
  overflow-wrap: anywhere;
}
.import-agents small {
  display: block;
  margin-top: 2px;
  color: var(--muted);
  font-size: 12px;
  overflow-wrap: anywhere;
}
.import-agents .import-description {
  display: -webkit-box;
  overflow: hidden;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}
.import-or {
  color: var(--muted);
  font-size: 13px;
}
/* The two ways to import are the same size; a long computer name can still widen its own. */
.agent-form .import-choice {
  align-self: flex-start;
  min-width: 160px;
  font-size: 13px;
}
.import-file {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 10px;
  color: var(--muted);
  font-size: 13px;
}
.import-file small {
  max-width: 100%;
  overflow-wrap: anywhere;
}
</style>
