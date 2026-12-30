<script setup lang="ts">
// The model that does a study's work, on its owner's own OpenRouter key. The
// host keeps the menu's state and places the note, which says what the choice means.
import { computed, nextTick, ref, watch } from 'vue';
import Icon from '../../ui/Icon.vue';
import ModelBrowser from '../coresearch/cowrite/ModelBrowser.vue';
import { useMe, useRuntimes } from '../../api/queries';
import { modelName } from '../../lib/model-list';

const props = defineProps<{ modelValue: string; open: boolean; team: boolean }>();
const emit = defineEmits<{
  'update:modelValue': [string];
  toggle: [];
  close: [];
  addKey: [];
}>();
const me = useMe();
const runtimes = useRuntimes();
const root = ref<HTMLElement>();
const trigger = ref<HTMLButtonElement>();

const openCode = computed(() =>
  (runtimes.data.value ?? []).filter(
    (r) =>
      r.harness === 'opencode' &&
      r.owner_id === me.data.value?.id &&
      r.status === 'online' &&
      !r.unhealthy_reason,
  ),
);
const models = computed(() => [
  ...new Map(
    openCode.value
      .flatMap((r) => r.models ?? [])
      .filter((m) => m.value.startsWith('openrouter/'))
      .map((m) => [m.value, m]),
  ).values(),
]);
const own = { value: '', label: "Agents' own models" };
// A chosen model stays listed when its computer goes away, so it can still be cleared.
const picked = computed(
  () =>
    [own, ...models.value].find((m) => m.value === props.modelValue) ?? {
      value: props.modelValue,
      label: props.modelValue,
    },
);
const choices = computed(() => [
  own,
  ...models.value,
  ...(picked.value === own || models.value.includes(picked.value) ? [] : [picked.value]),
]);
const name = computed(() => modelName(picked.value));
const note = computed(() =>
  !props.modelValue
    ? ''
    : props.team
      ? 'The leader and members run on your computer with your OpenRouter key. The auditor keeps its own model.'
      : 'The agent runs on your computer with your OpenRouter key.',
);
defineExpose({ note });

watch(
  () => props.open,
  async (open) => {
    if (!open) return;
    await nextTick();
    root.value
      ?.querySelector<HTMLInputElement>('[role="combobox"]')
      ?.focus({ preventScroll: true });
  },
  { immediate: true },
);
function close() {
  emit('close');
  trigger.value?.focus();
}
function choose(value: string) {
  emit('update:modelValue', value);
  close();
}
function addKey() {
  close();
  emit('addKey');
}
function escape(event: KeyboardEvent) {
  if (!props.open) return;
  event.preventDefault();
  event.stopPropagation();
  close();
}
</script>
<template>
  <div ref="root" class="property-anchor" @keydown.esc="escape">
    <button
      ref="trigger"
      type="button"
      class="property-pill model-pill"
      :aria-label="`Work model: ${name}`"
      aria-haspopup="dialog"
      :aria-expanded="open"
      :title="name"
      @click="emit('toggle')"
    >
      <Icon name="sparkles" :size="14" /><span>{{ name }}</span>
    </button>
    <div
      v-if="open"
      class="composer-menu work-model-menu"
      role="dialog"
      aria-label="Work model"
      @click.self="close"
    >
      <ModelBrowser
        v-if="choices.length > 1"
        :models="choices"
        :model-value="modelValue"
        open-first
        @choose="choose"
      />
      <template v-if="!models.length">
        <p v-if="!runtimes.data.value || !me.data.value" role="status">
          {{ runtimes.isError.value ? 'Could not load your computers.' : 'Loading…' }}
        </p>
        <RouterLink v-else-if="!openCode.length" to="/machines"
          >Connect OpenCode on one of your computers</RouterLink
        >
        <button
          v-else-if="me.data.value.openrouter_key_set === false"
          type="button"
          @click="addKey"
        >
          Add an OpenRouter key…
        </button>
        <p v-else>OpenRouter models appear here within a minute or two.</p>
      </template>
    </div>
  </div>
</template>
<style scoped src="../../ui/composer-menu.css"></style>
<style scoped>
.model-pill > .icon {
  flex: none;
}
.work-model-menu {
  box-sizing: border-box;
  width: min(420px, calc(100vw - 32px));
  max-width: none;
  background: var(--surface);
}
.work-model-menu > a {
  display: block;
  padding: 8px;
  color: var(--primary-text);
}
/* Where the buttons stand in one row, a menu from the left edge would run off the form. */
@media (min-width: 848px) {
  .work-model-menu {
    left: auto !important;
    right: 0;
  }
}
/* A narrow window has no room beside the button: the menu becomes a sheet at the bottom. */
@media (max-width: 560px) {
  .work-model-menu {
    position: fixed;
    inset: auto 8px 8px !important;
    width: auto;
    max-width: none !important;
    max-height: min(640px, calc(100dvh - 16px)) !important;
    box-shadow: 0 0 0 100vmax rgb(0 0 0 / 35%);
  }
  /* A tap beside the sheet closes the sheet, not the window behind it. */
  .work-model-menu::before {
    content: '';
    position: fixed;
    inset: 0;
    z-index: -1;
  }
}
</style>
