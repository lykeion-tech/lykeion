<script setup lang="ts">
// A long model list: search, an open-weight filter, and models grouped by maker. The menu around it scrolls.
import { computed, nextTick, onMounted, ref, shallowRef, useId, watch } from 'vue';
import type { RuntimeModel } from '../../../api/types';
import {
  groupModels,
  listModels,
  loadModelCatalog,
  searchModels,
  type ModelCatalog,
} from '../../../lib/model-list';

const props = defineProps<{
  models: (RuntimeModel & { disabled?: boolean })[];
  modelValue: string;
  /** Starts on open-weight models, unless the chosen one isn't. */
  openFirst?: boolean;
}>();
const emit = defineEmits<{ choose: [string] }>();

const id = useId();
const query = ref('');
const filter = ref<'all' | 'open'>(); // as pressed
const active = ref(-1);
const list = ref<HTMLElement>();
const catalog = shallowRef<ModelCatalog>();

const listed = computed(() => listModels(props.models, catalog.value));
const isDefault = (value: string) => value === '' || value === 'default';
const named = computed(() => listed.value.filter((m) => !isDefault(m.value)));
const found = computed(() => searchModels(named.value, query.value));
// The filter appears, and applies, only where something is known to be open-weight.
const filterable = computed(() => named.value.some((m) => m.open));
const openOnly = computed(
  () =>
    filterable.value &&
    (filter.value
      ? filter.value === 'open'
      : !!props.openFirst && !named.value.some((m) => m.value === props.modelValue && !m.open)),
);
const shown = computed(() => (openOnly.value ? found.value.filter((m) => m.open) : found.value));
const groups = computed(() => {
  let n = 0;
  const defaults = query.value.trim() ? [] : listed.value.filter((m) => isDefault(m.value));
  return [
    ...(defaults.length ? [{ title: '', rows: defaults }] : []),
    ...groupModels(shown.value),
  ].map((group, g) => ({ ...group, key: g, rows: group.rows.map((model) => ({ model, n: n++ })) }));
});
const rows = computed(() => groups.value.flatMap((group) => group.rows.map((row) => row.model)));
const pricesFrom = computed(() =>
  shown.value.some((m) => m.priced) && catalog.value
    ? new Date(`${catalog.value.date}T12:00:00Z`).toLocaleDateString('en-GB', {
        day: 'numeric',
        month: 'short',
        year: 'numeric',
        timeZone: 'UTC',
      })
    : '',
);

function reveal(n: number) {
  void nextTick(() =>
    list.value
      ?.querySelector?.<HTMLElement>(`[data-row="${n}"]`)
      ?.scrollIntoView?.({ block: 'nearest' }),
  );
}
// The menu around the list is fitted to the window a frame after it opens.
const revealSelected = () =>
  requestAnimationFrame(() => reveal(rows.value.findIndex((m) => m.value === props.modelValue)));
