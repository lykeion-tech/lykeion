<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, toRef, useId, watch } from 'vue';
import { useQueryClient } from '@tanstack/vue-query';
import { workspaceId } from '../../api/session';
import Icon from '../../ui/Icon.vue';
import CopyButton from '../coresearch/CopyButton.vue';
import {
  shareLinkQuery,
  sharedDate,
  useShareLink,
  useShareMutations,
  type ShareKind,
  type ShareLink,
} from './api';

const props = defineProps<{ kind: ShareKind; sourceId: string; title: string }>();
const client = useQueryClient();
const { put, remove } = useShareMutations();
const view = ref<'menu' | 'panel'>(),
  busy = ref(false),
  error = ref(''),
  copied = ref(false);
const trigger = ref<HTMLButtonElement>(),
  panel = ref<HTMLElement>();
const panelID = useId();
const link = useShareLink(
  toRef(props, 'kind'),
  toRef(props, 'sourceId'),
  computed(() => !!view.value),
);
const shared = computed(() => link.data.value ?? null);
const scope = computed(() => [workspaceId.value, props.kind, props.sourceId].join(':'));
let copiedTimer: ReturnType<typeof setTimeout> | undefined;

function place() {
  const anchor = trigger.value?.getBoundingClientRect?.();
  const box = panel.value?.getBoundingClientRect?.();
  if (!anchor || !box) return;
  const edge = 8;
  panel.value!.style.left = `${Math.max(edge, Math.min(anchor.right - box.width, window.innerWidth - edge - box.width))}px`;
  panel.value!.style.top = `${Math.max(edge, Math.min(anchor.bottom + 5, window.innerHeight - edge - box.height))}px`;
}
function outside(event: PointerEvent) {
  if (busy.value) return;
  if (
    !panel.value?.contains(event.target as Node) &&
    !trigger.value?.contains(event.target as Node)
  )
    close(false);
}
function unlisten() {
  document.removeEventListener('pointerdown', outside);
  if (typeof window !== 'undefined') {
    window.removeEventListener('resize', place);
    window.removeEventListener('scroll', place, true);
  }
}
function close(restore = true) {
  if (panel.value?.matches?.(':popover-open')) panel.value.hidePopover();
  view.value = undefined;
  unlisten();
  if (restore) trigger.value?.focus();
}
function focusables() {
  return Array.from(
    panel.value?.querySelectorAll?.<HTMLElement>(
      view.value === 'menu' ? '[role="menuitem"]' : 'button:not([disabled]), input',
    ) ?? [],
  );
}
async function show(next: 'menu' | 'panel', last = false) {
  const first = !view.value;
  view.value = next;
  await nextTick();
  if (view.value !== next) return;
  if (first) {
    panel.value?.showPopover?.();
    document.addEventListener('pointerdown', outside);
    if (typeof window !== 'undefined') {
      window.addEventListener('resize', place);
      window.addEventListener('scroll', place, true);
    }
  }
  place();
  const items = focusables();
  items[last ? items.length - 1 : 0]?.focus();
}
function toggle() {
  if (busy.value) return;
  error.value = '';
  return view.value ? close() : show('menu');
}
function keysForTrigger(event: KeyboardEvent) {
  if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
  event.preventDefault();
  error.value = '';
  void show('menu', event.key === 'ArrowUp');
}
function keysForPanel(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    event.preventDefault();
    event.stopPropagation();
    if (!busy.value) close();
    return;
  }
  const items = focusables();
  if (!items.length) return;
  const index = items.indexOf(document.activeElement as HTMLElement);
  let next = -1;
  if (event.key === 'Tab' && view.value === 'menu') close(false);
  else if (event.key === 'Tab')
    // The panel keeps focus until it is closed.
    next = (index + (event.shiftKey ? -1 : 1) + items.length) % items.length;
  else if (view.value === 'menu' && ['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key))
    next =
      event.key === 'Home'
        ? 0
        : event.key === 'End'
          ? items.length - 1
          : (index + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length;
  if (next < 0) return;
  event.preventDefault();
  items[next]?.focus();
}

// Runs one request while the menu is open for this source; a source switch
// in the meantime drops its outcome.
async function act(work: () => Promise<void>) {
  if (busy.value) return;
  const visit = scope.value;
  busy.value = true;
  error.value = '';
  try {
    await work();
  } catch (failure) {
    if (visit === scope.value) error.value = (failure as Error).message;
  } finally {
    if (visit === scope.value) busy.value = false;
  }
}
// The live share's link, sharing the source now when it is not shared yet.
// It reads the workspace once, so a switch mid-request can't redirect it.
async function current(): Promise<ShareLink> {
  const ws = workspaceId.value,
    { kind, sourceId } = props;
  const found = await client.fetchQuery(shareLinkQuery(ws, kind, sourceId));
  return found ?? put(ws, kind, sourceId);
}
function copyLink() {
  const visit = scope.value;
  return act(async () => {
    if (!navigator.clipboard) throw new Error('Copying is not available here.');
    // The URL only once the source is still the one clicked.
    const url = current().then(({ url }) => {
      if (visit !== scope.value) throw new Error('The chat changed.');
      return url;
    });
    // Safari allows a write only when it starts within the click, so the
    // clipboard waits on the request rather than the other way round.
    // The request's own failure is the one shown.
    if (typeof ClipboardItem !== 'undefined' && navigator.clipboard.write) {
      const written = navigator.clipboard.write([
        new ClipboardItem({
          'text/plain': url.then((text) => new Blob([text], { type: 'text/plain' })),
        }),
      ]);
      written.catch(() => {});
      await url;
      await written;
    } else await navigator.clipboard.writeText(await url);
    if (visit !== scope.value) return;
    close();
    copied.value = true;
    clearTimeout(copiedTimer);
    copiedTimer = setTimeout(() => (copied.value = false), 2000);
  });
}
function openPanel() {
  const visit = scope.value;
  return act(async () => {
    await current();
    if (visit === scope.value) await show('panel');
  });
}
function update() {
  const ws = workspaceId.value,
    { kind, sourceId } = props;
  return act(async () => void (await put(ws, kind, sourceId)));
}
function stop() {
  if (busy.value || !confirm('Stop sharing this chat? The link will stop working.')) return;
  const visit = scope.value,
    ws = workspaceId.value,
    { kind, sourceId } = props;
  return act(async () => {
    await remove(ws, kind, sourceId);
    if (visit === scope.value) close();
  });
}
watch(error, async () => {
  if (!view.value) return;
  await nextTick();
  place();
});
watch(
  scope,
  () => {
    close(false);
    busy.value = false;
    error.value = '';
    copied.value = false;
  },
  { flush: 'sync' },
);
onBeforeUnmount(() => {
  unlisten();
  clearTimeout(copiedTimer);
});
</script>

<template>
  <span class="share-menu">
    <span class="share-status" role="status">{{ copied ? 'Link copied' : '' }}</span>
    <button
      ref="trigger"
      type="button"
      class="icon-button"
      aria-label="Share"
      :aria-controls="view ? panelID : undefined"
      :aria-expanded="!!view"
      aria-haspopup="menu"
      :aria-busy="busy"
      @click.stop="toggle"
      @keydown="keysForTrigger"
    >
      <Icon name="share" />
    </button>
    <div
      v-if="view"
      :id="panelID"
      ref="panel"
      popover="manual"
      class="share-panel"
      :class="{ 'share-panel-wide': view === 'panel' }"
      :role="view === 'menu' ? 'menu' : 'dialog'"
      :aria-label="view === 'menu' ? `Share ${title}` : 'Share link'"
      :aria-modal="view === 'panel' ? 'true' : undefined"
      @keydown="keysForPanel"
    >
      <template v-if="view === 'menu'">
        <button type="button" role="menuitem" :aria-disabled="busy" @click="copyLink">
          <Icon name="link" :size="14" />Copy link
        </button>
        <button
          type="button"
          role="menuitem"
          aria-haspopup="dialog"
          :aria-disabled="busy"
          @click="openPanel"
        >
          <Icon name="share" :size="14" />Share link…
        </button>
      </template>
      <template v-else-if="shared">
        <p class="share-note">
          Anyone signed in to Lykeion with this link can read this chat as of
          {{ sharedDate(shared.taken_at) }}. Files and attachments are not included.
        </p>
        <div class="share-url">
          <input aria-label="Share link" readonly :value="shared.url" />
          <CopyButton :text="shared.url" label="Copy share link" />
        </div>
        <div class="share-actions">
          <button type="button" class="button compact" :aria-disabled="busy" @click="update">
            Update to now
          </button>
          <button
            type="button"
            class="button compact share-stop"
            :aria-disabled="busy"
            @click="stop"
          >
            Stop sharing
          </button>
        </div>
      </template>
      <p v-else-if="link.isFetching.value" role="status">Loading the share…</p>
      <p v-if="error" class="share-error" role="alert">{{ error }}</p>
    </div>
  </span>
</template>

<style scoped>
.share-menu {
  display: inline-flex;
  align-items: center;
  flex: none;
}
.share-status {
  color: var(--muted);
  font-size: 12px;
  white-space: nowrap;
}
.share-status:not(:empty) {
  margin-right: 6px;
}
.share-panel {
  position: fixed;
  inset: auto;
  margin: 0;
  box-sizing: border-box;
  width: min(182px, calc(100vw - 16px));
  max-height: calc(100vh - 16px);
  overflow: auto;
  padding: 4px;
  color: var(--text);
  background: var(--fill-menu);
  border: 1px solid var(--border);
  border-radius: 9px;
  box-shadow: 0 6px 20px #0002;
  font-size: 13px;
}
.share-panel-wide {
  width: min(320px, calc(100vw - 16px));
  padding: 10px;
}
.share-panel > button {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 30px;
  width: 100%;
  padding: 4px 8px;
  border: 0;
  border-radius: 5px;
  background: transparent;
  color: inherit;
  text-align: left;
}
.share-panel > button:hover:not([aria-disabled='true']),
.share-panel > button:focus-visible {
  background-color: var(--hover);
}
.share-panel button[aria-disabled='true'] {
  opacity: 0.6;
}
.share-note {
  margin: 0 0 8px;
  line-height: 1.45;
}
.share-url {
  display: flex;
  align-items: center;
  gap: 6px;
}
.share-url input {
  box-sizing: border-box;
  flex: 1;
  min-width: 0;
  padding: 6px 8px;
  border: 1px solid var(--border);
  border-radius: 5px;
  background: var(--surface);
  color: var(--text);
  font: inherit;
}
.share-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 10px;
}
.share-stop,
.share-error {
  color: var(--danger-text);
}
.share-error {
  margin: 6px 8px;
  line-height: 1.4;
  overflow-wrap: anywhere;
}
</style>
