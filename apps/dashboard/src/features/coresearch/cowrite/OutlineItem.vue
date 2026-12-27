<script setup lang="ts">
import { computed, useId } from 'vue';
import Icon from '../../../ui/Icon.vue';
import type { OutlineNode } from './lib/manuscript';
const props = defineProps<{ node: OutlineNode; closed: Set<string>; current?: string }>();
const emit = defineEmits<{ jump: [number]; toggle: [string] }>();
const list = useId();
const open = computed(() => !props.closed.has(props.node.key));
// A closed section stands in for the heading the cursor is under.
const here = computed(
  () =>
    props.current === props.node.key ||
    (!open.value && !!props.current?.startsWith(`${props.node.key}\n`)),
);
</script>
<template>
  <li>
    <div class="ms-outline-line">
      <button
        v-if="node.children.length"
        type="button"
        class="ms-outline-toggle"
        :aria-expanded="open"
        :aria-controls="open ? list : undefined"
        :aria-label="`Subsections of ${node.title}`"
        @click="emit('toggle', node.key)"
      >
        <Icon :name="open ? 'down' : 'right'" :size="14" aria-hidden="true" /></button
      ><button
        type="button"
        class="ms-outline-row"
        :class="{ 'is-current': here }"
        :aria-current="here ? 'true' : undefined"
        :title="node.title"
        @click="emit('jump', node.line)"
      >
        {{ node.title }}
      </button>
    </div>
    <ul v-if="node.children.length && open" :id="list" class="ms-outline-children">
      <OutlineItem
        v-for="child in node.children"
        :key="child.key"
        :node="child"
        :closed="closed"
        :current="current"
        @jump="emit('jump', $event)"
        @toggle="emit('toggle', $event)"
      />
    </ul>
  </li>
</template>
