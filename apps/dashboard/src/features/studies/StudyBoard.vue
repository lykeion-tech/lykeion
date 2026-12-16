<script setup lang="ts">
import {
  computed,
  nextTick,
  onMounted,
  onUnmounted,
  reactive,
  ref,
  watch,
  type Directive,
} from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { api, ApiError } from '../../api/client';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import { useRouter } from 'vue-router';
import { Columns3, List, FunnelX } from '@lucide/vue';
import Icon from '../../ui/Icon.vue';
import FilterButton from '../../ui/FilterButton.vue';
import ProposalComposer from './ProposalComposer.vue';
import ProjectEmptyState from '../projects/ProjectEmptyState.vue';
import ProjectPicker from '../projects/ProjectPicker.vue';
import CliIcon from '../coresearch/CliIcon.vue';
import { backendLabel } from '../../lib/backends';
import AvatarDisplay from '../../ui/AvatarDisplay.vue';
import Aristotle from '../coresearch/Aristotle.vue';
import { startConversationDraft } from '../coresearch/aristotle';
import {
  useAgents,
  useCards,
  useStudyProposals,
  useTeams,
  useMe,
  useMembers,
  useResearches,
  useWorkspace,
} from '../../api/queries';
import type { Card, StudyProposal } from '../../api/types';
import { agentDisplayName } from '../../lib/agent-name';
import {
  blockBadge,
  boardColumns,
  columnName,
  endLabel,
  filterCategories as categories,
  filterOptions,
  boardColumnOf,
  groupByColumn,
  boardActivity,
  matchesFilters,
  roleLabel,
  stages,
  stateLabel,
  studyNumber,
  studyDisplayTitle,
  timeAgo,
  type FilterCategory as Category,
  type StudyFilters,
} from '../../lib/studies';
import { readJSON, writeJSON } from '../../storage';
import { notify } from '../../state/notice';
import { useStudyComposer } from '../../state/study-composer';

const smokePreview = import.meta.env.DEV && import.meta.env.VITE_LYK_SMOKE_PREVIEW === '1';
const scoringUnavailable = 'Waiting for scoring: it is unavailable. Lykeion keeps retrying.';

const metadataObservers = new WeakMap<
  HTMLElement,
  { resize?: ResizeObserver; mutation?: MutationObserver }
>();
const vMetadataRows: Directive<HTMLElement> = {
  mounted(el) {
    const update = () => {
      const assignee = el.querySelector<HTMLElement>('.card-assignee');
      const owner = el.querySelector<HTMLElement>('.card-owner-separated');
      owner?.classList.toggle(
        'same-row',
        !!assignee && Math.abs(assignee.offsetTop - owner.offsetTop) < 2,
      );
    };
    const resize = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(update);
    const mutation =
      typeof MutationObserver === 'undefined' ? undefined : new MutationObserver(update);
    resize?.observe(el);
    mutation?.observe(el, { childList: true, subtree: true, characterData: true });
    metadataObservers.set(el, { resize, mutation });
    update();
  },
  updated(el) {
    const assignee = el.querySelector<HTMLElement>('.card-assignee');
    const owner = el.querySelector<HTMLElement>('.card-owner-separated');
    owner?.classList.toggle(
      'same-row',
      !!assignee && Math.abs(assignee.offsetTop - owner.offsetTop) < 2,
    );
  },
  unmounted(el) {
    const observers = metadataObservers.get(el);
    observers?.resize?.disconnect();
    observers?.mutation?.disconnect();
    metadataObservers.delete(el);
  },
};
const props = withDefaults(defineProps<{ projectId?: string; scope?: 'workspace' | 'mine' }>(), {
  scope: 'workspace',
});
const router = useRouter();
const { openComposer } = useStudyComposer();
const cards = useCards();
const proposals = useStudyProposals();
const needsUpgrade = computed(
  () => proposals.error.value instanceof ApiError && proposals.error.value.status === 404,
);
const teams = useTeams('', '');
const proposalEditor = ref<StudyProposal>();
function proposalAssignee(p: StudyProposal) {
  const a = p.assignee;
  if (a.type === 'agent')
    return agents.data.value?.find((agent) => agent.id === a.agent_id)?.name ?? 'Unavailable agent';
  if (!a.pack_id) return 'Unassigned';
  return teams.data.value?.find((team) => team.id === a.pack_id)?.name ?? 'Unavailable Team';
}
const me = useMe();
const members = useMembers();
const agents = useAgents();
const researches = useResearches();
const workspace = useWorkspace();
const client = useQueryClient();
const actionError = ref('');
const studyMenuTrigger = ref<HTMLElement>();
const studyMenu = ref<{
  id: string;
  x: number;
  y: number;
  alignRight: boolean;
  proposal?: StudyProposal;
} | null>(null);
const deletingProposal = ref(false);
const projectStudyId = ref('');
const projectBusy = ref(false);
const projectPanel = ref<HTMLElement>();
const projectStudy = computed(() => all.value.find((card) => card.id === projectStudyId.value));
const projectProposal = computed(() =>
  studyMenu.value?.proposal
    ? proposals.data.value?.find((proposal) => proposal.id === projectStudyId.value)
    : undefined,
);
let workspaceGeneration = 0;
watch(
  workspaceId,
  () => {
    workspaceGeneration++;
    proposalEditor.value = undefined;
    actionError.value = '';
    studyMenu.value = null;
    deletingProposal.value = false;
    projectStudyId.value = '';
    projectBusy.value = false;
  },
  { flush: 'sync' },
);
onUnmounted(() => {
  workspaceGeneration++;
});

