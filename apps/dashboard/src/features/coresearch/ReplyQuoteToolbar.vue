<script setup lang="ts">
import { ref, computed, watch, nextTick, onBeforeUnmount } from 'vue';
import Icon from '../../ui/Icon.vue';
import QuoteEditor, { quotePlace } from './QuoteEditor.vue';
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
  root = ref<HTMLElement>();
const place = computed(() => {
  const { top, bottom, left: x } = target.value!;
  return kind.value
    ? quotePlace({ top, bottom, x })
    : { '--x': `${x}px`, top: `${Math.max(8, top - 48)}px` };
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
function save(send: boolean) {
  if (!target.value || !kind.value) return;
  emit('quote', { kind: kind.value, passage: target.value.text, comment: comment.value }, send);
  window.getSelection()?.removeAllRanges();
  reset();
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
      <button type="button" class="ms-sel-tool" @click="kind = 'challenge'">
        <Icon name="challenge" :size="14" />Challenge</button
      ><button type="button" class="ms-sel-tool" @click="kind = 'ask'">
        <Icon name="ask" :size="14" />Ask
      </button>
    </div>
    <QuoteEditor
      v-else
      v-model="comment"
      :icon="kind"
      :label="labels[kind]"
      :passage="target.text"
      :can-send="canSend"
      @cancel="reset"
      @save="save"
    />
  </div>
</template>
