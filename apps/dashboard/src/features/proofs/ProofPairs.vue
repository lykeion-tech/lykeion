<script setup lang="ts">
import { onUnmounted } from 'vue';
import HighlightedSource from '../runs/HighlightedSource.vue';
import type { RowGroup } from './proof-status';

defineProps<{ groups: RowGroup[] }>();
// Green says Lean's final check passed, so no other note has it.
const tones: Record<string, string> = {
  'Checked by Lean': 'chip-done',
  'Builds in Lean': 'proof-builds',
  'Agent working on this': 'proof-running',
};
// Marks the blocks with more code than they show, whose hint the styles then show.
const sizes = new ResizeObserver((blocks) => {
  for (const { target } of blocks)
    target.toggleAttribute('data-scrolls', target.scrollHeight > target.clientHeight);
});
onUnmounted(() => sizes.disconnect());
const vScrolls = {
  mounted: (block: HTMLElement) => sizes.observe(block),
  unmounted: (block: HTMLElement) => sizes.unobserve(block),
};
</script>
<template>
  <div class="proof-pairs">
    <div class="pairs-head" aria-hidden="true"><span>In words</span><span>In Lean</span></div>
    <template v-for="(group, g) in groups" :key="g">
      <header v-if="group.title" class="pairs-about">
        <h2>{{ group.title }}</h2>
        <p v-if="group.about">{{ group.about }}</p>
      </header>
      <div v-for="(row, i) in group.rows" :key="i" class="pair" :class="{ context: row.context }">
        <div class="pair-words">
          <p v-if="row.words" :class="{ 'pair-missing': row.context }">{{ row.words }}</p>
          <p v-else-if="!row.context" class="pair-missing">No explanation yet</p>
          <span v-if="row.note" class="chip" :class="tones[row.note]">{{ row.note }}</span>
        </div>
        <div class="pair-lean">
          <template v-if="row.lean">
            <HighlightedSource v-scrolls :code="row.lean" language="lean" />
            <small>Scroll the block to read it all.</small>
          </template>
          <p v-else class="pair-missing">Not written yet</p>
          <div v-if="row.goals?.length" class="pair-goals">
            <h3>Left to prove</h3>
            <template v-for="(goal, j) in row.goals" :key="j">
              <HighlightedSource v-scrolls :code="goal" language="lean" />
              <small>Scroll the block to read it all.</small>
            </template>
          </div>
        </div>
      </div>
    </template>
  </div>
</template>
<style scoped>
.proof-pairs {
  container-type: inline-size;
  font-size: 14px;
  line-height: 1.5;
}
.pairs-head,
.pair {
  display: grid;
  grid-template-columns: minmax(0, 5fr) minmax(0, 6fr);
  border-bottom: 1px solid var(--border);
}
.pairs-head {
  position: sticky;
  top: 0;
  z-index: 1;
  background: var(--table-header);
  color: var(--muted);
  font-size: 13px;
}
.pairs-head > span,
.pair-words,
.pair-lean {
  min-width: 0;
  padding: 16px 20px;
}
.pairs-head > span {
  padding-block: 8px;
}
.pairs-about {
  padding: 16px 20px 12px;
  border-bottom: 1px solid var(--border);
}
.pairs-about h2 {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
}
.pairs-about p {
  max-width: 80ch;
  margin: 2px 0 0;
  color: var(--muted);
  font-size: 13px;
}
.context > div {
  padding-block: 8px;
}
.pair-words p {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.pair-words .chip {
  margin-top: 8px;
}
.pair-missing,
.pair-lean small {
  color: var(--muted);
}
.pair-lean small {
  display: none;
  margin-top: 6px;
  font-size: 13px;
}
.pair-lean :deep(pre[data-scrolls] + small) {
  display: block;
}
.pair-lean :deep(pre) {
  max-height: 440px;
  border-radius: 6px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.pair-lean :deep(pre:not(.highlighted)) {
  background: var(--input);
}
.pair-lean :deep(.line-number) {
  display: none;
}
.pair-goals {
  margin-top: 12px;
  padding-left: 12px;
  border-left: 2px solid var(--stage-experimentation-dot);
}
.pair-goals h3 {
  margin: 0 0 6px;
  color: var(--muted);
  font-size: 13px;
  font-weight: 400;
}
.pair-goals :deep(pre:not(:first-of-type)) {
  margin-top: 8px;
}
.proof-builds {
  background: transparent;
  box-shadow: inset 0 0 0 1px var(--control-border);
  color: var(--text);
}
.proof-running {
  background: var(--stage-experimentation-bg);
  color: color-mix(in srgb, var(--stage-experimentation-dot) 30%, var(--text));
}
@container (max-width: 820px) {
  .pairs-head {
    display: none;
  }
  .pair {
    grid-template-columns: minmax(0, 1fr);
  }
  .pair-lean {
    padding-top: 0;
  }
}
</style>
