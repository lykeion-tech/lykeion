<script setup lang="ts">
import { ref } from 'vue';
import type { UploadRow } from './uploads';
defineProps<{ rows: UploadRow[] }>();
const emit = defineEmits<{ retry: [key: number]; dismiss: [key: number] }>();
const list = ref<HTMLElement>();
// The pressed button goes away with the error, so focus moves to the list.
function retry(key: number) {
  list.value?.focus?.();
  emit('retry', key);
}
</script>
<template>
  <ul v-if="rows.length" ref="list" class="upload-rows" tabindex="-1" aria-label="File uploads">
    <li v-for="row in rows" :key="row.key" :class="{ 'upload-row--failed': row.error }">
      <template v-if="row.error"
        ><span class="upload-row-text" role="alert">{{ row.name }} — {{ row.error }}</span
        ><button
          v-if="row.retryable"
          type="button"
          :aria-label="`Retry uploading ${row.name}`"
          @click="retry(row.key)"
        >
          Retry</button
        ><button
          type="button"
          :aria-label="`Dismiss ${row.name}`"
          @click="emit('dismiss', row.key)"
        >
          Dismiss
        </button></template
      ><template v-else
        ><span class="upload-row-text">{{ row.name }}</span
        ><progress max="1" :value="row.progress" :aria-label="`Uploading ${row.name}`" /><span
          class="upload-row-state"
          >{{ row.progress >= 1 ? 'Saving…' : `${Math.floor(row.progress * 100)}%` }}</span
        ></template
      >
    </li>
  </ul>
</template>
<style scoped>
.upload-rows {
  display: flex;
  flex-direction: column;
  gap: 4px;
  margin: 6px 8px 0;
  outline: none;
}
.upload-rows li {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 6px 10px;
  border: 1px solid var(--hairline);
  border-radius: 8px;
  color: var(--ink);
  font-size: var(--type-small);
}
.upload-rows .upload-row--failed {
  border-color: color-mix(in srgb, var(--priority-urgent) 35%, transparent);
  background: color-mix(in srgb, var(--priority-urgent) 8%, transparent);
}
.upload-row--failed .upload-row-text {
  color: var(--priority-urgent);
  white-space: normal;
  overflow-wrap: anywhere;
}
.upload-row-text {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.upload-rows progress {
  width: 96px;
  flex: none;
}
.upload-row-state {
  min-width: 4ch;
  text-align: right;
  font-variant-numeric: tabular-nums;
}
.upload-rows button {
  flex: none;
  font-weight: 500;
  text-decoration: underline;
}
</style>
