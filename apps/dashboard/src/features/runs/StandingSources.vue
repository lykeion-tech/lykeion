<script setup lang="ts">
import { computed } from 'vue';
import type { StandingItem } from '../../api/types';
import { useKindRecords } from '../../api/queries';
import { sourceLink, sourceLinkName } from '../../lib/source-links';
import { listHeading } from './run-summary';

const props = defineProps<{
  items: StandingItem[];
  column: string;
  round: number;
  cardId: string;
  runId: string;
}>();
const emit = defineEmits<{ openOutput: [key: string] }>();

const heading = computed(() => listHeading[props.column as keyof typeof listHeading] ?? 'Sources');
// A Validation source that is not a recorded source id names a file.
const fileOf = (item: StandingItem) =>
  item.kind === 'file' || (item.kind === 'source' && !sourceLink(item.id))
    ? item.id
    : item.kind === 'value'
      ? item.file
      : undefined;
const outputs = useKindRecords(
  () => props.cardId,
  'output',
  () => props.items.some((item) => fileOf(item)),
);
// The run's own output record first, then the latest from an earlier round.
function output(item: StandingItem) {
  const name = fileOf(item);
  if (!name) return undefined;
  const named = (outputs.data.value ?? []).filter(
    (record) => record.body.name === name || record.key === name,
  );
  return named.find((record) => record.agent_run_id === props.runId) ?? named.at(-1);
}
const verdictLabels: Record<string, string> = {
  supported: 'supported',
  refuted: 'refuted',
  not_enough_info: 'not enough info',
};
const rows = computed(() =>
  props.items.map((item) => ({
    item,
    name: item.kind === 'no_qualifying' ? 'No qualifying sources' : item.title || item.id,
    link: item.kind === 'value' || item.kind === 'file' ? null : sourceLink(item.id),
    output: output(item),
    corrected: props.round > 1 && item.round === props.round,
    detail: [
      item.year ? String(item.year) : '',
      item.text ?? '',
      item.value ?? '',
      [...new Set((item.verdicts ?? []).map((v) => verdictLabels[v.verdict] ?? v.verdict))].join(
        ', ',
      ),
    ]
      .filter(Boolean)
      .join(' · '),
  })),
);
</script>
<template>
  <div class="standing-sources">
    <h4 class="type-caption standing-heading">{{ heading }} · {{ items.length }}</h4>
    <ol>
      <li v-for="(row, index) in rows" :key="index">
        <button
          v-if="row.output"
          type="button"
          class="type-label standing-name standing-open"
          @click="emit('openOutput', row.output.key)"
        >
          {{ row.name }}
        </button>
        <a
          v-else-if="row.link"
          class="type-label standing-name"
          :href="row.link.url"
          target="_blank"
          rel="noopener noreferrer"
          :aria-label="sourceLinkName(row.link, row.item.title)"
          >{{ row.name }}</a
        >
        <span v-else class="type-label standing-name">{{ row.name }}</span>
        <span v-if="row.corrected" class="type-caption standing-tag">corrected this round</span>
        <span v-if="row.detail" class="type-caption standing-detail">{{ row.detail }}</span>
      </li>
    </ol>
  </div>
</template>
<style scoped>
.standing-sources {
  margin-top: 12px;
  min-width: 0;
}
.standing-heading {
  margin: 0 0 6px;
  color: var(--muted);
  font-size: 13px;
  font-weight: 500;
}
.standing-sources ol {
  margin: 0;
  padding-left: 22px;
}
.standing-sources li {
  padding: 4px 0;
  overflow-wrap: anywhere;
}
.standing-name {
  font-weight: 500;
}
.standing-open {
  padding: 0;
  border: 0;
  background: none;
  color: var(--primary);
  font: inherit;
  font-weight: 500;
  text-align: left;
  cursor: pointer;
}
.standing-tag {
  margin-left: 6px;
  color: var(--muted);
  font-size: 13px;
}
.standing-detail {
  display: block;
  color: var(--muted);
  font-size: 13px;
}
</style>
