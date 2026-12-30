<script setup lang="ts">
import { ref } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { api } from '../../api/client';
import { keys } from '../../api/keys';
import { notify } from '../../state/notice';
import Modal from '../../ui/Modal.vue';

/** Settings → API Tokens' OpenRouter key, without leaving a half-filled form. */
const emit = defineEmits<{ close: [] }>();
const client = useQueryClient();
const key = ref(''),
  busy = ref(false),
  error = ref('');
async function save() {
  if (!key.value.trim() || busy.value) return;
  busy.value = true;
  error.value = '';
  try {
    await api('PUT', '/api/me/openrouter-key', { key: key.value.trim() });
    await client.invalidateQueries({ queryKey: keys.me });
    notify('OpenRouter key saved. Its models appear here within a minute or two.');
    emit('close');
  } catch (e) {
    error.value = (e as Error).message;
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <Modal title="Add an OpenRouter key" @close="busy || emit('close')">
    <form class="directory-form" @submit.prevent="save">
      <h2>Add an OpenRouter key</h2>
      <p class="muted">
        OpenCode uses this key for OpenRouter models on your own computers. You can replace or
        remove it in Settings, under API Tokens.
      </p>
      <input
        v-model="key"
        type="password"
        autocomplete="off"
        autofocus
        aria-label="OpenRouter key"
        placeholder="OpenRouter API key (sk-or-…)"
      />
      <p v-if="error" class="inline-error" role="alert">{{ error }}</p>
      <footer>
        <button type="button" class="button" :disabled="busy" @click="emit('close')">Cancel</button
        ><button type="submit" class="button primary" :disabled="busy || !key.trim()">
          Save key
        </button>
      </footer>
    </form>
  </Modal>
</template>
<style scoped>
p {
  margin: 0;
  font-size: 14px;
  line-height: 22px;
}
</style>