function openStudyMenu(
  event: MouseEvent | KeyboardEvent,
  card: Card | StudyProposal,
  fromButton = false,
) {
  if (projectBusy.value) return;
  event.preventDefault();
  closeMenus();
  if (projectStudyId.value) closeProjectPicker(false, false);
  studyMenuTrigger.value = event.currentTarget as HTMLElement;
  const rect = studyMenuTrigger.value.getBoundingClientRect();
  studyMenu.value = {
    id: card.id,
    proposal: 'revision' in card ? card : undefined,
    x: fromButton
      ? Math.min(rect.right, window.innerWidth - 8)
      : event instanceof MouseEvent
        ? event.clientX
        : rect.left + 60,
    y: fromButton ? rect.bottom + 4 : event instanceof MouseEvent ? event.clientY : rect.bottom,
    alignRight: fromButton,
  };
  void nextTick(() => {
    const menu = document.querySelector<HTMLElement>('.study-menu');
    if (!menu || !studyMenu.value) return;
    const bounds = menu.getBoundingClientRect();
    studyMenu.value.x +=
      Math.max(0, 8 - bounds.left) - Math.max(0, bounds.right - window.innerWidth + 8);
    studyMenu.value.y -= Math.max(0, bounds.bottom - window.innerHeight + 8);
    menu.querySelector('button')?.focus();
  });
}
function placeProjectPicker() {
  const panel = projectPanel.value;
  const menu = studyMenu.value;
  if (!panel || !menu) return;
  const bounds = studyMenuTrigger.value?.getBoundingClientRect();
  const right = menu.alignRight && bounds ? bounds.right : menu.x + panel.offsetWidth;
  const top = menu.alignRight && bounds ? bounds.bottom + 4 : menu.y;
  panel.style.left = `${Math.max(8, Math.min(right - panel.offsetWidth, window.innerWidth - panel.offsetWidth - 8))}px`;
  panel.style.top = `${Math.max(8, Math.min(top, window.innerHeight - panel.offsetHeight - 8))}px`;
}
watch(actionError, placeProjectPicker, { flush: 'post' });
async function openProjectPicker(id: string) {
  actionError.value = '';
  projectStudyId.value = id;
  await nextTick();
  if (projectStudyId.value !== id) return;
  projectPanel.value?.showPopover();
  placeProjectPicker();
  projectPanel.value?.querySelector('input')?.focus();
}
function closeProjectPicker(back = false, restore = true) {
  projectStudyId.value = '';
  actionError.value = '';
  if (!back) studyMenu.value = null;
  if (restore) {
    void nextTick(() => {
      if (back) document.querySelector<HTMLButtonElement>('.study-menu button')?.focus();
      else studyMenuTrigger.value?.focus();
    });
  }
}
async function updateStudyProject(
  change: { research_id: string | null } | { new_project_name: string },
) {
  const proposal = projectProposal.value;
  const study = proposal ?? projectStudy.value;
  if (!study || projectBusy.value) return;
  const workspace = workspaceId.value;
  const generation = workspaceGeneration;
  const current = () => workspaceGeneration === generation && workspaceId.value === workspace;
  projectBusy.value = true;
  actionError.value = '';
  try {
    if (proposal && 'research_id' in change) {
      await api(
        'PATCH',
        `/api/study-proposals/${proposal.id}/project`,
        { revision: proposal.revision, project_id: change.research_id },
        undefined,
        { workspace },
      );
    } else if (!proposal) {
      await api('PATCH', `/api/cards/${study.id}/properties`, change, undefined, { workspace });
    } else {
      return;
    }
    if (!current()) return;
    await Promise.all(
      [
        keys.cards(workspace),
        keys.proposals(workspace),
        keys.card(workspace, study.id),
        keys.researches(workspace),
        keys.researchDetails(workspace),
      ].map((queryKey) => client.invalidateQueries({ queryKey })),
    );
    if (current()) closeProjectPicker();
  } catch (e) {
    if (current()) {
      actionError.value = (e as Error).message;
      if (proposal && e instanceof ApiError && e.status === 409)
        await client.invalidateQueries({ queryKey: keys.proposals(workspace) });
    }
  } finally {
    if (current()) projectBusy.value = false;
  }
}
async function removeStudy(id: string) {
  studyMenu.value = null;
  const card = all.value.find((c) => c.id === id);
  if (!card || !confirm(`Delete ${number(card)} “${card.title}”? This cannot be undone.`)) return;
  const workspace = workspaceId.value;
  const ownScope = workspaceGeneration;
  const key = keys.cards(workspace);
  const current = () => workspaceGeneration === ownScope && workspaceId.value === workspace;
  actionError.value = '';
  try {
    await api('DELETE', `/api/cards/${id}`);
    if (current()) await client.invalidateQueries({ queryKey: key });
  } catch (e) {
    if (current()) actionError.value = (e as Error).message;
  }
}
async function removeProposal(proposal: StudyProposal) {
  if (deletingProposal.value) return;
  studyMenu.value = null;
  studyMenuTrigger.value?.focus();
  if (!confirm('Delete this To-do? This cannot be undone.')) return;
  const workspace = workspaceId.value;
  const generation = workspaceGeneration;
  const current = () => workspaceGeneration === generation && workspaceId.value === workspace;
  const queryKey = keys.proposals(workspace);
  deletingProposal.value = true;
  actionError.value = '';
  try {
    await api(
      'DELETE',
      `/api/study-proposals/${proposal.id}?revision=${proposal.revision}`,
      undefined,
      undefined,
      { workspace },
    );
    await client.invalidateQueries({ queryKey });
  } catch (e) {
    if (current()) {
      actionError.value = (e as Error).message;
      if (e instanceof ApiError && e.status === 409) void client.invalidateQueries({ queryKey });
    }
  } finally {
    if (current()) deletingProposal.value = false;
  }
}

type Display = { mode: 'Board' | 'List'; properties: string[] };
const propertyNames = ['Question', 'Owner', 'Assignee', 'Deadline', 'Project', 'Role', 'Updated'];
const displayKey = props.projectId ? 'lykeion.project-display' : 'lykeion.study-display';
const saved = readJSON<Partial<Display>>(displayKey, {});
const display = reactive<Display>({
  mode: saved.mode === 'List' ? 'List' : 'Board',
  properties: Array.isArray(saved.properties) ? saved.properties : [...propertyNames],
});
watch(
  display,
  (value) => {
    if (!writeJSON(displayKey, value)) notify('Display preferences could not be saved.');
  },
  { deep: true },
);

const hiddenPropertyCount = computed(
  () => propertyNames.filter((name) => !display.properties.includes(name)).length,
);

const popup = ref('');
const submenu = ref<Category | null>(null);
const filters = ref<StudyFilters>({});
const menuRoot = ref<HTMLElement>();
const trigger = ref<HTMLElement>();
const categoryIcons: Record<Category, string> = {
  Column: 'columns',
  State: 'circle',
  Flag: 'flag',
  Owner: 'users',
};
const all = computed(() =>
  (cards.data.value ?? []).filter(
    (c) =>
      (!props.projectId || c.research_id === props.projectId) &&
      (props.scope === 'workspace' ||
        (Boolean(me.data.value?.id) && c.owner_id === me.data.value?.id)),
  ),
);
const number = (c: Card) => studyNumber(workspace.data.value, c);
function ownerName(id: string) {
  const m = members.data.value?.find((x) => x.user_id === id);
  return m ? m.name || m.email : 'Former member';
}
function assigneeName(card: Card) {
  if (card.assignee_type === 'team') return 'Team';
  if (!card.assignee_id) return 'Unassigned';
  if (card.assignee_type === 'member') return ownerName(card.assignee_id);
  return agentDisplayName(
    agents.data.value?.find((agent) => agent.id === card.assignee_id)?.name ?? 'Unavailable agent',
  );
}
function assignedAgent(card: Card) {
  return card.assignee_type === 'agent'
    ? agents.data.value?.find((agent) => agent.id === card.assignee_id)
    : undefined;
}
function cardStateLabel(card: Card) {
  return card.state === 'done' || (card.state === 'working' && !card.agent_running)
    ? ''
    : stateLabel(card);
}
function finalStage(card: Card) {
  if (
    card.state === 'done' &&
    !card.ending &&
    card.board_column === 'validation' &&
    card.scope_from === 'grounding' &&
    card.scope_to === 'validation'
  )
    return 'Full study';
  return boardColumnOf(card) === 'done' && stages.includes(card.board_column)
    ? columnName(card.board_column)
    : '';
}
const options = (category: Category) =>
  category === 'Owner'
    ? (members.data.value ?? []).map((m) => ({ value: m.user_id, label: m.name || m.email }))
    : category === 'Column'
      ? [{ value: 'todo', label: 'To-do' }, ...filterOptions.Column]
      : filterOptions[category];
