<script setup lang="ts">
import { computed, ref } from 'vue';
import { lazyRecordedMarkdown } from '../../ui/lazy-recorded-markdown';
import type { StandingItem } from '../../api/types';
import { useCardReview, useKindRecords, useStanding } from '../../api/queries';
import { sourceLink, sourceLinkName } from '../../lib/source-links';
import { measurementText, objectFields } from '../../lib/measurement';
import { acceptedMeasures } from './study-hand-in';
import { headline } from './run-summary';
import StandingSources from './StandingSources.vue';
import StudyFileThumbnail from '../studies/StudyFileThumbnail.vue';

const RecordedMarkdown = lazyRecordedMarkdown();

const props = defineProps<{
  handIn: Record<string, unknown>;
  role: string;
  column: string;
  reviewState?: 'unknown' | 'pending' | 'available';
  cardId?: string;
  runId?: string;
  mode?: 'full' | 'card';
  answer?: string;
  round?: number;
}>();
const emit = defineEmits<{ openOutput: [key: string] }>();
const isCard = computed(() => props.mode === 'card');
const lead = computed(() =>
  isCard.value ? headline({ hand_in: props.handIn, answer: props.answer }) : null,
);
const messageOpen = ref(false);
const standing = useStanding(
  () => props.cardId ?? '',
  () => props.column,
  () => props.round ?? 0,
  isCard,
);
// Without the standing list, the run's own hand-in, by identifier. Round 0
// never reads as corrected this round.
function handedIn(): StandingItem[] {
  const h = props.handIn,
    round = 0;
  const list = (key: string) => (Array.isArray(h[key]) ? (h[key] as unknown[]) : []);
  const field = (item: unknown, key: string) => {
    const value = objectFields(item)?.[key];
    return typeof value === 'string' ? value : '';
  };
  const ids = (kind: StandingItem['kind'], values: unknown[]) =>
    [...new Set(values.filter((id): id is string => typeof id === 'string' && !!id))].map((id) => ({
      kind,
      id,
      round,
    }));
  switch (props.column) {
    case 'grounding':
      return [
        ...ids(
          'paper',
          list('papers').map((p) => field(p, 'id')),
        ),
        ...ids(
          'dataset',
          list('datasets').map((d) => field(d, 'accession')),
        ),
      ];
    case 'hypotheses':
      return ids(
        'source',
        list('hypotheses').flatMap((x) => [
          ...(Array.isArray(objectFields(x)?.cites) ? (objectFields(x)!.cites as unknown[]) : []),
          field(objectFields(x)?.reported, 'cite'),
        ]),
      );
    case 'experimentation': {
      const values = list('values')
        .map((v) => ({
          kind: 'value' as const,
          id: field(v, 'name'),
          value: field(v, 'value'),
          file: field(v, 'file'),
          round,
        }))
        .filter((v) => v.id);
      const shown = new Set(values.map((v) => v.file));
      return [
        ...values,
        ...ids(
          'file',
          list('outputs').filter((f) => !shown.has(f as string)),
        ),
      ];
    }
    case 'validation':
      return ids(
        'source',
        list('verdicts').map((v) => field(v, 'source')),
      );
  }
  return [];
}
const standingItems = computed(() =>
  standing.isError.value ? handedIn() : (standing.data.value ?? []),
);
const outputNames = computed(() =>
  !isCard.value && props.cardId && props.runId && Array.isArray(props.handIn.outputs)
    ? props.handIn.outputs.filter((name): name is string => typeof name === 'string' && !!name)
    : [],
);
const outputRecords = useKindRecords(
  () => props.cardId ?? '',
  'output',
  () => outputNames.value.length > 0,
);
const files = computed(() =>
  outputNames.value.map((name) => ({
    name,
    record: outputRecords.data.value?.find(
      (record) =>
        record.agent_run_id === props.runId && (record.body.name === name || record.key === name),
    ),
  })),
);
const wantsMeasures = computed(
  () =>
    !isCard.value &&
    props.column === 'experimentation' &&
    Array.isArray(props.handIn.values) &&
    props.handIn.values.some((item) => typeof objectFields(item)?.measure === 'string'),
);
const card = () => props.cardId ?? '';
const hypotheses = useKindRecords(card, 'hypothesis', wantsMeasures);
const review = useCardReview(card, wantsMeasures);
const outcomes = useKindRecords(card, 'outcome', wantsMeasures);
const withdrawals = useKindRecords(card, 'withdrawn', wantsMeasures);
const needsSnapshot = computed(
  () =>
    wantsMeasures.value &&
    (outcomes.data.value ?? []).some(
      (r) => r.board_column === 'hypotheses' && r.body.verdict === 'approved_by_owner',
    ),
);
const snapshots = useKindRecords(card, 'server_checks', needsSnapshot);
const measures = computed(() =>
  acceptedMeasures(
    hypotheses.data.value ?? [],
    review.data.value?.find((c) => c.column === 'hypotheses')?.attempts ?? [],
    outcomes.data.value ?? [],
    snapshots.data.value ?? [],
    withdrawals.data.value ?? [],
  ),
);

