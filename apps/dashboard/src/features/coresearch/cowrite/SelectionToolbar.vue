<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, nextTick, watch } from 'vue';
import Icon from '../../../ui/Icon.vue';
import QuoteEditor, { quotePlace } from '../QuoteEditor.vue';
import { MANUSCRIPT_LABELS, type PaperNote } from './lib/manuscript';
export interface SelectionTarget {
  rect: { top: number; left: number; width: number; height: number };
  from: number;
  to: number;
  quote: string;
  path: string;
  line: number;
}
const props = withDefaults(
  defineProps<{
    target: SelectionTarget;
    owner: boolean;
    canSend?: boolean;
    people?: { id: string; name: string }[];
  }>(),
  { people: () => [] },
);
const emit = defineEmits<{
  // A box opened: the passage it is about is the one selected now.
  open: [];
  // Stays open until its owner closes it, so a refused note keeps its words.
  note: [SelectionTarget, PaperNote['kind'], string, boolean];
  comment: [SelectionTarget, string, string[]];
  close: [];
}>();
const mode = ref<'tools' | 'comment' | PaperNote['kind']>('tools'),
  text = ref(''),
  caret = ref(0),
  holdsFocus = ref(false),
  box = ref<HTMLElement>(),
  field = ref<HTMLInputElement>();
