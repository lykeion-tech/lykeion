<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { api, ApiError } from '../../api/client';
import { keys } from '../../api/keys';
import {
  uploadAttachment,
  useAgents,
  useMe,
  useProofVersions,
  useResearches,
  useTeams,
  useWorkspace,
} from '../../api/queries';
import { workspaceId } from '../../api/session';
import type { ProofDetail, ProofRow, ProofVersion } from '../../api/types';
import { formatSize, useAttachments } from '../../lib/attachments';
import { fitPropertyMenu } from '../../lib/fit-popup';
import type { Picked, Range } from '../../lib/studies';
import { notify } from '../../state/notice';
import { readJSON, writeJSON } from '../../storage';
import AssignPicker from '../../ui/AssignPicker.vue';
import Icon from '../../ui/Icon.vue';
import Modal from '../../ui/Modal.vue';
import { leanName, mathlibName } from './proof-status';

const props = defineProps<{
  projectId?: string;
  lean?: string;
  sourceStudyId?: string;
  agentId?: string;
}>();
const emit = defineEmits<{ close: [] }>();
const client = useQueryClient();
const me = useMe();
const workspace = useWorkspace();
const teams = useTeams('', '');
const agents = useAgents();
const projects = useResearches();
const versions = useProofVersions();
const isMac = navigator.platform.includes('Mac');

// The draft belongs to one person in one workspace. A proof that starts from a
// study's file neither reads nor replaces it.
const home = workspaceId.value;
const draftKey =
  me.data.value && props.lean === undefined
    ? `lykeion.proof-draft:${me.data.value.id}:${home}`
    : '';
const saved = draftKey ? readJSON<Record<string, unknown>>(draftKey, {}) : {};
const text = (value: unknown) => (typeof value === 'string' ? value : '');
function startingAssignee(): Picked | null {
  if (props.agentId) return { type: 'agent', id: props.agentId };
  const a = saved.assignee as { type?: unknown; id?: unknown; teams?: { proof?: unknown } } | null;
  if (a?.type === 'agent' && text(a.id)) return { type: 'agent', id: text(a.id) };
  if (a?.type === 'team' && text(a.teams?.proof))
    return { type: 'team', teams: { proof: text(a.teams!.proof) } };
  return null;
}
const draft = reactive({
  mode:
    props.lean !== undefined || saved.mode === 'lean'
      ? ('lean' as const)
      : ('words' as 'words' | 'lean'),
  words: text(saved.words),
  lean: props.lean ?? text(saved.lean),
  assignee: startingAssignee(),
  projectId: props.projectId ?? text(saved.projectId),
  version: text(saved.version), // '' follows the default
});
const files = useAttachments(uploadAttachment, 'proof');
// The server deletes an upload no proof has taken after a day.
const uploadLife = 24 * 60 * 60 * 1000;
type SavedFile = { id?: unknown; name: string; size: number; at?: number };
files.items.value = (Array.isArray(saved.files) ? (saved.files as SavedFile[]) : [])
  .filter((f) => text(f?.name) && Number.isFinite(f.size))
  .map(({ id, name, size, at = 0 }, i) => {
    const lost = !text(id)
      ? "The upload didn't finish."
      : Date.now() - at < uploadLife
        ? ''
        : 'The upload has expired.';
    return {
      ...{ key: -1 - i, name, size, at, progress: 1 },
      ...(lost ? { error: `${name}: ${lost} Attach it again.` } : { id: text(id) }),
    };
  });
const stopSaving = watch(
  [draft, files.items],
  () => {
    if (!draftKey) return;
    writeJSON(draftKey, {
      ...draft,
      files: files.items.value.map(({ id, name, size, at }) => ({ id, name, size, at })),
    });
  },
  { deep: true },
);
watch(workspaceId, () => emit('close'), { flush: 'sync' });