onMounted(async () => {
  revealSelected();
  catalog.value = await loadModelCatalog();
  // The filter now leaves rows out: the highlighted one may have moved or gone.
  if (openOnly.value) highlightFirst();
  // The rows grew by a line.
  if (!query.value && active.value < 0) revealSelected();
});
function highlightFirst() {
  active.value = query.value.trim() ? rows.value.findIndex((m) => !m.disabled) : -1;
}
// The computers are read again often: only a change in what they list starts the list over.
const offered = computed(() => JSON.stringify(props.models.map((m) => [m.value, m.disabled])));
watch([query, filter, offered], () => {
  highlightFirst();
  reveal(Math.max(0, active.value));
});
function move(step: number) {
  const count = rows.value.length;
  let next = active.value < 0 && step < 0 ? count : active.value;
  do next += step;
  while (rows.value[next]?.disabled);
  if (next < 0 || next >= count) return;
  active.value = next;
  reveal(next);
}
function key(event: KeyboardEvent) {
  if (event.key === 'ArrowDown') move(1);
  else if (event.key === 'ArrowUp') move(-1);
  else if (event.key === 'Enter') {
    const model = rows.value[active.value];
    if (model && !event.isComposing) emit('choose', model.value);
  } else return;
  event.preventDefault(); // Enter must not submit the form around the picker
}
</script>
<template>
  <div class="model-browser">
    <div class="model-browser-head">
      <div class="model-browser-search">
        <svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="none">
          <circle cx="7" cy="7" r="4.5" stroke="currentColor" stroke-width="1.4" />
          <path
            d="m10.5 10.5 3 3"
            stroke="currentColor"
            stroke-width="1.4"
            stroke-linecap="round"
          />
        </svg>
        <input
          v-model="query"
          type="text"
          role="combobox"
          aria-label="Search models"
          aria-autocomplete="list"
          aria-expanded="true"
          :aria-controls="`${id}-list`"
          :aria-activedescendant="active < 0 ? undefined : `${id}-${active}`"
          placeholder="Search by name or maker"
          autocomplete="off"
          spellcheck="false"
          @keydown="key"
        />
        <button
          v-if="query"
          type="button"
          class="model-browser-clear"
          aria-label="Clear search"
          @click="query = ''"
        >
          <svg aria-hidden="true" width="12" height="12" viewBox="0 0 12 12" fill="none">
            <path
              d="m2.5 2.5 7 7m0-7-7 7"
              stroke="currentColor"
              stroke-width="1.4"
              stroke-linecap="round"
            />
          </svg>
        </button>
      </div>
      <div class="model-browser-bar">
        <div v-if="filterable" class="model-browser-filter" role="group" aria-label="Which models">
          <button type="button" :aria-pressed="!openOnly" @click="filter = 'all'">All</button>
          <button type="button" :aria-pressed="openOnly" @click="filter = 'open'">
            Open-weight
          </button>
        </div>
        <span class="model-browser-count" role="status"
          >{{ shown.length }} {{ shown.length === 1 ? 'model' : 'models' }}</span
        >
      </div>
    </div>
    <div
      :id="`${id}-list`"
      ref="list"
      class="model-browser-list"
      role="listbox"
      aria-label="Models"
    >
      <div
        v-for="group in groups"
        :key="group.key"
        role="group"
        :aria-labelledby="group.title ? `${id}-group-${group.key}` : undefined"
      >
        <div v-if="group.title" :id="`${id}-group-${group.key}`" class="model-browser-group">
          {{ group.title }}
        </div>
        <button
          v-for="{ model, n } in group.rows"
          :id="`${id}-${n}`"
          :key="model.value"
          type="button"
          role="option"
          tabindex="-1"
          class="model-browser-row"
          :class="{ 'is-active': n === active, 'is-selected': model.value === modelValue }"
          :data-row="n"
          :aria-selected="model.value === modelValue"
          :disabled="model.disabled"
          @click="emit('choose', model.value)"
        >
          <span class="model-browser-main">
            <span class="model-browser-name">{{ model.name }}</span>
            <span v-if="model.detail" class="model-browser-detail">{{ model.detail }}</span>
          </span>
          <span v-if="model.open && !openOnly" class="model-browser-tag">Open-weight</span>
          <span class="model-browser-check"
            ><svg
              v-if="model.value === modelValue"
              aria-hidden="true"
              width="14"
              height="14"
              viewBox="0 0 14 14"
              fill="none"
            >
              <path
                d="M2.5 7.5 5.5 10.5 11.5 3.5"
                stroke="currentColor"
                stroke-width="1.6"
                stroke-linecap="round"
                stroke-linejoin="round"
              /></svg
          ></span>
        </button>
      </div>
    </div>
    <div v-if="!shown.length" class="model-browser-none">
      <strong>{{
        found.length ? 'No open-weight model matches' : `No model matches “${query.trim()}”`
      }}</strong>
      <button v-if="found.length" type="button" @click="filter = 'all'">
        Show {{ found.length }} in All
      </button>
      <span v-else
        >The list comes from the agent CLI. Connect another provider there to see more.</span
      >
    </div>
    <div v-if="pricesFrom" class="model-browser-foot">
      List prices per million tokens, input / output. {{ pricesFrom }}
    </div>
  </div>
