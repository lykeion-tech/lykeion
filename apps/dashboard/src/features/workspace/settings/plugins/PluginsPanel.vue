<script setup lang="ts">
import { computed } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { usePlugins } from '../../../../api/plugins';
import { useWorkspaces } from '../../../../api/queries';
import { workspaceId } from '../../../../api/session';
import Icon from '../../../../ui/Icon.vue';
import {
  actionLabel,
  categoryLabels,
  categoryOrder,
  filterApps,
  isGoogleUnconfigured,
  isManager,
  pluginApps,
  pluginPath,
  statusOf,
  statusText,
} from './plugins-model';

const route = useRoute();
const router = useRouter();
const plugins = usePlugins();
const workspaces = useWorkspaces();
const manager = computed(() =>
  isManager(workspaces.data.value?.find((w) => w.id === workspaceId.value)?.role),
);
const text = (value: unknown) => (typeof value === 'string' ? value : '');
// The search and the category live in the address, so a list can be linked.
const q = computed(() => text(route.query.q));
const category = computed(() => text(route.query.category));
function setQuery(name: 'q' | 'category', value: string) {
  void router.replace({ query: { ...route.query, [name]: value || undefined } });
}
const states = computed(() => new Map((plugins.data.value?.plugins ?? []).map((p) => [p.slug, p])));
const googleConfigured = computed(() => plugins.data.value?.google_configured);
const rows = computed(() =>
  filterApps(pluginApps, q.value, category.value).map((app) => {
    const status = statusOf(app, states.value.get(app.slug));
    const unconfigured =
      isGoogleUnconfigured(app, googleConfigured.value) && status === 'not_connected';
    return { app, status, unconfigured, label: actionLabel(app, status, manager.value) };
  }),
);
const iconSrc = (icon: string) => `${import.meta.env.BASE_URL}${icon.replace(/^\//, '')}`;
</script>
<template>
  <section class="plugins">
    <div class="toolbar">
      <label class="search"
        ><Icon name="search" :size="16" /><input
          type="search"
          placeholder="Search plugins"
          aria-label="Search plugins"
          :value="q"
          @input="setQuery('q', ($event.target as HTMLInputElement).value)"
      /></label>
      <div class="pills" role="group" aria-label="Category">
        <button
          class="pill"
          :class="{ selected: !category }"
          :aria-pressed="!category"
          @click="setQuery('category', '')"
        >
          All
        </button>
        <button
          v-for="c in categoryOrder"
          :key="c"
          class="pill"
          :class="{ selected: category === c }"
          :aria-pressed="category === c"
          @click="setQuery('category', c)"
        >
          {{ categoryLabels[c] }}
        </button>
      </div>
    </div>
    <p v-if="plugins.isError.value" class="inline-error" role="alert">
      Could not load plugins.
      <button class="button" @click="plugins.refetch()">Retry</button>
    </p>
    <div v-if="rows.length" class="setting-box">
      <div v-for="row in rows" :key="row.app.slug" class="app-row" :data-app="row.app.slug">
        <img class="icon" :src="iconSrc(row.app.icon)" alt="" width="32" height="32" />
        <RouterLink class="name" :to="pluginPath(row.app.slug)"
          >{{ row.app.name }}<small>{{ row.app.tagline }}</small></RouterLink
        >
        <span class="status" :data-status="row.unconfigured ? 'unconfigured' : row.status"
          ><i class="dot" aria-hidden="true" />{{
            row.unconfigured ? 'Not configured' : statusText(row.status)
          }}</span
        >
        <button
          v-if="row.unconfigured && manager"
          type="button"
          class="button"
          :disabled="true"
          :aria-label="`${row.label} ${row.app.name} (unavailable)`"
          title="This server has no Google sign-in app configured."
        >
          {{ row.label }}
        </button>
        <RouterLink
          v-else
          class="button"
          :to="pluginPath(row.app.slug)"
          :aria-label="`${row.label} ${row.app.name}`"
          >{{ row.label }}</RouterLink
        >
      </div>
    </div>
    <p v-else-if="!plugins.isError.value" class="empty">No apps match “{{ q }}”.</p>
  </section>
</template>
<style scoped src="../integration-settings.css"></style>
<style scoped>
.toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
  margin-bottom: 16px;
}
.search {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1 1 220px;
  min-width: 0;
  padding: 0 12px;
  height: 36px;
  background: var(--input);
  border: 1px solid var(--border);
  border-radius: 10px;
}
.search:focus-within {
  outline: 2px solid var(--focus-ring);
  outline-offset: 2px;
}
.search input {
  flex: 1;
  min-width: 0;
  border: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  outline: none;
}
.pills {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.pill {
  height: 30px;
  padding: 0 12px;
  border-radius: 999px;
  border: 1px solid var(--border);
  background: transparent;
  color: var(--muted);
  font: inherit;
  font-size: 13px;
  cursor: pointer;
}
.pill.selected {
  color: inherit;
  background: var(--input);
  border-color: currentColor;
}
.app-row + .app-row {
  border-top: 1px solid var(--border);
}
.icon {
  border-radius: 8px;
  flex: none;
}
a.name {
  color: inherit;
  text-decoration: none;
}
.status {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--muted);
  font-size: 13px;
  white-space: nowrap;
}
.dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: currentColor;
}
/* Text stays on theme tokens for contrast; only the dot carries the status colour. */
.status[data-status='connected'],
.status[data-status='needs_reconnect'] {
  color: var(--text);
}
.status[data-status='connected'] .dot {
  background: #1a7f4b;
}
.status[data-status='needs_reconnect'] .dot {
  background: #d97706;
}
.empty {
  color: var(--muted);
  font-size: 14px;
}
</style>
