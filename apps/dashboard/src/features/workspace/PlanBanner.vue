<script setup lang="ts">
import { computed, watch } from 'vue';
import { usePlan, useWorkspaces } from '../../api/queries';
import { planRefusals, workspaceId } from '../../api/session';

const plan = usePlan();
const workspaces = useWorkspaces();
const owner = computed(
  () => workspaces.data.value?.find((w) => w.id === workspaceId.value)?.role === 'owner',
);
watch(planRefusals, () => void plan.refetch());
const banner = computed(() => {
  const p = plan.data.value;
  if (!p?.on) return;
  if (p.read_only_at) {
    const day = new Date(p.read_only_at).toLocaleDateString('en-GB', {
      day: 'numeric',
      month: 'long',
    });
    return {
      text: p.read_only
        ? `This workspace is read-only. It has ${p.members} people and its plan allows ${p.seats}.`
        : `This workspace has ${p.members} people and its plan allows ${p.seats}. It becomes read-only on ${day}.`,
      link: 'See plans',
    };
  }
  if (owner.value && p.status === 'past_due' && p.seller === 'apple')
    return {
      text: 'The last payment failed. Update your payment method with Apple to keep your plan.',
      link: 'See plan',
    };
  if (owner.value && p.status === 'past_due')
    return {
      text: 'The last payment failed. Update the card to keep your plan.',
      link: 'Manage billing',
    };
  return undefined;
});
</script>
<template>
  <p v-if="banner" class="plan-banner" role="status">
    {{ banner.text }}
    <RouterLink v-if="owner" to="/settings?tab=plan">{{ banner.link }}</RouterLink>
    <template v-else>Ask an owner to fix this.</template>
  </p>
</template>
<style scoped>
.plan-banner {
  flex: none;
  padding: 10px 16px;
  border-bottom: 1px solid var(--border);
  background: var(--input);
  font-size: 13px;
  line-height: 18px;
}
.plan-banner a {
  color: var(--primary-text);
  white-space: nowrap;
}
</style>
