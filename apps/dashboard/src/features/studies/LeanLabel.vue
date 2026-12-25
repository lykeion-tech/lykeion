<script setup lang="ts">
import type { LeanFileStatus } from '../../lib/lean-file';
defineProps<{ status?: LeanFileStatus }>();
const labels: Record<LeanFileStatus, string> = {
  builds: 'Builds in Lean, not rechecked yet',
  checked: 'Lean checked this file',
  rejected: "Lean's recheck rejected this file",
};
</script>
<template>
  <span v-if="status" class="lean-label type-caption" :class="{ rejected: status === 'rejected' }"
    >{{ labels[status]
    }}<template v-if="status === 'checked'"
      >{{ ' ' }}<span class="caveat">Nobody has approved what it states.</span></template
    ></span
  >
</template>
<style scoped>
.lean-label {
  color: var(--text);
  font-size: 13px;
  overflow-wrap: anywhere;
}
.rejected {
  color: var(--error-text);
}
.caveat {
  display: block;
  color: var(--muted);
}
</style>
