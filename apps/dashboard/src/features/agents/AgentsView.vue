<script setup lang="ts">
import AvatarDisplay from '../../ui/AvatarDisplay.vue';
import Aristotle from '../coresearch/Aristotle.vue';
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue';
import { useRouter } from 'vue-router';
import { useAgents, useMe, useMembers, useRuntimes } from '../../api/queries';
import { workspaceId } from '../../api/session';
import type { AgentDefinition } from '../../api/types';
import Icon from '../../ui/Icon.vue';
import { backendLabel } from '../../lib/backends';
import { matchesQuery } from '../../lib/search';
import { columnName, timeAgo } from '../../lib/studies';
import { agentDisplayName, agentNameWithoutCli } from '../../lib/agent-name';
import { useMenu } from '../../ui/menu';
import AgentCreateForm from './AgentCreateForm.vue';
import AgentImport from './AgentImport.vue';
import type { ImportedAgent } from './agent-import';
import { agentAvailable as isAgentAvailable } from './availability';
const props = defineProps<{ create?: boolean }>();
const list = useAgents(),
  me = useMe(),
  members = useMembers(),
  runtimes = useRuntimes();
const router = useRouter();
const editor = ref<'' | 'create' | 'import'>(''),
  imported = ref<ImportedAgent>();
const directory = ref<HTMLElement>();
const scrollbarWidth = ref(0);
let directoryObserver: ResizeObserver | undefined;
function measureScrollbar() {
  if (directory.value) {
    const width = directory.value.offsetWidth - directory.value.clientWidth;
    scrollbarWidth.value = Number.isFinite(width) ? width : 0;
  }
}
const tab = ref<'mine' | 'all' | 'archived'>('mine'),
  search = ref(''),
  newestFirst = ref(true);
const {
  open: filterOpen,
  anchor: filterAnchor,
  trigger: filterTrigger,
  show: openFilter,
  close: closeFilter,
  keys: filterKeys,
  leave: leaveFilter,
} = useMenu();
const filterOptions = ['mine', 'all', 'archived'] as const;
function selectFilter(value: typeof tab.value) {
  tab.value = value;
  closeFilter(true);
}
const {
  open: newOpen,
  anchor: newAnchor,
  trigger: newTrigger,
  show: openNew,
  close: closeNew,
  keys: newKeys,
  leave: leaveNew,
} = useMenu();
onMounted(() => {
  if (directory.value && typeof ResizeObserver !== 'undefined') {
    directoryObserver = new ResizeObserver(measureScrollbar);
    directoryObserver.observe(directory.value);
  }
  measureScrollbar();
});
onUnmounted(() => {
  directoryObserver?.disconnect();
});
watch(() => list.data.value?.length, () => nextTick(measureScrollbar));
const inTab = (a: AgentDefinition, t: typeof tab.value) =>
  t === 'archived'
    ? !!a.archived_at
    : !a.archived_at && (t === 'all' || a.owner_id === me.data.value?.id);
const count = (t: typeof tab.value) => (list.data.value ?? []).filter((a) => inTab(a, t)).length;
const rows = computed(() =>
  (list.data.value ?? [])
    .filter(
      (a) =>
        inTab(a, tab.value) &&
        matchesQuery(`${a.name} ${agentDisplayName(a.name)} ${a.description}`, search.value),
    )
    .sort((a, b) => (newestFirst.value ? -1 : 1) * a.updated_at.localeCompare(b.updated_at)),
);
const owner = (id: string) => members.data.value?.find((m) => m.user_id === id);
const agentAvailable = (agent: AgentDefinition) =>
  isAgentAvailable(agent, runtimes.data.value ?? [], me.data.value?.id);