const scopedProposals = computed(() =>
  (proposals.data.value ?? []).filter(
    (p) =>
      (!props.projectId || p.project_id === props.projectId) &&
      (props.scope !== 'mine' || p.owner_id === me.data.value?.id),
  ),
);
const noStudies = computed(
  () =>
    cards.isSuccess.value &&
    proposals.isSuccess.value &&
    !all.value.length &&
    !scopedProposals.value.length,
);
const emptyProject = computed(() => Boolean(props.projectId) && noStudies.value);
// My studies waits for the user: until then its filter matches nothing.
const emptyWorkspace = computed(
  () =>
    !props.projectId &&
    noStudies.value &&
    (props.scope === 'workspace' || Boolean(me.data.value?.id)),
);
const matchingProposals = computed(() =>
  scopedProposals.value.filter(
    (p) =>
      (!filters.value.Owner?.length || filters.value.Owner.includes(p.owner_id)) &&
      (!filters.value.Column?.length || filters.value.Column.includes('todo')) &&
      !filters.value.State?.length &&
      !filters.value.Flag?.length,
  ),
);
const matchingCards = computed(() => all.value.filter((c) => matchesFilters(c, filters.value)));
const waitingCount = computed(() => boardActivity(matchingCards.value).waiting);
const runningStudyCount = computed(
  () =>
    matchingCards.value.filter((card) => card.running_clis?.length ?? card.agent_running).length,
);
const runningStudyLabel = computed(
  () => `${runningStudyCount.value} ${runningStudyCount.value === 1 ? 'study' : 'studies'} running`,
);
const workingGroups = computed(() => {
  const groups = new Map<string, { key: string; harnesses: string[]; name: string }>();
  for (const card of matchingCards.value) {
    for (const run of card.running_clis ?? []) {
      const team = card.teams?.[run.board_column];
      const key = team ? `team:${team.pack_id}` : `study:${card.id}`;
      const group = groups.get(key);
      if (group) {
        if (!group.harnesses.includes(run.harness)) group.harnesses.push(run.harness);
      } else {
        groups.set(key, {
          key,
          harnesses: [run.harness],
          name: team?.name || studyDisplayTitle(card.title || card.question),
        });
      }
    }
  }
  return [...groups.values()];
});
const workingGroupLabel = (group: { name: string; harnesses: string[] }) =>
  `${group.name}: ${group.harnesses.map(backendLabel).join(', ')}`;
