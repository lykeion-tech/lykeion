<script setup lang="ts">
import { computed } from 'vue';
import { ApiError } from '../../api/client';
import { useProof } from '../../api/queries';
import ProofStatus from './ProofStatus.vue';

const props = defineProps<{ id: string }>();
const proof = useProof(() => props.id);
const missing = computed(
  () => proof.error.value instanceof ApiError && proof.error.value.status === 404,
);
</script>
<template>
  <p v-if="missing" class="center-empty" role="alert">This proof isn’t available.</p>
  <p v-else-if="proof.error.value" class="inline-error" role="alert">
    {{ proof.error.value.message }}
    <button class="text-button" @click="proof.refetch()">Retry</button>
  </p>
  <p v-else-if="!proof.data.value" class="center-empty" role="status">Loading proof…</p>
  <header v-else class="page-header">
    <h1>{{ proof.data.value.title }}</h1>
    <ProofStatus :proof="proof.data.value" />
  </header>
</template>