watch(workspaceId, () => {
  editor.value = '';
  closeFilter();
  closeNew();
});
// The menu gives its button focus first, so that closing the screen returns there.
function edit(screen: 'create' | 'import') {
  if (newOpen.value) closeNew(true);
  imported.value = undefined;
  editor.value = screen;
}
watch(() => props.create, (create) => {
  if (create) edit('create');
}, { immediate: true });
function closeEditor() {
  editor.value = '';
  if (props.create) void router.replace('/agents');
}
function opened(id: string) {
  editor.value = '';
  void router.push('/agents/' + id);
}
</script>
<template>
  <section ref="directory" class="directory-page agent-directory" :style="{ '--agent-scrollbar-width': `${scrollbarWidth}px` }">
    <Teleport defer to="#page-header-actions">
      <div ref="newAnchor" class="menu-anchor" @focusout="leaveNew">
        <button
          ref="newTrigger"
          class="button primary directory-header-action"
          aria-haspopup="menu"
          :aria-expanded="newOpen"
          aria-controls="new-agent-menu"
          @click="newOpen ? closeNew(true) : openNew()"
          @keydown.down.prevent="openNew('first')"
          @keydown.up.prevent="openNew('last')"
        >
          <Icon name="plus" :size="14" />New agent<Icon name="down" :size="12" />
        </button>
        <div
          v-if="newOpen"
          id="new-agent-menu"
          class="agent-filter-menu new-agent-menu"
          role="menu"
          aria-label="New agent"
          @keydown="newKeys"
        >
          <button role="menuitem" tabindex="-1" @click="edit('create')">
            <Icon name="plus" :size="14" /><span
              >Create agent<small>Start from an empty form</small></span
            >
          </button>
          <button role="menuitem" tabindex="-1" @click="edit('import')">
            <Icon name="download" :size="14" /><span
              >Import agent<small>From Claude Code, Codex and others</small></span
            >
          </button>
        </div>
      </div>
    </Teleport>
      <div v-if="list.data.value?.length" class="agent-toolbar">
        <label class="agent-search"
          ><Icon name="search" :size="14" /><input
            v-model="search"
            placeholder="Search agents..."
            aria-label="Search agents"
        /></label>
        <div ref="filterAnchor" class="agent-filter menu-anchor" @focusout="leaveFilter">
          <button
            ref="filterTrigger"
            class="button"
            :class="{ active: tab !== 'mine' }"
            aria-haspopup="menu"
            :aria-expanded="filterOpen"
            aria-controls="agent-filter-menu"
            @click="filterOpen ? closeFilter(true) : openFilter()"
            @keydown.down.prevent="openFilter('first')"
            @keydown.up.prevent="openFilter('last')"
          >
            <Icon name="filter" :size="14" />Filter
          </button>
          <div
            v-if="filterOpen"
            id="agent-filter-menu"
            class="agent-filter-menu"
            role="menu"
            aria-label="Filter agents"
            @keydown="filterKeys"
          >
            <button
              v-for="t in filterOptions"
              :key="t"
              role="menuitemradio"
              :aria-checked="tab === t"
              tabindex="-1"
              @click="selectFilter(t)"
            >
              <span class="filter-check"><Icon v-if="tab === t" name="check" :size="12" /></span
              ><span>{{ t[0]!.toUpperCase() + t.slice(1) }}</span
              ><small>{{ count(t) }}</small>
            </button>
          </div>
        </div>
        <button class="button agent-sort" @click="newestFirst = !newestFirst">
          <Icon name="up" :size="13" :class="{ 'sort-descending': newestFirst }" />Last updated
        </button>
      </div>
      <div v-if="list.data.value?.length" class="agent-table" role="table" aria-label="Agents">
        <div class="agent-row agent-head" role="row">
          <span role="columnheader">Name</span><span role="columnheader">Owner</span
          ><span role="columnheader">Stage</span><span role="columnheader">Harness</span
          ><span role="columnheader" aria-sort="descending"
            ><span class="directory-last-value">Last updated</span></span
          >
        </div>
        <RouterLink
          v-for="a in rows"
          :key="a.id"
          :to="'/agents/' + a.id"
          class="agent-row"
          role="row"
          ><span class="agent-cell" role="cell"
            ><span
              class="avatar"
              :class="{ 'aristotle-avatar': !a.avatar_url && a.built_in_key === 'aristotle' }"
              ><AvatarDisplay
                v-if="a.avatar_url"
                :value="a.avatar_url.slice(6)"
                :size="20"
              /><Aristotle v-else-if="a.built_in_key === 'aristotle'" still /><Icon
                v-else-if="a.source === 'built_in' || a.built_in_key"
                name="bot"
                :size="18"
              /><template v-else>{{ agentDisplayName(a.name)[0] }}</template>
              <span v-if="!a.archived_at" class="avatar-active-dot" :class="{ inactive: !agentAvailable(a) }" role="img" :aria-label="agentAvailable(a) ? 'Active' : 'Inactive'" :title="agentAvailable(a) ? 'Active' : 'Inactive'"></span></span
            ><span
              ><b
                >{{ agentNameWithoutCli(a.name, a.harness)
                }}<i
                  v-if="
                    a.owner_id === me.data.value?.id && a.source !== 'built_in' && !a.built_in_key
                  "
                  class="you-badge"
                  >You</i
                ></b
              ><small>{{ a.description }}</small></span
            ></span
          ><span role="cell" class="agent-owner"
            ><span class="avatar small">{{
              (owner(a.owner_id)?.name || owner(a.owner_id)?.email || '?')[0]
            }}</span
            ><span
              class="agent-owner-name"
              :title="owner(a.owner_id)?.name || owner(a.owner_id)?.email || 'Former member'"
              >{{ owner(a.owner_id)?.name || owner(a.owner_id)?.email || 'Former member' }}</span
            ></span
          ><span role="cell"
            ><template v-if="a.stage">{{ columnName(a.stage) }}</template
            ><template v-else
              >No stage<button
                v-if="!a.laboratory && a.built_in_key !== 'aristotle'"
                type="button"
                class="text-button agent-choose-stage"
                @click.prevent.stop="router.push({ path: '/agents/' + a.id, query: { tab: 'settings', field: 'stage' } })"
              >
                Choose a stage
              </button></template
            ></span
          ><span role="cell">{{ backendLabel(a.harness) }}</span
          ><span role="cell"
            ><span class="directory-last-value">{{ timeAgo(a.updated_at) }}</span></span
          ></RouterLink
        >
        <p v-if="!rows.length" class="agent-none">No matching agents</p>
      </div>
      <div v-if="list.isSuccess.value && !list.data.value?.length" class="directory-empty">
        <Icon name="bot" :size="30" />
        <h2>No agents yet</h2>
        <p>Create a profile to assign responsibility for a study.</p>
        <div class="agent-empty-actions">
          <button class="button" @click="edit('create')">Create agent</button>
          <button class="button" @click="edit('import')">Import agent</button>
        </div>
      </div>
    <p v-if="list.error.value" class="inline-error" role="alert">
      {{ list.error.value.message }}
      <button @click="list.refetch()">Retry</button>
    </p>
    <AgentImport v-if="editor === 'import' && !imported" @picked="imported = $event" @close="closeEditor" />
    <AgentCreateForm
      v-else-if="editor"
      :imported="imported"
      @back="imported = undefined"
      @close="closeEditor"
      @created="opened"
    />
  </section>