const ways = {
  words: {
    name: 'In words',
    label: 'What do you want to prove?',
    placeholder:
      'What do you want to prove? For example: for every number n, there is a prime larger than n.',
    hint: 'Agents write it in Lean. You approve that before proof work starts.',
  },
  lean: {
    name: 'In Lean',
    label: 'Lean statement',
    placeholder: 'theorem my_theorem : ∀ n, ∃ p > n, Nat.Prime p',
    hint: 'Agents explain it in words. You approve both before proof work starts.',
  },
};
const hint = computed(() =>
  props.sourceStudyId && draft.mode === 'lean'
    ? 'If the file has several theorems, keep the one to prove and what it uses. You approve the final statement before proof work starts.'
    : ways[draft.mode].hint,
);
const area = ref<HTMLTextAreaElement>();
async function choose(mode: 'words' | 'lean') {
  draft.mode = mode;
  await nextTick();
  area.value?.focus();
}

const proofTeams = computed(() =>
  (teams.data.value ?? []).filter(
    (t) => t.stage === 'proof' && (t.added || t.source === 'shipped'),
  ),
);
const proofAgents = computed(() =>
  (agents.data.value ?? []).filter(
    (a) =>
      a.stage === 'proof' &&
      !a.archived_at &&
      (a.visibility === 'workspace' || a.owner_id === me.data.value?.id),
  ),
);
const nobody = computed(
  () =>
    !!teams.data.value &&
    !!agents.data.value &&
    !proofTeams.value.length &&
    !proofAgents.value.length,
);
// The built-in Team until someone else is chosen; a choice that is gone is
// left empty rather than replaced.
const assignee = computed<Picked | null>({
  get() {
    const a = draft.assignee;
    if (!a) {
      const builtIn = proofTeams.value.find((t) => t.source === 'shipped');
      return builtIn ? { type: 'team', teams: { proof: builtIn.id } } : null;
    }
    const offered =
      a.type === 'agent'
        ? proofAgents.value.some((x) => x.id === a.id)
        : proofTeams.value.some((t) => t.id === a.teams.proof);
    return offered ? a : null;
  },
  set(value) {
    draft.assignee = value;
  },
});
const assigneeGone = computed(
  () => !!draft.assignee && !!teams.data.value && !!agents.data.value && !assignee.value,
);
const range = ref<Range>({ from: 'proof', to: 'proof' });

const project = computed(() => projects.data.value?.find((p) => p.id === draft.projectId));
const projectName = computed(
  () => project.value?.name ?? (draft.projectId && !projects.data.value ? 'Project' : 'No project'),
);
const projectGone = computed(() => !!draft.projectId && !!projects.data.value && !project.value);

const version = computed(() =>
  versions.data.value?.find((v) => (draft.version ? v.lean_version === draft.version : v.default)),
);
const versionGone = computed(() => !!draft.version && !!versions.data.value && !version.value);
// A pair that is replaced while the window is open is never sent unannounced.
const versionNews = ref('');
let shown: ProofVersion | undefined;
watch(
  version,
  (now) => {
    if (!now) return;
    if (shown && now.lean_version !== shown.lean_version)
      versionNews.value = `The default version is now ${leanName(now.lean_version)} instead of ${leanName(shown.lean_version)}. Create the proof again to use it.`;
    else if (shown && now.mathlib_commit !== shown.mathlib_commit)
      versionNews.value = `${leanName(now.lean_version)} now comes with ${mathlibName(now)} instead of ${mathlibName(shown)}. Create the proof again to use it.`;
    shown = now;
  },
  { immediate: true, flush: 'sync' },
);
function pickVersion(v: ProofVersion) {
  shown = v;
  versionNews.value = '';
  draft.version = v.default ? '' : v.lean_version;
}
const versionName = computed(() =>
  draft.version || version.value
    ? leanName(draft.version || version.value!.lean_version)
    : 'Lean version',
);
const versionHint = (v: ProofVersion) =>
  [v.default && 'Default', v.ready ? 'Ready' : 'Needs setup, up to 30 minutes']
    .filter(Boolean)
    .join('. ');