const workingDescription = computed(() => workingGroups.value.map(workingGroupLabel).join('; '));
const visible = matchingCards;
const grouped = computed(() => groupByColumn(visible.value));
const activeFilterCount = computed(() =>
  Object.values(filters.value).reduce((sum, items) => sum + (items?.length ?? 0), 0),
);
const listGroups = computed(() =>
  boardColumns.map((c) => ({
    ...c,
    cards: grouped.value[c.id],
  })),
);
const collapsedGroups = ref<string[]>([]);
function toggleGroup(id: string) {
  collapsedGroups.value = collapsedGroups.value.includes(id)
    ? collapsedGroups.value.filter((x) => x !== id)
    : [...collapsedGroups.value, id];
}
function toggleFilter(category: Category, value: string) {
  const selected = filters.value[category] ?? [];
  filters.value = {
    ...filters.value,
    [category]: selected.includes(value)
      ? selected.filter((x) => x !== value)
      : [...selected, value],
  };
}
function toggleProperty(name: string) {
  display.properties = display.properties.includes(name)
    ? display.properties.filter((x) => x !== name)
    : [...display.properties, name];
}
function open(id: string) {
  studyMenu.value = null;
  void router.push((props.scope === 'mine' ? '/my-studies/' : '/studies/') + id);
}
function closeMenus() {
  popup.value = '';
  submenu.value = null;
}
async function menu(name: string, event: Event) {
  trigger.value = event.currentTarget as HTMLElement;
  popup.value = popup.value === name ? '' : name;
  submenu.value = null;
  await nextTick();
  if (event instanceof KeyboardEvent || (event instanceof MouseEvent && event.detail === 0))
    menuRoot.value?.querySelector<HTMLElement>('button:not([disabled])')?.focus();
}
function dismiss(e: Event) {
  if (!(e.target as HTMLElement).closest('.menu-anchor')) closeMenus();
  if ((e.target as HTMLElement).closest('.study-menu, .study-project-popover')) return;
  if (projectStudyId.value) {
    if (!projectBusy.value) closeProjectPicker(false, false);
  } else studyMenu.value = null;
}
function key(e: KeyboardEvent) {
  if (e.key === 'Escape' && projectStudyId.value) {
    if (!projectBusy.value) closeProjectPicker();
    return;
  }
  if (e.key === 'Escape' && studyMenu.value) {
    studyMenu.value = null;
    studyMenuTrigger.value?.focus();
  }
  if (!popup.value || e.key !== 'Escape') return;
  e.preventDefault();
  if (submenu.value) {
    const category = submenu.value;
    submenu.value = null;
    void nextTick(() =>
      menuRoot.value?.querySelector<HTMLElement>(`[data-category="${category}"]`)?.focus(),
    );
  } else {
    closeMenus();
    trigger.value?.focus();
  }
}
function menuKeys(e: KeyboardEvent) {
  const target = e.target as HTMLElement;
  if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) {
    e.preventDefault();
    const scope = target.closest('[role=menu]') ?? menuRoot.value;
    const buttons = [
      ...(scope?.querySelectorAll<HTMLButtonElement>(
        ':scope > button:not([disabled]), :scope > .category > button:not([disabled]), :scope > .property-options > button:not([disabled])',
      ) ?? []),
    ];
    const index = buttons.indexOf(target as HTMLButtonElement);
    buttons[
      e.key === 'Home'
        ? 0
        : e.key === 'End'
          ? buttons.length - 1
          : (index + (e.key === 'ArrowDown' ? 1 : -1) + buttons.length) % buttons.length
    ]?.focus();
  }
  if (e.key === 'ArrowRight' && target.dataset.category) {
    e.preventDefault();
    submenu.value = target.dataset.category as Category;
    void nextTick(() =>
      menuRoot.value?.querySelector<HTMLElement>('.filter-submenu button')?.focus(),
    );
  }
  if (e.key === 'ArrowLeft' && submenu.value) {
    e.preventDefault();
    const category = submenu.value;
    submenu.value = null;
    void nextTick(() =>
      menuRoot.value?.querySelector<HTMLElement>(`[data-category="${category}"]`)?.focus(),
    );
  }
}
onMounted(() => {
  document.addEventListener('click', dismiss);
  window.addEventListener('keydown', key);
  window.addEventListener('resize', placeProjectPicker);
  window.addEventListener('scroll', placeProjectPicker, true);
});
onUnmounted(() => {
  document.removeEventListener('click', dismiss);
  window.removeEventListener('keydown', key);
  window.removeEventListener('resize', placeProjectPicker);
  window.removeEventListener('scroll', placeProjectPicker, true);
});
</script>
<template>
  <ProposalComposer
    v-if="proposalEditor"
    :proposal="proposalEditor"
    @close="proposalEditor = undefined"
    @started="
      (id) => {
        proposalEditor = undefined;
        open(id);
      }
    "
  />
  <div class="study-toolbar">
    <div class="toolbar-group push-right">
      <div class="working-control">
        <span
          class="button compact working-chip"
          role="status"
          :aria-label="
            cards.isSuccess.value
              ? `${runningStudyLabel}${waitingCount ? `, ${waitingCount} waiting` : ''}`
              : 'Agent activity unavailable'
          "
          :aria-description="workingDescription || undefined"
        >
          <span v-if="workingGroups.length" class="working-icons" aria-hidden="true">
            <span
              v-for="group in workingGroups.slice(0, 3)"
              :key="group.key"
              class="working-icon"
              :title="workingGroupLabel(group)"
            >
              <span
                v-for="harness in group.harnesses"
                :key="harness"
                :data-cli="harness"
                class="working-cli"
              >
                <CliIcon :cli="harness" />
              </span>
            </span>
            <span v-if="workingGroups.length > 3" class="working-icon working-overflow"
              >+{{ workingGroups.length - 3 }}</span
            >
          </span>
          {{ cards.isSuccess.value ? runningStudyLabel : '— studies running'
          }}<template v-if="cards.isSuccess.value && waitingCount"
            >, {{ waitingCount }} waiting</template
          >
        </span>
      </div>
      <div class="menu-anchor">
        <FilterButton
          :expanded="popup === 'filter'"
          :count="activeFilterCount"
          @click="menu('filter', $event)"
          @keydown.down.prevent="menu('filter', $event)"
        />
        <div
          v-if="popup === 'filter'"
          ref="menuRoot"
          class="board-menu filter-menu"
          role="menu"
          aria-label="Filter"
          @keydown="menuKeys"
        >
          <div v-for="category in categories" :key="category" class="category">
            <button
              role="menuitem"
              :data-category="category"
              aria-haspopup="menu"
              :aria-expanded="submenu === category"
              @mouseenter="submenu = category"
              @click="submenu = category"
            >
              <Icon :name="categoryIcons[category]" :size="14" />{{ category
              }}<Icon name="right" class="push-right" :size="12" />
            </button>
            <div
              v-if="submenu === category"
              class="board-menu filter-submenu"
              role="menu"
              :aria-label="category"
            >
              <button
                v-for="option in options(category)"
                :key="option.value"
                role="menuitemcheckbox"
                :aria-checked="filters[category]?.includes(option.value) || false"
                @click="toggleFilter(category, option.value)"
              >
                <span class="menu-check"
                  ><Icon
                    v-if="filters[category]?.includes(option.value)"
                    name="check"
                    :size="12" /></span
                ><span
                  v-if="category === 'Column'"
                  class="stage-dot"
                  :class="'status-' + option.value"
                /><span>{{ option.label }}</span>
              </button>
            </div>
          </div>
          <button
            v-if="activeFilterCount"
            role="menuitem"
            class="clear-filters"
            @click="
              filters = {};
              closeMenus();
            "
          >
            Clear filters
          </button>
        </div>
      </div>
      <div class="menu-anchor">
        <button
          class="button compact"
          aria-label="Display"
          :aria-description="
            hiddenPropertyCount ? `${hiddenPropertyCount} card properties hidden` : undefined
          "
          :title="hiddenPropertyCount ? `Display · ${hiddenPropertyCount} hidden` : 'Display'"
          :aria-expanded="popup === 'display'"
          @click="menu('display', $event)"
          @keydown.down.prevent="menu('display', $event)"
        >
          <Icon name="filters" :size="14" />
        </button>
        <div
          v-if="popup === 'display'"
          ref="menuRoot"
          class="board-menu display-popover"
          @keydown="menuKeys"
        >
          <span class="display-caption">Card properties</span>
          <div class="property-options">
            <button
              v-for="name in propertyNames"
              :key="name"
              role="switch"
              :aria-checked="display.properties.includes(name)"
              @click="toggleProperty(name)"
            >
              <span>{{ name }}</span>
              <span class="property-switch" aria-hidden="true"></span>
            </button>
          </div>
          <button
            v-if="hiddenPropertyCount"
            class="clear-filters"
            @click="display.properties = [...propertyNames]"
          >
            Reset
          </button>
        </div>
      </div>
      <button
        class="button compact"
        :aria-label="display.mode"
        :title="display.mode"
        @click="display.mode = display.mode === 'Board' ? 'List' : 'Board'"
      >
        <component
          :is="display.mode === 'Board' ? Columns3 : List"
          :size="14"
          :stroke-width="1.7"
          aria-hidden="true"
        />
      </button>
    </div>
  </div>
  <div v-if="activeFilterCount" class="filter-summary">
    <template v-for="category in categories" :key="category"
      ><button
        v-for="value in filters[category]"
        :key="value"
        class="filter-chip"
        @click="toggleFilter(category, value)"
      >
        {{ category }}: {{ options(category).find((o) => o.value === value)?.label ?? value
        }}<Icon name="close" :size="11" /></button></template
    ><button class="text-button" @click="filters = {}">Clear</button>
  </div>
  <p v-if="actionError && !projectStudyId" class="board-action-error" role="alert">
    {{ actionError }}
  </p>
  <p v-if="cards.isPending.value" class="board-loading" role="status">Loading studies…</p>
  <ProjectEmptyState
    v-else-if="emptyProject"
    icon="tasks"
    title="No studies"
    description="Start a new study or add an existing one from Studies."
  >
    <button type="button" class="button primary compact" @click="openComposer(undefined, projectId)">
      <Icon name="plus" :size="14" aria-hidden="true" />New study
    </button>
  </ProjectEmptyState>
  <div v-else-if="emptyWorkspace" class="workspace-empty">
    <span class="workspace-empty-icon"><Icon name="tasks" :size="16" aria-hidden="true" /></span>
    <h2>{{ scope === 'mine' ? 'No studies of yours yet' : 'No studies yet' }}</h2>
    <p>
      A study is one concrete research question for a Team or an agent. Assign it and it starts on
      your runtime.
    </p>
    <div class="workspace-empty-actions">
      <button type="button" class="button primary compact" @click="openComposer()">
        <Icon name="plus" :size="14" aria-hidden="true" />New study
      </button>
      <button type="button" class="button compact" @click="startConversationDraft(router)">
        <span class="card-aristotle" aria-hidden="true"><Aristotle still /></span>Break down with
        Aristotle
      </button>
    </div>
  </div>
  <div
    v-if="!emptyProject && !emptyWorkspace"
    :class="display.mode === 'Board' ? 'board-scroll' : 'study-list'"
  >
    <section aria-label="To-do" :class="{ 'board-column stage-todo': display.mode === 'Board' }">
      <header v-if="display.mode === 'Board'">
        <span class="stage-dot" /><strong>To-do</strong
        ><span v-if="proposals.data.value">{{ matchingProposals.length }}</span>
      </header>
      <button
        v-else
        class="list-group"
        :aria-expanded="!collapsedGroups.includes('todo')"
        @click="toggleGroup('todo')"
      >
        <Icon :name="collapsedGroups.includes('todo') ? 'right' : 'down'" :size="12" /><span
          class="stage-dot"
        />To-do<small v-if="proposals.data.value">{{ matchingProposals.length }}</small>
      </button>
      <div
        v-if="display.mode === 'Board' || !collapsedGroups.includes('todo')"
        :class="{ 'board-cards': display.mode === 'Board' }"
      >
        <p v-if="needsUpgrade" class="column-empty" role="status">
          Update your Lykeion server to queue studies.
        </p>
        <p v-else-if="proposals.isError.value" class="column-empty" role="alert">
          Couldn’t load proposals.
          <button class="text-button" @click="proposals.refetch()">Retry</button>
        </p>
        <p v-else-if="proposals.isPending.value" class="column-empty" role="status">
          Loading proposals…
        </p>
        <p
          v-else-if="!matchingProposals.length"
          :class="display.mode === 'Board' ? 'column-empty' : 'list-empty'"
        >
          No to-dos
        </p>
        <div v-for="p in matchingProposals" :key="p.id" class="study-card">
          <button
            :class="display.mode === 'Board' ? 'task-card' : 'list-row'"
            @contextmenu="openStudyMenu($event, p)"
            @keydown.shift.f10="openStudyMenu($event, p)"
            @click="proposalEditor = p"
          >
            <small class="card-id"><span class="chip">{{ columnName(p.stage) }}</span></small>
            <span class="proposal-description">{{ p.description }}</span>
            <span v-metadata-rows :class="display.mode === 'Board' ? 'card-metadata' : 'row-meta push-right'">
              <span v-if="display.properties.includes('Assignee')" class="card-assignee">
                <Icon :name="p.assignee.type === 'agent' ? 'bot' : 'users'" :size="14" />{{ proposalAssignee(p) }}
              </span>
              <span v-if="display.properties.includes('Owner')" :class="{ 'card-owner-separated': display.mode === 'Board' && display.properties.includes('Assignee') }">
                <Icon name="users" :size="12" />{{ ownerName(p.owner_id) }}
              </span>
              <span v-if="display.properties.includes('Project') && p.project_id">{{
                researches.data.value?.find((r) => r.id === p.project_id)?.name ??
                'Unavailable project'
              }}</span>
              <span v-if="display.properties.includes('Updated')" class="push-right"
                >Updated {{ timeAgo(p.updated_at) }}</span
              >
            </span>
          </button>
          <button
            class="icon-button study-card-actions"
            :aria-label="`Actions for ${p.title || p.description}`"
            aria-haspopup="menu"
            :aria-expanded="studyMenu?.id === p.id"
            :disabled="deletingProposal || projectBusy"
            @click.stop="openStudyMenu($event, p, true)"
          >
            <Icon name="more" :size="14" />
          </button>
        </div>
      </div>
    </section>
    <template v-if="cards.data.value && display.mode === 'Board'">
    <section
      v-for="column in boardColumns"
      :key="column.id"
      class="board-column"
      :class="'stage-' + column.id"
      :aria-label="column.name"
    >
      <header>
        <span v-if="column.id === 'blocked'" class="blocked-stage-icon" aria-hidden="true">❌</span>
        <span v-else-if="column.id === 'done'" class="done-stage-icon" aria-hidden="true">✅</span>
        <span v-else class="stage-dot" /><strong>{{ column.name }}</strong
        ><span>{{ grouped[column.id].length }}</span>
      </header>
      <div class="board-cards">
        <div v-for="card in grouped[column.id]" :key="card.id" class="study-card">
          <button
            class="task-card"
            :data-card="card.id"
            @contextmenu="openStudyMenu($event, card)"
            @keydown.shift.f10="openStudyMenu($event, card)"
            @click="open(card.id)"
          >
            <small class="card-id"
              >{{ number(card)
              }}<span
                v-if="card.ending && !(card.ending === 'stopped' && boardColumnOf(card) === 'done')"
                class="chip"
                :class="'chip-' + card.ending"
                >{{ endLabel(card) }}</span
              ><span
                v-if="cardStateLabel(card) && column.id !== 'blocked'"
                class="chip"
                :class="'chip-' + card.state"
                >{{ cardStateLabel(card) }}</span
              ><span v-if="column.id === 'blocked'" class="chip">{{
                columnName(card.board_column)
              }}</span
              ><span v-if="finalStage(card)" class="chip">{{ finalStage(card) }}</span
              ><span
                v-if="card.flag === 'escalated' || card.state === 'blocked'"
                class="chip chip-escalated"
                :title="card.hold_text || undefined"
                >{{ blockBadge(card) }}</span
              ></small
            ><span>{{ studyDisplayTitle(card.title) }}</span>
            <span
              v-if="display.properties.includes('Question') && card.question"
              class="card-question"
              >{{ card.question }}</span
            >
            <span
              v-if="card.waiting && !(smokePreview && card.waiting === scoringUnavailable)"
              class="card-waiting"
              >{{ card.waiting }}</span
            >
            <div v-metadata-rows class="card-metadata">
              <span
                v-if="display.properties.includes('Assignee') && card.assignee_id"
                class="card-assignee"
              >
                <AvatarDisplay
                  v-if="assignedAgent(card)?.avatar_url"
                  :value="assignedAgent(card)!.avatar_url.slice(6)"
                  :size="14"
                />
                <span
                  v-else-if="assignedAgent(card)?.built_in_key === 'aristotle'"
                  class="card-aristotle"
                  ><Aristotle still
                /></span>
                <Icon v-else :name="card.assignee_type === 'agent' ? 'bot' : 'users'" :size="14" />
                {{ assigneeName(card) }}
              </span>
              <span
                v-if="display.properties.includes('Owner')"
                :class="{
                  'card-owner-separated':
                    display.properties.includes('Assignee') && card.assignee_id,
                }"
              >
                <Icon name="users" :size="12" />{{ ownerName(card.owner_id) }}
              </span>
              <span v-if="display.properties.includes('Deadline') && card.deadline"
                >Due {{ new Date(card.deadline).toLocaleDateString() }}</span
              >
              <span v-if="display.properties.includes('Project') && card.research_id">{{
                researches.data.value?.find((project) => project.id === card.research_id)?.name ??
                'Unavailable project'
              }}</span>
              <span v-if="display.properties.includes('Role') && card.role && card.role !== 'agent'"
                ><Icon name="bot" :size="12" />{{ roleLabel(card.role) }}</span
              ><span v-if="display.properties.includes('Updated')" class="push-right"
                >Updated {{ timeAgo(card.updated_at) }}</span
              >
            </div>
          </button>
          <button
            class="icon-button study-card-actions"
            :aria-label="`Actions for ${number(card)}`"
            aria-haspopup="menu"
            :aria-expanded="studyMenu?.id === card.id"
            @click.stop="openStudyMenu($event, card, true)"
          >
            <Icon name="more" :size="14" />
          </button>
        </div>
        <p v-if="!grouped[column.id].length" class="column-empty">No studies</p>
      </div>
    </section>
  </template>
  <template v-else-if="cards.data.value">
    <section v-for="group in listGroups" :key="group.id">
      <button
        class="list-group"
        :aria-expanded="!collapsedGroups.includes(group.id)"
        @click="toggleGroup(group.id)"
      >
        <Icon :name="collapsedGroups.includes(group.id) ? 'right' : 'down'" :size="12" /><span
          class="stage-dot"
          :class="'status-' + group.id"
        />{{ group.name }}<small>{{ group.cards.length }}</small>
      </button>
      <template v-if="!collapsedGroups.includes(group.id)">
        <div v-for="card in group.cards" :key="card.id" class="study-card">
          <button
            class="list-row"
            @contextmenu="openStudyMenu($event, card)"
            @keydown.shift.f10="openStudyMenu($event, card)"
            @click="open(card.id)"
          >
            <small>{{ number(card) }}</small
            ><span class="truncate">{{ studyDisplayTitle(card.title) }}</span>
            <span class="row-meta push-right">
              <span
                v-if="cardStateLabel(card) && group.id !== 'blocked'"
                class="chip"
                :class="'chip-' + card.state"
                >{{ cardStateLabel(card) }}</span
              >
              <span v-if="card.queued" class="chip chip-queued">queued</span>
              <span v-if="card.flag" class="chip" :class="'chip-' + card.flag">{{
                card.flag.replace(/_/g, ' ')
              }}</span>
              <span v-if="group.id === 'blocked'" class="chip">{{
                columnName(card.board_column)
              }}</span>
              <span v-if="finalStage(card)" class="chip">{{ finalStage(card) }}</span>
              <span
                v-if="card.ending && !(card.ending === 'stopped' && boardColumnOf(card) === 'done')"
                class="chip"
                :class="'chip-' + card.ending"
                >{{ endLabel(card) }}</span
              >
              <span v-if="card.role">{{ roleLabel(card.role) }}</span>
              <span>{{ ownerName(card.owner_id) }}</span>
            </span>
          </button>
          <button
            class="icon-button study-card-actions"
            :aria-label="`Actions for ${number(card)}`"
            aria-haspopup="menu"
            :aria-expanded="studyMenu?.id === card.id"
            @click.stop="openStudyMenu($event, card, true)"
          >
            <Icon name="more" :size="14" />
          </button>
        </div>
        <p v-if="!group.cards.length" class="list-empty">No studies</p>
      </template>
    </section>
  </template>
  </div>
  <div
    v-if="!noStudies && cards.isSuccess.value && proposals.isSuccess.value && !matchingProposals.length && !visible.length && activeFilterCount"
    class="center-empty board-empty"
  >
    <FunnelX :size="40" :stroke-width="1.7" aria-hidden="true" /><span
      >No studies match these filters</span
    ><button class="button compact" @click="filters = {}">Clear filters</button>
  </div>
  <div
    v-if="studyMenu && !projectStudyId"
    class="board-menu study-menu"
    role="menu"
    :aria-label="studyMenu.proposal ? 'To-do actions' : 'Study actions'"
    :style="{
      left: studyMenu.x + 'px',
      top: studyMenu.y + 'px',
      transform: studyMenu.alignRight ? 'translateX(-100%)' : undefined,
    }"
    @keydown="menuKeys"
  >
    <button role="menuitem" aria-haspopup="dialog" @click="openProjectPicker(studyMenu.id)">
      <Icon name="folder" :size="14" />Add to project
    </button>
    <hr role="separator" />
    <button
      role="menuitem"
      class="danger-item"
      @click="studyMenu.proposal ? removeProposal(studyMenu.proposal) : removeStudy(studyMenu.id)"
    >
      <Icon name="trash" :size="14" />Delete
    </button>
  </div>
  <div
    v-if="projectStudyId"
    ref="projectPanel"
    popover="manual"
    class="study-project-popover"
    role="dialog"
    aria-label="Add to project"
    @click.stop
  >
    <ProjectPicker
      :projects="researches.data.value"
      :pending="researches.isPending.value"
      :failed="researches.isError.value"
      :busy="projectBusy"
      :current-project="projectProposal?.project_id ?? projectStudy?.research_id"
      :existing-only="!!studyMenu?.proposal"
      back-label="Back to study actions"
      @back="closeProjectPicker(true)"
      @select="(project) => updateStudyProject({ research_id: project })"
      @create="(name) => updateStudyProject({ new_project_name: name })"
      @retry="researches.refetch()"
      @resize="placeProjectPicker"
    />
    <p v-if="actionError" class="study-project-error" role="alert">{{ actionError }}</p>
  </div>
