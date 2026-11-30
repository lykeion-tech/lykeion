<script setup lang="ts">
import { useCard } from '../../../api/queries';

const props = defineProps<{ sourceCardId?: string | null }>();
const card = useCard(() => props.sourceCardId ?? '');
</script>
<template>
  <RouterLink
    v-if="card.data.value"
    class="type-caption shrink-0 whitespace-nowrap"
    :to="'/decisions/report/' + card.data.value.id"
    >From study #{{ card.data.value.number }}</RouterLink
  >
</template>
