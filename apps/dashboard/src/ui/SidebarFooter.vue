<script setup lang="ts">
import { ref } from 'vue';
import { useRoute } from 'vue-router';
import Icon from './Icon.vue';
withDefaults(
  defineProps<{
    userName: string;
    workspaceName: string;
    avatarUrl?: string;
    menuOpen?: boolean;
    helpOpen?: boolean;
  }>(),
  { menuOpen: false, helpOpen: false },
);
const emit = defineEmits<{ toggleWorkspace: []; toggleHelp: [] }>();
const route = useRoute();
const workspaceTrigger = ref<HTMLButtonElement>();
const helpTrigger = ref<HTMLButtonElement>();
defineExpose({
  focusWorkspace: () => workspaceTrigger.value?.focus(),
  focusHelp: () => helpTrigger.value?.focus(),
});
</script>
<template>
  <div class="sidebar-bottom">
    <RouterLink
      to="/updates"
      class="nav-item"
      :class="{ selected: route.meta.page === 'updates' }"
      :aria-current="route.meta.page === 'updates' ? 'page' : undefined"
      ><Icon name="download" />Updates</RouterLink
    >
    <div class="settings-line">
      <button
        ref="workspaceTrigger"
        class="workspace-switch nav-item"
        :title="workspaceName"
        data-shell-menu-trigger
        aria-haspopup="menu"
        :aria-expanded="menuOpen"
        aria-controls="workspace-menu"
        @click="emit('toggleWorkspace')"
        @keydown.up.prevent="!menuOpen && emit('toggleWorkspace')"
      >
        <span class="workspace-avatar user-avatar"
          ><img v-if="avatarUrl" :src="avatarUrl" alt="" /><template v-else>{{
            (userName[0] ?? '?').toUpperCase()
          }}</template></span
        ><span class="workspace-switch-name">{{ userName }}</span
        ><Icon name="down" class="push-right" :size="14" /></button
      ><button
        ref="helpTrigger"
        class="icon-button"
        aria-label="Help"
        data-shell-menu-trigger
        aria-haspopup="menu"
        :aria-expanded="helpOpen"
        aria-controls="help-menu"
        @click="emit('toggleHelp')"
        @keydown.up.prevent="!helpOpen && emit('toggleHelp')"
      >
        <Icon name="help" />
      </button>
    </div>
  </div>
</template>
<style scoped>
.user-avatar {
  overflow: hidden;
}
/* The 20px disc overhangs the 16px icon column by 2px each side, so it centres
   on the Updates icon above it and the name starts where "Updates" does. */
.workspace-switch > .user-avatar {
  margin-inline: -2px;
}
.user-avatar img {
  width: 100%;
  height: 100%;
  object-fit: cover;
}
</style>