</template>
<style scoped>
/* The menu it stands in scrolls and pads by 5px; the head and foot stick to its edges. */
.model-browser {
  display: flex;
  flex-direction: column;
  min-height: 100%;
  min-width: 0;
  color: var(--text);
  font-size: 14px;
  line-height: 1.45;
}
.model-browser-head,
.model-browser-foot {
  position: sticky;
  z-index: 1;
  margin: 0 -5px;
  background: var(--surface);
}
.model-browser-head {
  top: -5px;
  margin-top: -5px;
  padding: 10px 10px 8px;
  display: grid;
  gap: 8px;
  border-bottom: 1px solid var(--border);
}
.model-browser-foot {
  bottom: -5px;
  margin-top: auto;
  margin-bottom: -5px;
  padding: 7px 13px;
  border-top: 1px solid var(--border);
  color: var(--muted);
  font-size: 12px;
}
.model-browser-search {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 36px;
  padding: 0 10px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--input);
  color: var(--muted);
}
.model-browser-search:focus-within {
  border-color: var(--focus-ring-field);
}
.model-browser-search svg {
  flex: none;
}
.model-browser-search input {
  flex: 1;
  min-width: 0;
  width: auto;
  height: 32px;
  padding: 0;
  border: 0;
  outline: 0;
  box-shadow: none;
  background: transparent;
  color: var(--text);
  font: inherit;
}
.model-browser .model-browser-search input:is(:focus, :focus-visible) {
  outline: 0;
  box-shadow: none;
}
.model-browser button {
  border: 0;
  background: transparent;
  color: var(--text);
  font: inherit;
  cursor: pointer;
}
.model-browser .model-browser-clear {
  display: flex;
  flex: none;
  padding: 6px;
  color: var(--muted);
}
.model-browser-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.model-browser-filter {
  display: flex;
  gap: 2px;
  padding: 2px;
  border-radius: 8px;
  background: var(--input);
}
.model-browser .model-browser-filter button {
  height: 28px;
  padding: 0 12px;
  border-radius: 6px;
  color: var(--muted);
  font-size: 13px;
  font-weight: 500;
}
.model-browser .model-browser-filter button[aria-pressed='true'] {
  background: var(--surface);
  color: var(--text);
}
:root[data-theme='dark'] .model-browser .model-browser-filter button[aria-pressed='true'] {
  background: var(--selected);
}
.model-browser-count {
  margin-left: auto;
  color: var(--muted);
  font-size: 13px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.model-browser-list {
  padding: 5px 0;
}
.model-browser-group {
  padding: 10px 8px 4px;
  color: var(--muted);
  font-size: 12px;
  font-weight: 500;
}
.model-browser .model-browser-row {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  min-height: 36px;
  padding: 6px 8px;
  border-radius: 8px;
  text-align: left;
  scroll-margin: 96px 0 60px;
}
.model-browser .model-browser-row:is(:hover, .is-active) {
  background: var(--input);
}
.model-browser .model-browser-row.is-selected {
  background: color-mix(in srgb, var(--primary) 14%, transparent);
}
.model-browser .model-browser-row.is-active {
  box-shadow: inset 0 0 0 1px var(--focus-ring);
}
.model-browser .model-browser-row:disabled {
  opacity: 0.6;
  cursor: default;
}
.model-browser-main {
  flex: 1;
  min-width: 0;
}
.model-browser-name,
.model-browser-detail {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.model-browser-name {
  font-weight: 500;
}
.model-browser-detail {
  color: var(--muted);
  font-size: 13px;
  font-variant-numeric: tabular-nums;
}
.model-browser-tag {
  flex: none;
  padding: 1px 6px;
  border: 1px solid var(--border);
  border-radius: 5px;
  color: var(--muted);
  font-size: 12px;
}
.model-browser-check {
  display: flex;
  flex: none;
  width: 14px;
  color: var(--primary-text);
}
.model-browser-none {
  display: grid;
  justify-items: center;
  gap: 6px;
  padding: 40px 24px;
  color: var(--muted);
  font-size: 13px;
  text-align: center;
}
.model-browser-none strong {
  color: var(--text);
  font-size: 14px;
  font-weight: 500;
  overflow-wrap: anywhere;
}
.model-browser .model-browser-none button {
  height: 32px;
  margin-top: 8px;
  padding: 0 12px;
  border: 1px solid var(--border);
  border-radius: 6px;
  font-weight: 500;
}
</style>
