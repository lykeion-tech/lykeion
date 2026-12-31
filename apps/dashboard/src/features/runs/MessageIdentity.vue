<script setup lang="ts">
import { computed } from 'vue';
import { timeAgo } from '../../lib/studies';

const props = defineProps<{
  time?: string | null;
  nameClass?: string;
  hideInvalidTime?: boolean;
}>();
const showTime = computed(
  () => !props.hideInvalidTime || (!!props.time && Number.isFinite(Date.parse(props.time))),
);
</script>

<template>
  <span class="run-identity">
    <span class="message-author" :class="nameClass"><slot /></span>
    <span v-if="showTime" class="run-meta"
      ><time :datetime="time ?? undefined">{{ timeAgo(time ?? '') }}</time></span
    >
  </span>
</template>

<style scoped>
.run-identity {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 10px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.message-author {
  font-weight: 500;
}
.run-meta {
  color: var(--message-time-color, var(--muted));
  font-size: 13px;
  font-weight: 400;
}
</style>

<style>
:root[data-theme='dark'] .study-content .human-comment {
  --message-time-color: var(--muted);
}
</style>