</template>

<style scoped>
.study-card {
  position: relative;
}
.study-card .card-id {
  padding-right: 24px;
}
.study-card-actions {
  position: absolute;
  top: 8px;
  right: 6px;
}
.study-card:has(.study-card-actions) > .list-row {
  padding-right: 36px;
}
.list-row + .study-card-actions {
  top: 50%;
  transform: translateY(-50%);
}

.board-menu {
  position: absolute;
  z-index: 40;
  top: calc(100% + 4px);
  right: 0;
  background: var(--fill-menu);
  border: 1px solid #ffffff55;
  box-shadow: 0 6px 16px #00000012;
  border-radius: 8px;
  padding: 4px;
  color: var(--text);
  min-width: 152px;
  font-size: 14px;
}
.board-menu > button,
.category > button {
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
.board-menu > button:hover,
.board-menu > button:focus-visible,
.category > button:hover,
.category > button:focus-visible,
.category > button[aria-expanded='true'] {
  background: #00000008;
  outline: 0;
}
.category {
  position: relative;
}
.filter-menu {
  right: 4px;
}
.filter-submenu {
  left: auto;
  right: 100%;
  top: -5px;
  min-width: 194px;
}
.filter-submenu > button {
  gap: 6px;
}
.filter-submenu small {
  font-size: 11px;
  color: var(--muted);
}
.menu-check {
  width: 16px;
  height: 16px;
  flex: none;
  border: 1px solid #ffffff50;
  border-radius: 3px;
  display: grid;
  place-items: center;
}
.filter-submenu .stage-dot {
  margin: 0;
  flex: none;
}
.status-hypotheses {
  color: #ab54f4;
}
.status-experimentation {
  color: #c69c25;
}
.status-validation {
  color: #278241;
}
.status-blocked {
  color: #d5213d;
}
.status-done {
  color: #0672c5;
}
.views-menu {
  left: 0;
  right: auto;
  width: 180px;
}
.table-group-menu {
  width: 192px;
}
.mode-menu {
  min-width: 132px;
}
.mode-caption {
  display: block;
  height: 24px;
  padding: 3px 6px;
  font-size: 12px;
  color: var(--muted);
}
.display-popover {
  width: 258px;
  padding: 12px;
}
.display-popover > .clear-filters {
  justify-content: flex-start;
  padding-inline: 0;
  color: var(--error-text);
}
.display-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  font-size: 13px;
  color: var(--muted);
  margin-bottom: 14px;
}
.table-display .display-row:last-child {
  margin-bottom: 0;
}
.display-popover select {
  background: transparent;
  border: 1px solid #ffffff40;
  border-radius: 6px;
  padding: 5px 10px;
  color: var(--text);
  font-size: 14px;
  min-width: 128px;
}
.display-caption {
  display: block;
  font-size: 12px;
  color: var(--muted);
  margin: 0 0 8px;
}
.order-row {
  display: flex;
  gap: 8px;
  margin-bottom: 12px;
}
.order-row select {
  flex: 1;
  min-width: 0;
}
.order-row > button {
  background: var(--surface);
  border-radius: 6px;
  padding: 5px 10px;
  font-size: 13px;
  white-space: nowrap;
}
.display-row input {
  appearance: none;
  width: 24px;
  height: 14px;
  background: var(--toggle-track-strong);
  border-radius: 10px;
  position: relative;
  cursor: pointer;
  margin: 0;
}
.display-row input:checked {
  background: var(--primary);
}
.display-row input:after {
  content: '';
  position: absolute;
  top: 1px;
  left: 1px;
  width: 12px;
  height: 12px;
  background: white;
  border-radius: 50%;
}
.display-row input:checked:after {
  left: 11px;
}
.property-options > button {
  display: flex;
  align-items: center;
  justify-content: space-between;
  width: 100%;
  min-height: 28px;
  padding: 2px 0;
  font-size: 14px;
  color: var(--text);
}
.property-options > button:focus-visible {
  outline: 2px solid var(--primary);
  outline-offset: 2px;
  border-radius: 3px;
}
.property-switch {
  position: relative;
  width: 24px;
  height: 14px;
  flex: none;
  border-radius: 10px;
  background: var(--toggle-track-strong);
}
.property-switch::after {
  content: '';
  position: absolute;
  top: 1px;
  left: 1px;
  width: 12px;
  height: 12px;
  border-radius: 50%;
  background: white;
}
.property-options > button[aria-checked='true'] .property-switch {
  background: var(--primary);
}
.property-options > button[aria-checked='true'] .property-switch::after {
  left: 11px;
}
.filter-summary {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 0 16px 8px;
  flex-wrap: wrap;
}
.filter-chip {
  display: flex;
  align-items: center;
  gap: 6px;
  background: var(--input);
  border-radius: 5px;
  padding: 3px 7px;
  font-size: 12px;
}
.card-metadata {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 5px;
  font-size: 13px;
  color: var(--muted);
}
.card-question {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  overflow: hidden;
  margin-top: 5px;
  color: var(--muted);
  font-size: 13px;
}
/* Why the study waits, from the machine's open wait: two lines at most. */
.card-waiting {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  overflow: hidden;
  margin-top: 5px;
  font-size: 13px;
  color: var(--muted);
}
.card-metadata:empty {
  display: none;
}
.card-metadata > span {
  display: flex;
  gap: 4px;
  align-items: center;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.card-metadata > .card-owner-separated {
  gap: 6px;
}
.card-owner-separated::before {
  content: '';
  width: 1px;
  height: 11px;
  flex: none;
  background: transparent;
}
.card-owner-separated:not(.same-row) {
  transform: translateX(-7px);
}
.card-owner-separated.same-row::before {
  background: color-mix(in srgb, var(--muted) 65%, var(--text));
}
.workspace-empty {
  flex: 1;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 32px 16px;
  text-align: center;
}
.workspace-empty-icon {
  display: grid;
  place-items: center;
  width: 48px;
  height: 48px;
  margin-bottom: 8px;
  border-radius: 50%;
  background: var(--fill-disc);
  color: var(--muted);
}
.workspace-empty h2 {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
}
.workspace-empty p {
  max-width: 260px;
  margin: 0;
  color: var(--muted);
  font-size: 13px;
  line-height: 1.75;
}
.workspace-empty-actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px;
  margin-top: 12px;
}
.workspace-empty-actions .button {
  max-width: 100%;
  white-space: normal;
}
.card-aristotle {
  display: inline-flex;
  width: 14px;
  height: 14px;
  flex: none;
  overflow: hidden;
  border-radius: 50%;
}
.card-aristotle :deep(.aristotle-art) {
  width: 100%;
  height: 100%;
}
.view-dialog {
  width: 578px;
  background: var(--fill-menu);
}
.view-dialog header {
  padding: 16px;
  display: flex;
  align-items: flex-start;
  font-size: 16px;
}
.view-dialog header small {
  display: block;
  margin-top: 6px;
  font-size: 14px;
  color: var(--muted);
}
.view-fields {
  padding: 0 16px 20px;
}
.view-fields > label,
.view-filter-row {
  display: flex;
  align-items: center;
  gap: 12px;
  margin: 0 0 18px;
  font-size: 13px;
}
.view-fields > label > span,
.view-filter-row > span {
  width: 64px;
  flex: none;
  color: var(--muted);
}
.view-fields input,
.view-fields select {
  width: 256px;
  padding: 6px 10px;
  border: 1px solid #ffffff50;
  border-radius: 6px;
  background: transparent;
  font-size: 14px;
  min-width: 0;
}
.view-filter-row {
  align-items: flex-start;
}
.view-filter-row small {
  display: block;
  margin-top: 6px;
}
.view-filter-controls {
  display: flex;
  gap: 4px;
  margin-top: 6px;
}
.view-filter-controls select {
  width: 160px;
  font-size: 13px;
}
.view-fields details {
  font-size: 12px;
  margin-top: 26px;
}
.view-fields summary {
  cursor: pointer;
}
.view-fields summary span {
  color: var(--muted);
  margin-left: 4px;
}
.view-fields details p {
  margin: 12px 0;
  color: var(--muted);
}
.view-dialog footer {
  display: flex;
  gap: 18px;
  background: #00000003;
  padding: 16px;
}
.manage-views > p {
  padding: 16px;
  color: var(--muted);
}
.manage-views > div {
  display: flex;
  padding: 12px 16px;
  justify-content: space-between;
  border-top: 1px solid var(--border);
}

