<script setup lang="ts">
import type { Comment } from '../../api/types';
import Icon from '../../ui/Icon.vue';
import { canRemoveComment } from './comment-removal';

defineProps<{ comment: Comment; authorId?: string; cancelling?: string; quiet?: boolean }>();
const emit = defineEmits<{ remove: [id: string] }>();
</script>

<template>
  <button
    v-if="canRemoveComment(comment, authorId)"
    type="button"
    class="reply-remove"
    :class="{ quiet }"
    aria-label="Remove comment"
    :title="comment.delivery ? 'Remove comment (already delivered)' : 'Remove comment'"
    :disabled="!!cancelling"
    @click="emit('remove', comment.id)"
  >
    <Icon name="trash" :size="quiet ? 14 : 15" />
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
/* Match the Copy button's styling in a boxed study comment. */
.reply-remove.quiet {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  margin-left: auto;
  width: auto;
  height: auto;
  border: 0;
  border-radius: 4px;
  padding: 3px 6px;
  background: transparent;
  color: var(--text);
  font-size: 13px;
  line-height: 0;
}
.reply-remove.quiet:hover,
.reply-remove.quiet:focus-visible {
  color: var(--text);
  background: var(--surface);
}
/* The bin sits in the corner opposite the comment's alignment. */
.who.mine .reply-remove.quiet {
  order: -1;
  margin-left: 0;
  margin-right: auto;
}
</style>
