<script setup lang="ts">
import { ref, computed, watch, nextTick, onBeforeUnmount } from 'vue';
import Icon from '../../ui/Icon.vue';
import type { ReplyQuote } from './aristotle';
// Selecting text inside an agent reply offers to challenge it or ask about it.
// The comment is written here; saving turns it into a chip in the composer.
const props = defineProps<{ enabled: boolean; canSend: boolean }>();
const emit = defineEmits<{ quote: [ReplyQuote, boolean] }>();
const target = ref<{
    top: number;
    bottom: number;
    left: number;
    text: string;
    reply: HTMLElement;
  }>(),
  kind = ref<ReplyQuote['kind']>(),
  comment = ref(''),
  box = ref<HTMLElement>(),
  field = ref<HTMLTextAreaElement>(),
  root = ref<HTMLElement>();
// The bar sits above the passage; the comment box opens below it so the
// passage stays readable, or above it when there is no room below. It is kept
// inside the window at narrow widths.
// The box is about 170px tall; the margin leaves room for a longer comment.
const editorRoom = 200;
const place = computed(() => {
  const at = target.value!;
  if (!kind.value) return { top: `${Math.max(8, at.top - 48)}px`, left: `${at.left}px` };
  const half = Math.min(170, window.innerWidth / 2 - 8);
  const left = `${Math.min(Math.max(at.left, half + 8), window.innerWidth - half - 8)}px`;
  return at.bottom + 8 + editorRoom <= window.innerHeight
    ? { top: `${at.bottom + 8}px`, left }
    : { bottom: `${window.innerHeight - Math.max(at.top, editorRoom) + 8}px`, left, top: 'auto' };
});
const labels = { challenge: 'Challenge', ask: 'Ask' } as const;
function reply(node: Node | null) {
  const el = node instanceof Element ? node : node?.parentElement;
  return el?.closest<HTMLElement>('.msg--assistant') ?? undefined;
}
function reset() {
  target.value = undefined;
  kind.value = undefined;
  comment.value = '';
}
function check() {
  if (kind.value) return;
  const selection = window.getSelection();
  const text = selection?.toString().trim();
  const at = reply(selection?.anchorNode ?? null);
  if (
    !selection ||
    selection.isCollapsed ||
    !text ||
    !at ||
    at !== reply(selection.focusNode) ||
    !props.enabled ||
    !root.value?.contains(at)
  ) {
    target.value = undefined;
    return;
  }
  const rect = selection.getRangeAt(0).getBoundingClientRect();
  target.value = {
    top: rect.top,
    bottom: rect.bottom,
    left: rect.left + rect.width / 2,
    text,
    reply: at,
  };
}
// Defer so a click that collapses the selection is seen after it lands.
const later = () => setTimeout(check);
function keyup(e: KeyboardEvent) {
  if (e.key !== 'Escape') later();
}
async function choose(next: ReplyQuote['kind']) {
  kind.value = next;
  await nextTick();
  field.value?.focus();
}
function save(send = false) {
  if (!target.value || !kind.value) return;
  emit('quote', { kind: kind.value, passage: target.value.text, comment: comment.value }, send);
  window.getSelection()?.removeAllRanges();
  reset();
}
function fieldKey(e: KeyboardEvent) {
  if (e.key !== 'Enter' || e.isComposing || e.shiftKey) return;
  e.preventDefault();
  save((e.metaKey || e.ctrlKey) && props.canSend);
}
// A press outside closes the bar, but never throws away a typed comment.
function close(e: Event) {
  if (!target.value || box.value?.contains(e.target as Node) || comment.value.trim()) return;
  reset();
}
// Escape cancels from anywhere and hands focus back to the reply.
function escape(e: Event) {
  if ((e as KeyboardEvent).key !== 'Escape' || !target.value) return;
  e.preventDefault();
  const at = target.value.reply;
  reset();
  at.tabIndex = -1;
  at.focus({ preventScroll: true });
}
// ponytail: while a comment is open the bar stays put on scroll instead of
// following the passage; track the range rect if that drift bothers people.
const dismiss = () => !kind.value && reset();
// Window listeners live only while the bar is open.
function listen(on: boolean) {
  const toggle = (on ? window.addEventListener : window.removeEventListener).bind(window);
  toggle('pointerdown', close);
  toggle('keydown', escape);
  toggle('scroll', dismiss, true);
  toggle('resize', dismiss);
}
watch(
  () => !!target.value,
  async (shown) => {
    listen(shown);
    await nextTick();
    if (shown) box.value?.showPopover?.();
  },
);
onBeforeUnmount(() => target.value && listen(false));
</script>
<template>
  <div ref="root" style="display: contents" @mouseup="later" @keyup="keyup"><slot /></div>
  <div
    v-if="target"
    ref="box"
    popover="manual"
    class="ms-sel reply-quote"
    :class="{ 'reply-quote--editing': kind }"
    :style="place"
    data-testid="reply-quote"
  >
    <div v-if="!kind" class="ms-sel-tools" role="toolbar" aria-label="Quote the passage">
      <button type="button" class="ms-sel-tool" @click="choose('challenge')">
        <Icon name="challenge" :size="14" />Challenge</button
      ><button type="button" class="ms-sel-tool" @click="choose('ask')">
        <Icon name="ask" :size="14" />Ask
      </button>
    </div>
    <div v-else class="reply-quote-editor" role="dialog" :aria-label="labels[kind]">
      <div class="reply-quote-kind">
        <Icon :name="kind" :size="14" />{{ labels[kind] }}
        <span class="reply-quote-passage">“{{ target.text }}”</span>
      </div>
      <textarea
        ref="field"
        v-model="comment"
        class="reply-quote-field"
        rows="3"
        aria-label="Comment"
        placeholder="Add an optional comment…"
        @keydown="fieldKey"
      />
      <div class="reply-quote-actions">
        <button type="button" class="reply-quote-btn" @click="reset()">Cancel</button
        ><button type="button" class="reply-quote-btn reply-quote-btn--primary" @click="save()">
          Save <kbd>↵</kbd></button
        ><button
          type="button"
          class="reply-quote-btn"
          :disabled="!canSend"
          :title="canSend ? undefined : 'Wait for the run to finish'"
          @click="save(true)"
        >
          Send <kbd>⌘↵</kbd>
        </button>
      </div>
    </div>
  </div>
</template>