const menu = ref('');
const picker = ref<InstanceType<typeof AssignPicker>>();
let trigger: HTMLElement | null = null;
async function openMenu(name: string, event: Event) {
  trigger = event.currentTarget as HTMLElement;
  menu.value = menu.value === name ? '' : name;
  picker.value?.closeMenu();
  await nextTick();
  const anchor = trigger.closest('.property-anchor');
  (
    anchor?.querySelector<HTMLElement>('[aria-checked="true"]') ??
    anchor?.querySelector<HTMLElement>('.composer-menu button')
  )?.focus();
}
function pickOption(set: () => void) {
  set();
  menu.value = '';
  trigger?.focus();
}
function outside(event: PointerEvent) {
  if (!(event.target as HTMLElement).closest('.property-anchor')) menu.value = '';
}
onMounted(() => {
  document.addEventListener('pointerdown', outside);
  // A file reads from its top; the focused field would show its end.
  if (props.lean && area.value) {
    area.value.setSelectionRange(0, 0);
    area.value.scrollTop = 0;
  }
});
onUnmounted(() => document.removeEventListener('pointerdown', outside));
function keysDown(event: KeyboardEvent) {
  if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) {
    event.preventDefault();
    void submit();
  } else if (event.key === 'Escape' && menu.value) {
    event.preventDefault();
    event.stopPropagation();
    menu.value = '';
    trigger?.focus();
  } else if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
    const open = (event.target as HTMLElement).closest('.composer-menu');
    if (!open) return;
    event.preventDefault();
    const items = [...open.querySelectorAll<HTMLElement>('button:not(:disabled)')];
    const at = items.indexOf(document.activeElement as HTMLElement);
    const next = event.key === 'ArrowDown' ? at + 1 : at < 0 ? -1 : at - 1;
    items[(next + items.length) % items.length]?.focus();
  }
}

async function pick(event: Event) {
  const input = event.target as HTMLInputElement;
  const picked = [...(input.files ?? [])];
  input.value = '';
  await files.add(picked);
}

// The list a new proof joins is read again after it is created, but that read
// can still answer without it. The created proof is put into every cached list
// it belongs to, so it shows at once.
function showCreated(created: ProofDetail) {
  if (!created?.id) return;
  const steps = Array.isArray(created.steps) ? created.steps : [];
  const row: ProofRow = {
    id: created.id,
    number: created.number,
    title: created.title,
    status: created.status,
    waiting: created.waiting ?? '',
    owner_id: created.owner_id,
    owner_name: created.owner_name,
    assignee: created.assignee,
    research_id: created.research_id,
    steps: { done: steps.filter((s) => s.done).length, total: steps.length },
    updated_at: created.updated_at,
    may_approve: created.may_approve,
  };
  client.setQueriesData<ProofRow[]>(
    {
      queryKey: [...keys.proofs(home), 'list'],
      predicate: (query) => {
        const project = query.queryKey[4];
        return project === '' || project === row.research_id;
      },
    },
    (rows) => (!rows || rows.some((p) => p.id === row.id) ? rows : [row, ...rows]),
  );
}