</template>
<style src="../../ui/directory.css" />

<style scoped>
.agent-directory .agent-row > :not(:first-child) {
  text-align: center;
}
.agent-directory {
  --directory-columns: minmax(240px, 1fr) repeat(3, 122px) 128px;
}
.agent-directory .agent-row > :last-child {
  text-align: right;
}
.agent-directory .directory-last-value {
  display: inline-block;
  width: 80px;
  text-align: center;
}
.agent-directory .agent-owner {
  justify-content: center;
}
.agent-directory :deep(dialog.modal) {
  width: 440px;
}
.agent-directory {
  padding: 4px 20px 32px;
}
.agent-filter {
  margin-left: auto;
}
.agent-directory .agent-toolbar {
  padding-inline: 0;
  margin-right: calc(-1 * var(--agent-scrollbar-width, 0px));
}
.agent-sort {
  margin-left: 0;
}
.agent-filter-menu {
  position: absolute;
  z-index: 40;
  top: calc(100% + 4px);
  right: 0;
  min-width: 152px;
  padding: 4px;
  background: var(--fill-menu);
  border: 1px solid #ffffff55;
  border-radius: 8px;
  box-shadow: 0 6px 16px #00000012;
  color: var(--text);
  font-size: 14px;
}
.agent-filter-menu > button {
  display: flex;
  align-items: center;
  gap: 7px;
  width: 100%;
  min-height: 28px;
  padding: 4px 6px;
  text-align: left;
  border-radius: 4px;
  white-space: nowrap;
}
.agent-filter-menu > button:hover,
.agent-filter-menu > button:focus-visible {
  background: #00000008;
  outline: 0;
}
.new-agent-menu > button {
  align-items: flex-start;
  gap: 10px;
  padding: 8px 10px;
}
.new-agent-menu svg {
  margin-top: 3px;
}
.new-agent-menu small {
  display: block;
  margin: 2px 0 0;
}
.agent-empty-actions {
  display: flex;
  gap: 8px;
}
.filter-check {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 12px;
  flex: none;
}
.agent-filter-menu small {
  margin-left: auto;
  color: var(--muted);
  font-size: 12px;
}
</style>

<style scoped>
.agent-cell > .avatar {
  position: relative;
  overflow: visible;
}
.avatar-active-dot {
  position: absolute;
  right: 0;
  bottom: 0;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: #39a35a;
}
.avatar-active-dot.inactive {
  background: var(--error);
}
.avatar.aristotle-avatar {
  background: var(--palette-accent);
}
.avatar :deep(.aristotle-art) {
  width: 28px;
  height: 28px;
}
</style>
