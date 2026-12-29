<script lang="ts">
import type { ConnectorSummary, WorkspaceMcpSummary } from '../../api/types';

export type Connector = {
  name: string;
  catalogue?: string;
  workspace?: string;
  url?: string;
  command?: string[];
  env?: Record<string, string>;
};

// The server lowercases names too, refuses repeats and keeps these two for itself.
const key = (name: string) => name.trim().toLowerCase();
const RESERVED = ['sources', 'attachments'];

/** Every connector the lab offers, beside those already chosen. */
export function connectorChoices(
  catalogue: readonly Pick<ConnectorSummary, 'name'>[],
  servers: readonly Pick<WorkspaceMcpSummary, 'id' | 'name'>[],
  chosen: readonly Connector[] = [],
): Connector[] {
  const options: Connector[] = [...chosen];
  for (const c of catalogue)
    if (!options.some((item) => key(item.name) === key(c.name)))
      options.push({ name: c.name, catalogue: c.name });
  for (const c of servers)
    if (
      !RESERVED.includes(key(c.name)) &&
      !options.some((item) => item.workspace === c.id || key(item.name) === key(c.name))
    )
      options.push({ name: c.name, workspace: c.id });
  return options.sort((a, b) => a.name.localeCompare(b.name));
}
</script>
<script setup lang="ts">
import { computed, ref } from 'vue';
import { useConnectorLibrary, useWorkspaceMCPServers } from '../../api/queries';
defineProps<{ disabled?: boolean }>();
const chosen = defineModel<Connector[]>({ required: true });
const catalogue = useConnectorLibrary(),
  servers = useWorkspaceMCPServers();
const search = ref('');
const options = computed(() =>
  connectorChoices(catalogue.data.value ?? [], servers.data.value ?? [], chosen.value).filter((c) =>
    c.name.toLowerCase().includes(search.value.toLowerCase()),
  ),
);
const has = (connector: Connector) => chosen.value.some((item) => item.name === connector.name);
function toggle(connector: Connector, event: Event) {
  if (!(event.target as HTMLInputElement).checked)
    chosen.value = chosen.value.filter((item) => item.name !== connector.name);
  else if (!has(connector)) chosen.value = [...chosen.value, connector];
}
</script>
<template>
  <label class="picker-label" for="agent-connector-search">Choose connectors</label>
  <input
    id="agent-connector-search"
    v-model="search"
    class="picker-search"
    type="search"
    placeholder="Search connectors…"
    @keydown.enter.prevent
  />
  <fieldset class="capability-list" :disabled="disabled" aria-label="Connectors">
    <label v-for="connector in options" :key="connector.name">
      <input type="checkbox" :checked="has(connector)" @change="toggle(connector, $event)" />
      {{ connector.name }}<small v-if="connector.workspace">Workspace</small>
    </label>
  </fieldset>
  <p v-if="!options.length" class="picker-empty" role="status">No connectors found.</p>
</template>
<style scoped src="./capability-choices.css"></style>