const busy = ref(false);
const error = ref('');
const blocked = computed(
  () =>
    busy.value ||
    !draft[draft.mode].trim() ||
    !assignee.value ||
    !version.value ||
    (!!draft.projectId && projects.isPending.value) ||
    files.uploading.value ||
    files.failed.value,
);
async function submit() {
  if (blocked.value) return;
  const chosen = version.value!;
  busy.value = true;
  error.value = '';
  versionNews.value = '';
  try {
    const created = await api<ProofDetail>(
      'POST',
      '/api/proofs',
      {
        asked: draft[draft.mode].trim(),
        asked_in: draft.mode,
        assignee: assignee.value,
        // A project deleted since it was chosen is dropped, as the pill shows.
        research_id: (projects.data.value ? project.value?.id : draft.projectId) || null,
        lean_version: chosen.lean_version,
        mathlib_commit: chosen.mathlib_commit,
        attachment_ids: files.ids.value,
        source_card_id: props.sourceStudyId ?? null,
      },
      undefined,
      { workspace: home },
    );
    stopSaving();
    if (draftKey) writeJSON(draftKey, null);
    await client.invalidateQueries({ queryKey: keys.proofs(home) });
    showCreated(created);
    if (workspaceId.value !== home) return;
    notify('Proof created.');
    emit('close');
  } catch (e) {
    if (workspaceId.value !== home) return;
    const status = e instanceof ApiError ? e.status : 0;
    // Whatever was refused, the choices reload, and each one that is gone says so.
    if (status === 409 || status === 400) {
      await versions.refetch();
      if (versionNews.value || versionGone.value) return;
    } else if (status === 404) {
      await Promise.all([teams.refetch(), agents.refetch(), projects.refetch()]);
      if (assigneeGone.value) return;
    }
    error.value =
      status === 404
        ? 'The assignee, project, study or a file is no longer available. Choose them again.'
        : (e as Error).message;
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <Modal
    v-slot="{ close }"
    title="New proof"
    class="proof-composer"
    :before-close="() => !busy"
    @close="emit('close')"
  >
    <form @submit.prevent="submit" @keydown="keysDown">
      <header class="composer-breadcrumb">
        <span>{{ workspace.data.value?.name }}</span>
        <Icon name="right" :size="12" />
        <strong>New proof</strong>
        <button type="button" class="icon-button push-right" aria-label="Close" @click="close">
          <Icon name="close" :size="15" />
        </button>
      </header>
      <div class="ways" role="group" aria-label="How to state the theorem">
        <button
          v-for="(way, mode) in ways"
          :key="mode"
          type="button"
          :aria-pressed="draft.mode === mode"
          @click="choose(mode)"
        >
          {{ way.name }}
        </button>
      </div>
      <div class="composer-body">
        <textarea
          ref="area"
          v-model="draft[draft.mode]"
          autofocus
          required
          class="composer-description"
          :class="{ 'lean-source': draft.mode === 'lean' }"
          :spellcheck="draft.mode === 'words'"
          :aria-label="ways[draft.mode].label"
          :placeholder="ways[draft.mode].placeholder"
        />
      </div>
      <div class="composer-properties">
        <div
          class="property-line"
          role="group"
          aria-label="Proof properties"
          @click.capture="fitPropertyMenu"
        >
          <AssignPicker
            ref="picker"
            v-model="assignee"
            v-model:range="range"
            proof
            one-agent
            single-stage
            default-label="Assignee"
            menu-below
            @open="menu = ''"
          />
          <div class="property-anchor">
            <button
              type="button"
              class="property-pill project-pill"
              :aria-label="`Project: ${projectName}`"
              :aria-expanded="menu === 'project'"
              @click="openMenu('project', $event)"
            >
              <Icon name="folder" :size="14" /><span>{{ projectName }}</span>
            </button>
            <div
              v-if="menu === 'project'"
              class="composer-menu project-menu"
              role="menu"
              aria-label="Choose project"
            >
              <button
                v-for="option in [{ id: '', name: 'No project' }, ...(projects.data.value ?? [])]"
                :key="option.id"
                type="button"
                role="menuitemradio"
                :aria-checked="(project?.id ?? '') === option.id"
                @click="pickOption(() => (draft.projectId = option.id))"
              >
                {{ option.name }}
              </button>
              <p v-if="projects.isError.value" role="alert">Could not load projects.</p>
            </div>
          </div>
          <div class="property-anchor">
            <button
              type="button"
              class="property-pill"
              :aria-label="`Lean version: ${versionName}`"
              :aria-expanded="menu === 'version'"
              :disabled="!versions.data.value"
              @click="openMenu('version', $event)"
            >
              <Icon name="sigma" :size="14" /><span>{{ versionName }}</span>
            </button>
            <div
              v-if="menu === 'version'"
              class="composer-menu compact-menu hint-menu"
              role="menu"
              aria-label="Choose Lean version"
            >
              <button
                v-for="v in versions.data.value ?? []"
                :key="v.lean_version"
                type="button"
                role="menuitemradio"
                :aria-checked="v === version"
                @click="pickOption(() => pickVersion(v))"
              >
                <span class="hint-option"
                  ><span>{{ leanName(v.lean_version) }}, {{ mathlibName(v) }}</span
                  ><small>{{ versionHint(v) }}</small></span
                ><Icon v-if="v === version" name="check" :size="14" />
              </button>
            </div>
          </div>
        </div>
      </div>
      <p v-if="nobody" class="composer-warning" role="status">
        No Team or agent works on proofs yet. Create a
        <RouterLink to="/teams/new">Team</RouterLink> or an
        <RouterLink to="/agents/new">agent</RouterLink> for the Proof stage.
      </p>
      <p v-if="assigneeGone && !nobody" class="composer-warning" role="alert">
        The Team or agent you chose is no longer available. Choose another.
      </p>
      <p v-if="projectGone" class="composer-warning" role="alert">
        The project you chose is no longer available. Choose another, or none.
      </p>
      <p v-if="versionGone" class="composer-warning" role="alert">
        {{ versionName }} is no longer on a machine you can use. Choose another version.
      </p>
      <p v-if="versions.isError.value && !versions.data.value" class="composer-error" role="alert">
        Couldn’t load the Lean versions.
        <button type="button" class="text-button" @click="versions.refetch()">Retry</button>
      </p>
      <p
        v-if="
          (teams.isError.value && !teams.data.value) || (agents.isError.value && !agents.data.value)
        "
        class="composer-error"
        role="alert"
      >
        Couldn’t load Teams and agents.
        <button
          type="button"
          class="text-button"
          @click="
            teams.refetch();
            agents.refetch();
          "
        >
          Retry
        </button>
      </p>
      <div v-if="files.items.value.length || files.error.value" class="composer-files">
        <ul v-if="files.items.value.length" aria-label="Files to attach">
          <li v-for="f in files.items.value" :key="f.key">
            <span class="file-name">{{ f.name }}</span>
            <small>{{ formatSize(f.size) }}</small>
            <small v-if="f.error" class="composer-error" role="alert">{{ f.error }}</small>
            <progress
              v-else-if="!f.id"
              max="1"
              :value="f.progress"
              :aria-label="`Uploading ${f.name}`"
            />
            <button
              type="button"
              class="text-button"
              :aria-label="`Remove ${f.name}`"
              @click="files.remove(f.key)"
            >
              Remove
            </button>
          </li>
        </ul>
        <p v-if="files.error.value" class="composer-error" role="alert">{{ files.error.value }}</p>
      </div>
      <p v-if="versionNews" class="composer-error" role="alert">{{ versionNews }}</p>
      <p v-if="error" class="composer-error" role="alert">{{ error }}</p>
      <footer class="composer-footer">
        <label
          class="icon-button attachment-button"
          for="composer-files-input"
          title="Attach files"
        >
          <Icon name="attachment" :size="15" /><span class="visually-hidden">Attach files</span>
        </label>
        <input
          id="composer-files-input"
          type="file"
          multiple
          class="visually-hidden"
          aria-label="Attach files"
          @change="pick"
        />
        <p class="hint">{{ hint }}</p>
        <button type="submit" class="button primary compact" :disabled="blocked">
          {{ busy ? 'Creating…' : 'Create proof' }}<kbd>{{ isMac ? '⌘' : 'Ctrl' }}</kbd>
          <kbd>↵</kbd>
        </button>
      </footer>
    </form>
  </Modal>
</template>
<style scoped src="../../ui/composer-menu.css"></style>
<style scoped src="../../ui/composer.css"></style>
<style scoped>
.proof-composer {
  width: 720px;
  max-width: calc(100vw - 32px);
  overflow: visible;
}
form {
  display: flex;
  flex-direction: column;
}
.ways {
  display: flex;
  align-self: flex-start;
  margin: 0 20px 12px;
  padding: 2px;
  border-radius: 7px;
  background: var(--border);
}
.ways button {
  padding: 3px 12px;
  border-radius: 5px;
  color: var(--muted);
  font-size: 13px;
}
.ways button[aria-pressed='true'] {
  background: var(--surface);
  color: var(--text);
}
.lean-source {
  font-family: 'JetBrains Mono Variable', ui-monospace, monospace;
  font-size: 13px;
}
.composer-warning a {
  text-decoration: underline;
}
.hint {
  flex: 1;
  margin: 0;
  color: var(--muted);
  font-size: 13px;
}
</style>
