<script setup lang="ts">
import { ref } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { api } from '../../api/client';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import { lazyRecordedMarkdown } from '../../ui/lazy-recorded-markdown';
import { useStudyComposer } from '../../state/study-composer';
import type { CommentReply } from '../../api/types';
import CopyButton from '../coresearch/CopyButton.vue';

const props = defineProps<{
  reply: CommentReply;
  agentName: string;
  isOwner: boolean;
  message: string;
  cardId: string;
}>();
const RecordedMarkdown = lazyRecordedMarkdown();
const client = useQueryClient();
const { openComposer } = useStudyComposer();
const busy = ref(false);
const error = ref('');

// Reopen and Redo send the comment itself as the guidance.
async function post(action: 'reopen' | 'redo') {
  if (busy.value) return;
  const ws = workspaceId.value;
  busy.value = true;
  error.value = '';
  try {
    await api('POST', `/api/cards/${props.cardId}/${action}`, { guidance: props.message }, undefined, {
      workspace: ws,
    });
    await Promise.all([
      client.invalidateQueries({ queryKey: keys.card(ws, props.cardId) }),
      client.invalidateQueries({ queryKey: keys.cards(ws) }),
      client.invalidateQueries({ queryKey: keys.comments(ws, props.cardId) }),
    ]);
  } catch (e) {
    error.value = (e as Error).message;
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <div v-if="reply.status === 'answered' && reply.answer" class="comment-reply">
    <div class="who type-caption">
      <span class="avatar">{{ agentName[0] }}</span
      >{{ agentName }}
    </div>
    <RecordedMarkdown class="lyk-reading" :content="reply.answer" />
    <div class="copy-row"><CopyButton :text="reply.answer" label="Copy reply" /></div>
    <div v-if="isOwner && reply.needs" class="actions">
      <button
        v-if="reply.needs === 'reopen'"
        type="button"
        class="text-button"
        :disabled="busy"
        @click="post('reopen')"
      >
        Reopen study
      </button>
      <button
        v-else-if="reply.needs === 'redo'"
        type="button"
        class="text-button"
        :disabled="busy"
        @click="post('redo')"
      >
        Redo this stage
      </button>
      <button
        v-else
        type="button"
        class="text-button"
        :disabled="busy"
        @click="openComposer(undefined, undefined, undefined, undefined, message)"
      >
        Start a follow-up study
      </button>
    </div>
    <p v-if="error" class="type-caption error" role="alert">{{ error }}</p>
  </div>
</template>

<style scoped>
.comment-reply {
  display: flex;
  flex-direction: column;
  gap: 6px;
  margin-top: 6px;
}
.who {
  display: flex;
  align-items: center;
  gap: 6px;
  font-weight: 500;
}
.copy-row {
  display: flex;
  margin-top: -4px;
  opacity: 0;
}
.comment-reply:hover .copy-row,
.copy-row:focus-within {
  opacity: 1;
}
.copy-row :deep(.quiet-action) {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  border: 0;
  border-radius: 4px;
  padding: 3px 6px;
  margin-left: -6px;
  background: transparent;
  color: var(--muted);
  font-size: 13px;
}
.copy-row :deep(.quiet-action:hover) {
  color: var(--text);
  background: var(--hover);
}
@media (hover: none) {
  .copy-row {
    opacity: 1;
  }
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.error {
  margin: 0;
  color: var(--error-text);
}
</style>