const labels: Record<string, string> = {
  papers: 'Sources',
  datasets: 'Datasets',
  no_qualifying: 'No qualifying sources',
  hypotheses: 'Hypotheses',
  outputs: 'Outputs',
  values: 'Recorded values',
  evidence: 'Evidence (observations, not reproducible values)',
  assessments: 'Assessments',
  verdicts: 'Claim verdicts',
  flagged_errors: 'Flagged errors',
  objections: 'Objections',
  concerns: 'Concerns',
  replies: 'Responses to review',
  reason: 'Reason',
  report: 'Report',
  new_studies: 'New studies',
};
const title = computed(() =>
  props.role === 'auditor'
    ? 'Audit report'
    : props.role !== 'leader' && props.role !== 'agent'
      ? 'Member report'
      : `${props.column.charAt(0).toUpperCase()}${props.column.slice(1)} report`,
);
const stageFields: Record<string, string[]> = {
  grounding: ['papers', 'datasets', 'no_qualifying', 'replies', 'reason'],
  hypotheses: ['hypotheses', 'replies', 'reason'],
  experimentation: ['values', 'outputs', 'evidence', 'replies', 'reason'],
  validation: ['assessments', 'verdicts', 'flagged_errors', 'objections', 'replies', 'reason'],
};
const fields = computed(() =>
  props.role === 'auditor'
    ? ['concerns', 'replies', 'reason']
    : [...(stageFields[props.column] ?? []), ...Object.keys(labels)],
);
const sections = computed(() =>
  [...new Set(fields.value)].flatMap((key) => {
    const label = labels[key];
    if (!label || (key === 'outputs' && outputNames.value.length)) return [];
    const value = props.handIn[key];
    if (value == null || value === '' || (Array.isArray(value) && !value.length)) return [];
    return [{ key, label, value: Array.isArray(value) ? value : [value] }];
  }),
);
const status = computed(() =>
  props.handIn.status === 'could_not_do'
    ? 'Could not complete'
    : props.handIn.status === 'ask'
      ? 'Question for the researcher'
      : props.handIn.status === 'done' || props.handIn.status == null
        ? ''
        : `Recorded status: ${String(props.handIn.status)}`,
);
function itemEntries(section: string, item: unknown): [string, string][] {
  const fields = section === 'values' ? objectFields(item) : undefined;
  if (fields && typeof fields.measure === 'string') {
    const text = measurementText(measures.value.get(fields.measure), fields.value);
    if (text) {
      const provenance = Object.fromEntries(
        Object.entries(fields).filter(([key]) => key !== 'value' && key !== 'measure'),
      );
      return [['', text], ...entries(provenance)];
    }
  }
  return entries(item);
}
function entries(value: unknown, prefix = ''): [string, string][] {
  if (value == null || value === '') return [];
  if (Array.isArray(value)) return value.flatMap((item) => entries(item, prefix));
  if (typeof value === 'object')
    return Object.entries(value as Record<string, unknown>).flatMap(([key, item]) =>
      entries(item, [prefix, key.replace(/_/g, ' ')].filter(Boolean).join(' · ')),
    );
  return [[prefix, String(value)]];
}
</script>
<template>
  <div v-if="isCard" class="study-hand-in hand-in-card">
    <p
      v-if="lead?.text"
      class="type-body"
      :class="{ 'hand-in-finding': lead.kind === 'finding' || lead.kind === 'fallback' }"
    >
      {{ lead.text }}
    </p>
    <StandingSources
      v-if="standingItems.length"
      :items="standingItems"
      :column="column"
      :round="round ?? 0"
      :card-id="cardId ?? ''"
      :run-id="runId ?? ''"
      @open-output="emit('openOutput', $event)"
    />
    <button
      v-if="lead"
      type="button"
      class="type-label message-fold"
      :aria-expanded="messageOpen"
      :aria-controls="`run-message-${runId}`"
      @click="messageOpen = !messageOpen"
    >
      {{ messageOpen ? 'Hide the full message' : 'Read the full message' }}
    </button>
    <div :id="`run-message-${runId}`">
      <RecordedMarkdown
        v-if="!lead || messageOpen"
        class="lyk-reading"
        local-files
        :content="answer ?? ''"
      />
    </div>
  </div>
  <section v-else class="study-hand-in" :aria-label="title">
    <h3>{{ title }}</h3>
    <p v-if="status" class="report-status">{{ status }}</p>
    <p v-if="handIn.status === 'could_not_do' && handIn.reason">{{ handIn.reason }}</p>
    <p v-if="typeof handIn.finding === 'string' && handIn.finding" class="hand-in-finding">
      {{ handIn.finding }}
    </p>
    <h4 v-if="typeof handIn.answer === 'string'">
      {{
        role === 'auditor'
          ? 'Conclusion'
          : role !== 'leader' && role !== 'agent'
            ? 'Findings and handoff'
            : 'Summary'
      }}
    </h4>
    <RecordedMarkdown
      v-if="typeof handIn.answer === 'string'"
      class="lyk-reading"
      :content="handIn.answer"
    />
    <p v-else>Report text unavailable.</p>
    <p v-if="column === 'validation'">
      {{
        reviewState === 'pending'
          ? 'Review pending.'
          : reviewState === 'available'
            ? 'See Review for check results.'
            : 'Review status unavailable.'
      }}
    </p>
    <details
      v-for="section in sections"
      :key="section.key"
      :open="
        role === 'auditor'
          ? section.key === 'concerns'
          : (role === 'leader' || role === 'agent') && section.key !== 'replies'
      "
    >
      <summary>{{ section.label }}</summary>
      <div v-for="(item, index) in section.value" :key="index" class="hand-in-item">
        <p v-for="([name, text], i) in itemEntries(section.key, item)" :key="i">
          <strong v-if="name">{{ name }}: </strong
          ><a
            v-if="sourceLink(text)"
            :href="sourceLink(text)!.url"
            target="_blank"
            rel="noopener noreferrer"
            :aria-label="sourceLinkName(sourceLink(text)!)"
            >{{ text }}</a
          ><template v-else>{{ text }}</template>
        </p>
      </div>
    </details>
    <div v-if="files.length" class="hand-in-files" aria-label="Output files">
      <button
        v-for="file in files"
        :key="file.name"
        type="button"
        class="hand-in-file"
        :disabled="!file.record"
        @click="file.record && emit('openOutput', file.record.key)"
      >
        <StudyFileThumbnail
          v-if="file.record"
          :name="file.name"
          :size="
            typeof file.record.body.size_bytes === 'number'
              ? file.record.body.size_bytes
              : undefined
          "
          :url="`/api/cards/${encodeURIComponent(cardId ?? '')}/outputs/${encodeURIComponent(file.record.key)}`"
        />
        <span v-else class="file-placeholder" aria-hidden="true">FILE</span>
        <span class="file-name">{{ file.name }}</span>
      </button>
    </div>
  </section>
