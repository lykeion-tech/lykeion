<script setup lang="ts">
import type { Comment } from '../../api/types';
import Icon from '../../ui/Icon.vue';

defineProps<{ comment: Comment; authorId?: string; cancelling?: string }>();
const emit = defineEmits<{ remove: [id: string] }>();
</script>

<template>
  <button
    v-if="authorId && comment.author_id === authorId && !comment.cancelled"
    type="button"
    class="reply-remove"
    aria-label="Remove comment"
    :title="comment.delivery ? 'Remove comment (already delivered)' : 'Remove comment'"
    :disabled="!!cancelling"
    @click="emit('remove', comment.id)"
  >
    <Icon name="trash" :size="15" />
  </button>
</template>

<style scoped>
.reply-remove {
  display: inline-grid;
  place-items: center;
  flex: none;
  margin-left: auto;
  width: 24px;
  height: 24px;
  padding: 0;
  border: 0;
  background: transparent;
  border-radius: 50%;
  color: var(--muted);
}
.reply-remove:hover,
.reply-remove:focus-visible {
  background: var(--hover);
  color: var(--text);
}
.human-comment .reply-remove {
  margin-left: 0;
  color: var(--text);
}
.human-comment .reply-remove:hover,
.human-comment .reply-remove:focus-visible {
  background: var(--surface);
  color: var(--text);
}
</style>