const labels = { proofread: 'Proofread', edit: 'Edit with AI' } as const;
const mentioned = new Map<string, string>();
const atQuery = computed(() =>
  mode.value === 'comment'
    ? /(?:^|\s)@([^\s@]*)$/.exec(text.value.slice(0, caret.value))?.[1]
    : undefined,
);
const matches = computed(() =>
  atQuery.value === undefined
    ? []
    : props.people
        .filter((p) => p.name.toLowerCase().includes(atQuery.value!.toLowerCase()))
        .slice(0, 6),
);
async function pick(person: { id: string; name: string }) {
  const before = text.value.slice(0, caret.value).replace(/@([^\s@]*)$/, `@${person.name} `);
  text.value = before + text.value.slice(caret.value);
  mentioned.set(person.name, person.id);
  await nextTick();
  field.value?.focus();
  field.value?.setSelectionRange(before.length, before.length);
  caret.value = before.length;
}
function submit() {
  const said = text.value.trim();
  if (!said) return;
  emit('comment', props.target, said, [
    ...new Set([...mentioned].filter(([name]) => said.includes(`@${name}`)).map(([, id]) => id)),
  ]);
  emit('close');
}
function key(e: KeyboardEvent) {
  if (e.key !== 'Escape') return;
  e.preventDefault();
  if (mode.value === 'tools') emit('close');
  else {
    mode.value = 'tools';
    text.value = '';
  }
}
function barKey(e: KeyboardEvent) {
  if (mode.value !== 'tools' || e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.key === 'p' && props.owner) {
    e.preventDefault();
    mode.value = 'proofread';
  } else if (e.key === 'c') {
    e.preventDefault();
    mode.value = 'comment';
  } else if (e.key === 'e' && props.owner) {
    e.preventDefault();
    mode.value = 'edit';
  }
}
// Words already typed are never thrown away by a press, a scroll or a resize.
const typed = () => mode.value !== 'tools' && !!text.value.trim();
defineExpose({ typed });
const gone = () => typed() || emit('close');
const outside = (e: Event) => {
  if (!box.value?.contains(e.target as Node)) gone();
};
// Only the paper moving takes the passage away, not the conversation scrolling.
const scrolled = (e: Event) => {
  if ((e.target as Element).querySelector('.cm-content')) gone();
};
watch(mode, async () => {
  if (mode.value === 'tools') return;
  emit('open');
  await nextTick();
  field.value?.focus();
});
onMounted(() => {
  box.value?.showPopover?.();
  window.addEventListener('scroll', scrolled, true);
  window.addEventListener('resize', gone);
  window.addEventListener('keydown', key);
  window.addEventListener('pointerdown', outside);
});
onBeforeUnmount(() => {
  window.removeEventListener('scroll', scrolled, true);
  window.removeEventListener('resize', gone);
  window.removeEventListener('keydown', key);
  window.removeEventListener('pointerdown', outside);
});
const quote = computed(() =>
  props.target.quote.length > 60 ? `${props.target.quote.slice(0, 60)}…` : props.target.quote,
);
const place = computed(() => {
  const { top, left, width, height } = props.target.rect;
  const x = left + width / 2;
  return mode.value === 'edit' || mode.value === 'proofread'
    ? quotePlace({ top, bottom: top + height, x })
    : { '--x': `${x}px`, '--y': `${top - 48}px` };
});
const hint = (name: string, key: string) => (holdsFocus.value ? `${name} (${key})` : name);
</script>
<template>
  <!-- Manual, not auto: the selection is reported on mouseup, and the
       browser's light dismiss for that same press would close an auto
       popover the moment it opens. Outside presses and Escape are handled
       here instead. -->
  <div
    ref="box"
    popover="manual"
    class="ms-sel"
    :class="`ms-sel--${mode}`"
    :style="place"
    data-testid="ms-sel"
    @keydown="barKey"
    @focusin="holdsFocus = true"
    @focusout="!box?.contains($event.relatedTarget as Node) && (holdsFocus = false)"
  >
    <div
      v-if="mode === 'tools'"
      class="ms-sel-tools"
      role="toolbar"
      aria-label="Ask about the passage"
    >
      <button
        v-if="owner"
        type="button"
        class="ms-sel-tool"
        :title="hint('Proofread', 'p')"
        @click="mode = 'proofread'"
      >
        <Icon name="proofread" :size="14" />Proofread</button
      ><button
        type="button"
        class="ms-sel-tool"
        :title="hint('Comment', 'c')"
        @click="mode = 'comment'"
      >
        <Icon name="chat" :size="14" />Comment</button
      ><button
        v-if="owner"
        type="button"
        class="ms-sel-tool"
        :title="hint('Edit with AI', 'e')"
        @click="mode = 'edit'"
      >
        <Icon name="edit" :size="14" />Edit with AI
      </button>
    </div>
    <QuoteEditor
      v-else-if="mode !== 'comment'"
      v-model="text"
      :icon="mode"
      :label="labels[mode]"
      :passage="target.quote"
      :can-send="!!canSend"
      :required="mode === 'edit' ? 'What should change?' : undefined"
      @cancel="emit('close')"
      @save="emit('note', target, mode, text.trim(), $event)"
    />
    <div v-else class="ms-sel-editor">
      <div class="ms-sel-quote">“{{ quote }}”</div>
      <div class="ms-sel-chips">
        <button
          v-for="label in MANUSCRIPT_LABELS"
          :key="label.id"
          type="button"
          class="ms-sel-chip"
          @click="text = text.trim() ? `${text.trim()} ${label.sentence}` : label.sentence"
        >
          {{ label.text }}
        </button>
      </div>
      <input
        ref="field"
        v-model="text"
        class="ms-sel-field"
        type="text"
        aria-label="Comment on the passage"
        placeholder="What about it?"
        @input="caret = ($event.target as HTMLInputElement).selectionStart ?? text.length"
        @select="caret = ($event.target as HTMLInputElement).selectionStart ?? 0"
        @keydown.enter.exact.prevent="
          !$event.isComposing && (matches.length ? pick(matches[0]!) : submit())
        "
      />
      <div
        v-if="matches.length"
        class="ms-sel-mentions"
        role="listbox"
        aria-label="Mention a member"
      >
        <button
          v-for="person in matches"
          :key="person.id"
          type="button"
          role="option"
          :aria-selected="false"
          class="ms-sel-mention"
          @mousedown.prevent="pick(person)"
        >
          {{ person.name }}
        </button>
      </div>
    </div>
  </div>
</template>