</template>
<style scoped>
.study-hand-in {
  min-width: 0;
  overflow-wrap: anywhere;
}
.study-hand-in h3 {
  font-size: 18px;
  font-weight: 600;
  margin-block: 16px;
}
.study-hand-in details {
  margin-top: 8px;
}
.study-hand-in summary {
  cursor: pointer;
  font-weight: 600;
}
.hand-in-finding {
  font-weight: 600;
}
.message-fold {
  margin-top: 10px;
  padding: 0;
  border: 0;
  background: none;
  color: var(--primary);
  font: inherit;
  cursor: pointer;
}
.hand-in-card .hand-in-finding {
  margin: 0;
}
.hand-in-item {
  padding: 8px 0 0 12px;
}
.hand-in-item p {
  margin: 3px 0;
}
.hand-in-files {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 12px;
}
.hand-in-file {
  width: 150px;
  padding: 0;
  overflow: hidden;
  text-align: left;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
  color: var(--text);
  cursor: pointer;
}
.hand-in-file:disabled {
  cursor: default;
}
.file-placeholder {
  height: 110px;
  display: grid;
  place-items: center;
  color: var(--muted);
  background: var(--fill-preview);
}
.file-name {
  display: block;
  padding: 8px;
  overflow-wrap: anywhere;
  font-size: 13px;
}
</style>