.table-workspace {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-height: 0;
}
.table-actions {
  height: 40px;
  display: flex;
  align-items: center;
  padding: 0 16px 6px 12px;
  gap: 12px;
}
.table-actions > label {
  display: flex;
  align-items: center;
  gap: 6px;
  height: 28px;
  padding: 0 8px;
  border: 1px solid var(--border);
  border-radius: 8px;
  color: var(--muted);
}
.table-actions input {
  border: 0;
  outline: 0;
  background: none;
  width: 184px;
  font-size: 14px;
}
.table-actions > small {
  font-size: 13px;
  color: var(--muted);
}
.export-button {
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 13px;
  color: var(--muted);
}
.table-scroll {
  overflow: auto;
  flex: 1;
  min-height: 0;
}
.studies-table {
  table-layout: fixed;
  border-collapse: collapse;
  font-size: 14px;
  min-width: 100%;
}
.studies-table th,
.studies-table td {
  border: 1px solid var(--border);
  border-left: 0;
  height: 40px;
  padding: 0 16px;
  text-align: left;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  position: relative;
}
.studies-table th {
  background: var(--table-header);
  font-weight: 400;
  font-size: 13px;
  letter-spacing: 0.3px;
  color: var(--muted);
  overflow: visible;
}
.studies-table th > button {
  font: inherit;
  padding: 0;
}
.studies-table th:first-child,
.studies-table td:first-child {
  text-align: center;
  padding: 0;
  width: 58px;
}
.studies-table input[type='checkbox'] {
  width: 14px;
  height: 14px;
  accent-color: var(--primary);
}
.studies-table td > select {
  appearance: none;
  border: 0;
  background: transparent;
  font: inherit;
  width: 100%;
  outline-offset: 4px;
  padding: 4px 0;
  cursor: pointer;
}
.studies-table tbody tr.selected {
  background: var(--input);
}
.table-title {
  display: flex;
  align-items: center;
  gap: 30px;
  padding-left: 22px;
}
.table-title > small {
  font-size: 13px;
  color: var(--muted);
  min-width: 40px;
}
.table-title > button:not(.rename-study) {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  text-align: left;
}
.table-title.nested-study {
  padding-left: 20px;
}
.table-title .rename-study {
  margin-left: auto;
  opacity: 0;
  flex: none;
}
.studies-table tr:hover .rename-study,
.rename-study:focus-visible {
  opacity: 1;
}
.table-edit-button {
  padding: 4px 0;
  color: var(--muted);
  text-align: left;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
}
.table-cell-editor {
  width: 100%;
  border: 1px solid var(--primary);
  border-radius: 4px;
  background: var(--surface);
  font: inherit;
  padding: 4px;
}
.column-resizer {
  position: absolute;
  right: -3px;
  top: 0;
  width: 7px;
  height: 100%;
  cursor: col-resize;
  touch-action: none;
  z-index: 1;
}
.column-resizer:hover {
  background: var(--primary);
}
.table-group-row td {
  background: var(--input);
  font-weight: 500;
  text-align: left !important;
  padding: 0 16px !important;
}
.table-group-row small {
  color: var(--muted);
  margin-left: 8px;
}
.table-empty {
  text-align: center;
  color: var(--muted);
  font-size: 14px;
  padding: 70px 16px;
}
.table-columns-popover {
  width: 256px;
  max-height: 366px;
  overflow: auto;
  padding: 8px;
}
.table-columns-popover input:focus {
  outline: 2px solid var(--focus-ring);
  outline-offset: 2px;
}
.table-columns-popover input {
  width: 100%;
  border: 1px solid var(--border);
  background: transparent;
  border-radius: 6px;
  padding: 6px 10px;
  font-size: 14px;
  margin-bottom: 12px;
}
.table-columns-popover > small {
  font-size: 13px;
  color: var(--muted);
  padding: 0 4px;
  display: block;
  margin-bottom: 4px;
}
.table-columns-popover button:disabled {
  opacity: 0.45;
}
.hierarchy-help {
  display: block;
  font-size: 13px;
  color: var(--muted);
  margin-top: 2px;
}
.swimlane-scroll {
  padding: 16px 16px;
  flex: 1;
  min-height: 0;
  overflow: auto;
}
.swimlane-headings,
.swimlane-cells {
  display: grid;
  grid-auto-flow: column;
  grid-auto-columns: 280px;
  gap: 16px;
  width: max-content;
  min-width: 100%;
}
.swimlane-headings > div {
  height: 44px;
  border-radius: 12px;
  display: flex;
  align-items: center;
  padding: 0 12px;
  gap: 8px;
  font-size: 13px;
  background: var(--lane-bg);
}
.swimlane-headings strong {
  font-weight: 500;
}
.swimlane-headings small {
  color: var(--muted);
  font-size: 13px;
}
.lane-status-grounding {
  background: var(--lane-grounding) !important;
}
.lane-title {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 22px 4px 12px;
  font-size: 14px;
}
.lane-title strong {
  font-weight: 500;
}
.lane-title small {
  color: var(--muted);
  font-size: 12px;
}
.swimlane-cell {
  min-height: 144px;
  border-radius: 12px;
  background: var(--lane-bg);
  padding: 12px;
  display: flex;
  flex-direction: column;
  gap: 8px;
  align-items: stretch;
}
.swimlane-cell .task-card {
  margin: 0;
  width: 100%;
  flex: none;
}
.lane-dash {
  display: block;
  text-align: center;
  color: var(--muted);
  font-size: 14px;
  padding: 19px 0;
}
.lane-add {
  margin-top: auto;
  display: flex;
  justify-content: center;
  color: var(--muted);
  width: 100%;
  height: 20px;
}
.lane-add:hover {
  background: #00000004;
}
.working-caption {
  color: var(--muted);
  font-size: 12px;
  margin-right: 4px;
}
.working-control {
  position: relative;
}
.working-chip {
  gap: 6px;
  cursor: default;
}
.working-chip:hover {
  background: var(--surface);
}
.working-icons {
  display: inline-flex;
  align-items: center;
  padding-left: 2px;
}
.working-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 20px;
  height: 20px;
  padding: 0 2px;
  gap: 1px;
  box-sizing: border-box;
  margin-left: -2px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: var(--input);
  color: var(--text);
  font-size: 12px;
}
.working-cli {
  display: inline-flex;
  font-size: 14px;
}
.working-icon + .working-icon {
  margin-left: -1px;
}
.working-overflow {
  font-size: 9px;
}
.proposal-description {
  overflow-wrap: anywhere;
}
.stage-todo {
  background: color-mix(in srgb, var(--stage-reporting-dot) 12%, var(--surface));
}
.board-scroll {
  overflow-y: hidden;
}
.board-column {
  display: flex;
  flex: 0 0 340px;
  flex-direction: column;
  width: 340px;
  height: 100%;
  max-height: 100%;
  min-height: 0;
}
.board-column > header {
  flex-shrink: 0;
}
.board-cards {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  scrollbar-width: none;
}
.board-cards::-webkit-scrollbar {
  display: none;
}
.board-column.stage-done {
  background: var(--stage-grounding-bg);
}
.card-id {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}
.study-list {
  flex: 1;
  overflow: auto;
  padding: 0 14px 24px;
}
.list-group {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  margin-top: 6px;
  padding: 8px 10px;
  border-radius: 6px;
  background: var(--input);
  font-size: 12.5px;
  font-weight: 600;
}
.list-group small {
  color: var(--muted);
  font-weight: 400;
}
.list-row {
  display: flex;
  align-items: center;
  gap: 14px;
  width: 100%;
  padding: 7px 10px 7px 38px;
  font-size: 13.5px;
  text-align: left;
  border-bottom: 1px solid var(--border);
}
.list-row:hover {
  background: var(--hover);
}
.list-row > small {
  color: var(--muted);
  width: 62px;
  flex: none;
}
.row-meta {
  display: flex;
  gap: 8px;
  align-items: center;
  font-size: 12.5px;
  color: var(--muted);
}
.list-empty {
  color: var(--muted);
  font-size: 12.5px;
  text-align: center;
  padding: 12px 0 6px;
}
.study-menu {
  position: fixed;
  right: auto;
  top: auto;
  width: max-content;
  min-width: 0;
}
.study-menu hr {
  border: 0;
  border-top: 1px solid var(--border);
  margin: 3px 0;
}
.study-project-popover {
  position: fixed;
  inset: auto;
  margin: 0;
  width: min(290px, calc(100vw - 16px));
  max-height: calc(100vh - 16px);
  overflow: auto;
  padding: 8px;
  color: var(--text);
  background: var(--fill-menu);
  border: 1px solid var(--border);
  border-radius: 9px;
  box-shadow: 0 6px 20px #0002;
  font-size: 13px;
}
.study-project-error {
  margin: 5px 8px;
  color: var(--danger-text);
  line-height: 1.4;
  overflow-wrap: anywhere;
}
.danger-item {
  color: var(--error-text);
}
.task-card[draggable='true'] {
  cursor: grab;
}
.board-action-error {
  margin: 8px 20px;
  color: var(--error-text);
  font-size: 13px;
}
.board-loading {
  margin-inline: 20px;
}
</style>
