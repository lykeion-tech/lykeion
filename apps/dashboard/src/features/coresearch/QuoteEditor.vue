<script lang="ts">
// The box opens below the passage so the passage stays readable, or above it
// when there is no room below. The .ms-sel style keeps it inside the window's sides.
// The box is about 170px tall; the margin leaves room for a longer comment.
const room = 200;
export function quotePlace(at: { top: number; bottom: number; x: number }) {
  return at.bottom + 8 + room <= window.innerHeight
    ? { '--x': `${at.x}px`, top: `${at.bottom + 8}px` }
    : {
        '--x': `${at.x}px`,
        top: 'auto',
        bottom: `${window.innerHeight - Math.max(at.top, room) + 8}px`,
      };
}
</script>
<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import Icon from '../../ui/Icon.vue';
// A comment on a selected passage: saved for the next message, or sent at once.
const props = defineProps<{
  icon: string;
  label: string;
  passage: string;
  canSend: boolean;
  // What to ask for when the comment can't be left out.
  required?: string;
}>();
const comment = defineModel<string>({ required: true });
const emit = defineEmits<{ cancel: []; save: [send: boolean] }>();
const field = ref<HTMLTextAreaElement>();
const ready = computed(() => !props.required || !!comment.value.trim());
onMounted(() => field.value?.focus());
function key(e: KeyboardEvent) {
  if (e.key !== 'Enter' || e.isComposing || e.shiftKey) return;
  e.preventDefault();
  if (ready.value) emit('save', (e.metaKey || e.ctrlKey) && props.canSend);
}
</script>
<template>
  <div class="reply-quote-editor" role="dialog" :aria-label="label">
    <div class="reply-quote-kind">
      <Icon :name="icon" :size="14" />{{ label }}
      <span class="reply-quote-passage">“{{ passage }}”</span>
    </div>
    <textarea
      ref="field"
      v-model="comment"
      class="reply-quote-field"
      rows="3"
      aria-label="Comment"
      :placeholder="required ?? 'Add an optional comment…'"
      @keydown="key"
    />
    <div class="reply-quote-actions">
      <button type="button" class="reply-quote-btn" @click="emit('cancel')">Cancel</button
      ><button
        type="button"
        class="reply-quote-btn reply-quote-btn--primary"
        :disabled="!ready"
        @click="emit('save', false)"
      >
        Save <kbd>↵</kbd></button
      ><button
        type="button"
        class="reply-quote-btn"
        :disabled="!canSend || !ready"
        :title="canSend ? undefined : 'Wait for the run to finish'"
        @click="emit('save', true)"
      >
        Send <kbd>⌘↵</kbd>
      </button>
    </div>
  </div>
</template>
