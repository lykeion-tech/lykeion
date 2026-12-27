<script setup lang="ts">
import { computed, ref } from 'vue';
import Icon from '../../../ui/Icon.vue';
import { readJSON, writeJSON } from '../../../storage';
import { outlineTree, type OutlineEntry, type OutlineNode } from './lib/manuscript';
import OutlineItem from './OutlineItem.vue';
const props = defineProps<{ entries: OutlineEntry[]; at?: number }>();
const emit = defineEmits<{ jump: [number] }>();

const MIN = 15,
  MAX = 80,
  STORE = 'lykeion.cowrite-outline';
const clamp = (v: number) => Math.round(Math.min(MAX, Math.max(MIN, v)));
const stored = readJSON<{ open?: unknown; share?: unknown }>(STORE, {});
const open = ref(stored.open !== false),
  // How much of the sidebar below the tabs the outline takes, in percent.
  share = ref(typeof stored.share === 'number' ? clamp(stored.share) : 50),
  closed = ref(new Set<string>()),
  box = ref<HTMLElement>();
const remember = () => writeJSON(STORE, { open: open.value, share: share.value });

const tree = computed(() => outlineTree(props.entries));
const current = computed(() => {
  if (props.at === undefined) return undefined;
  let found: string | undefined;
  const visit = (nodes: OutlineNode[]) => {
    for (const node of nodes) {
      if (node.line > props.at!) return;
      found = node.key;
      visit(node.children);
    }
  };
  visit(tree.value);
  return found;
});

function toggle() {
  open.value = !open.value;
  remember();
}
function toggleSection(key: string) {
  const next = new Set(closed.value);
  if (!next.delete(key)) next.add(key);
  closed.value = next;
}
function key(e: KeyboardEvent) {
  const next = {
    ArrowUp: share.value + 5,
    ArrowDown: share.value - 5,
    Home: MIN,
    End: MAX,
  }[e.key];
  if (next === undefined) return;
  e.preventDefault();
  share.value = clamp(next);
  remember();
}
let drag: { id: number; y: number; share: number; height: number } | undefined;
function start(e: PointerEvent) {
  if (e.button !== 0) return;
  e.preventDefault();
  const el = e.currentTarget as HTMLElement;
  el.focus();
  drag = {
    id: e.pointerId,
    y: e.clientY,
    share: share.value,
    height: box.value?.parentElement?.clientHeight ?? 0,
  };
  el.setPointerCapture(e.pointerId);
}
function move(e: PointerEvent) {
  if (drag?.id !== e.pointerId || !drag.height) return;
  share.value = clamp(drag.share + ((drag.y - e.clientY) / drag.height) * 100);
}
// Releasing the pointer drops its capture, so every way a drag ends arrives here.
function end() {
  if (!drag) return;
  drag = undefined;
  remember();
}
</script>
<template>
  <section
    v-if="entries.length"
    ref="box"
    class="ms-outline"
    :class="{ 'ms-outline--shut': !open }"
    :style="open ? { flexBasis: `${share}%` } : undefined"
    aria-label="File outline"
  >
    <div
      v-if="open"
      class="ms-outline-grip"
      role="separator"
      aria-label="Resize the file outline"
      aria-orientation="horizontal"
      :aria-valuemin="MIN"
      :aria-valuemax="MAX"
      :aria-valuenow="share"
      tabindex="0"
      title="Drag to resize"
      @keydown="key"
      @pointerdown="start"
      @pointermove="move"
      @lostpointercapture="end"
    >
      <i /><i /><i />
    </div>
    <button
      type="button"
      class="ms-outline-head type-label"
      :aria-expanded="open"
      @click="toggle"
    >
      <Icon :name="open ? 'down' : 'right'" :size="14" aria-hidden="true" />File outline
    </button>
    <ul v-if="open" class="ms-outline-list">
      <OutlineItem
        v-for="node in tree"
        :key="node.key"
        :node="node"
        :closed="closed"
        :current="current"
        @jump="emit('jump', $event)"
        @toggle="toggleSection"
      />
    </ul>
  </section>
</template>
