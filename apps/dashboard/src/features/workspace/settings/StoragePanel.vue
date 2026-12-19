<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue';
import { useStorage } from '../../../api/queries';
import type { StorageFilesystem, StorageItem, StorageMachine } from '../../../api/types';
import { deletionNote, layoutTreemap, type Tile } from './storage-treemap';
const storage = useStorage();
const desktop = typeof window !== 'undefined' && Boolean(window.lykeionDesktop);
const labels = { workspaces: 'Workspaces', environments: 'Environments', state: 'Daemon state' };
function bytes(value: number) {
  if (value === 0) return '0 B';
  const index = Math.min(4, Math.floor(Math.log(value) / Math.log(1024)));
  return `${(value / 1024 ** index).toLocaleString(undefined, { maximumFractionDigits: 1 })} ${['B', 'KiB', 'MiB', 'GiB', 'TiB'][index]}`;
}
const total = (machine: StorageMachine) =>
  machine.snapshot?.categories.reduce((sum, item) => sum + item.bytes, 0) ?? 0;
const complete = (machine: StorageMachine) =>
  machine.snapshot?.categories.every((item) => item.complete);
const measured = (machine: StorageMachine) =>
  machine.snapshot?.categories.some((item) => item.complete || item.bytes > 0);

const kinds: Record<StorageItem['kind'], string> = {
  study: 'study',
  attempt: 'interrupted run',
  cache: 'cache',
  builds: 'builds',
  chats: 'chats',
  environment: 'environment',
  state: 'daemon state',
  other: 'other',
};
const label = (item: StorageItem) => item.label || item.path.split('/').pop() || item.key;
const groupBytes = (group: StorageItem[]) => group.reduce((sum, item) => sum + item.bytes, 0);
// Too small to hold its name and size; the aria-label and the list still carry them.
const tiny = (tile: Tile) => tile.w < 0.05 || tile.h < 0.18;
const tileName = (tile: Tile) =>
  tile.item
    ? `${label(tile.item)}, ${bytes(tile.item.bytes)}`
    : `${tile.group!.length} smaller items · ${bytes(groupBytes(tile.group!))}`;

// Per machine: the zoomed-in group of smaller items, and the selected item.
const zoomed = reactive<Record<string, StorageItem[] | undefined>>({});
const selectedKey = reactive<Record<string, string | undefined>>({});
const tiles = (machine: StorageMachine) => {
  const zoom = zoomed[machine.daemon_id];
  return zoom ? layoutTreemap(zoom, 0) : layoutTreemap(machine.snapshot?.items ?? []);
};
const ranked = (machine: StorageMachine) =>
  [...(machine.snapshot?.items ?? [])]
    .filter((item) => item.bytes > 0)
    .sort((a, b) => b.bytes - a.bytes);
const selected = (machine: StorageMachine): StorageItem | undefined => {
  const key = selectedKey[machine.daemon_id];
  return (
    ranked(machine).find((item) => item.key === key) ??
    tiles(machine).find((tile) => tile.item)?.item ??
    undefined
  );
};
function choose(machine: StorageMachine, tile: Tile) {
  if (tile.group) {
    zoomed[machine.daemon_id] = tile.group;
    selectedKey[machine.daemon_id] = tile.group[0]?.key;
  } else if (tile.item) selectedKey[machine.daemon_id] = tile.item.key;
}
function back(machine: StorageMachine) {
  zoomed[machine.daemon_id] = undefined;
  selectedKey[machine.daemon_id] = undefined;
}
// Arrow keys move between tiles, which are in size order.
function moveFocus(event: KeyboardEvent) {
  const step = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[event.key];
  if (!step) return;
  const buttons = [
    ...(event.currentTarget as HTMLElement).querySelectorAll<HTMLButtonElement>('button'),
  ];
  const index = buttons.indexOf(document.activeElement as HTMLButtonElement);
  buttons[Math.max(0, Math.min(buttons.length - 1, index + step))]?.focus();
  event.preventDefault();
}

const lowDisks = (machine: StorageMachine) =>
  (machine.snapshot?.filesystems ?? []).filter((filesystem) => filesystem.low_space);
const diskName = (filesystem: StorageFilesystem) => filesystem.paths[0] ?? filesystem.id;
const percentFree = (filesystem: StorageFilesystem) =>
  filesystem.total_bytes
    ? Math.round((filesystem.available_bytes / filesystem.total_bytes) * 100)
    : 0;
const lowSpaceText = (filesystem: StorageFilesystem) =>
  `Only ${bytes(filesystem.available_bytes)}${filesystem.total_bytes ? ` (${percentFree(filesystem)}%)` : ''} free on ${diskName(filesystem)}. Agent runs may fail when the disk is full.`;
const lykeionOn = (machine: StorageMachine, filesystem: StorageFilesystem) =>
  (machine.snapshot?.items ?? [])
    .filter((item) => item.filesystem_id === filesystem.id)
    .reduce((sum, item) => sum + item.bytes, 0);
const share = (part: number, filesystem: StorageFilesystem) =>
  `${Math.max(0, Math.min(100, (part / (filesystem.total_bytes || 1)) * 100))}%`;

// Revealing a folder works only for this computer's own daemon.
const localDaemon = ref<string | null>(null);
onMounted(async () => {
  localDaemon.value =
    (await window.lykeionDesktop?.daemon?.getSnapshot().catch(() => null))?.daemonID ?? null;
});
const canReveal = (machine: StorageMachine) =>
  Boolean(window.lykeionDesktop?.revealPath) && localDaemon.value === machine.daemon_id;
const revealLabel =
  desktop && window.lykeionDesktop?.platform === 'win32' ? 'Show in Explorer' : 'Reveal in Finder';
const revealFailed = ref('');
async function reveal(item: StorageItem) {
  revealFailed.value = (await window.lykeionDesktop?.revealPath?.(item.path)) ? '' : item.key;
}
const copied = ref('');
async function copyPath(item: StorageItem) {
  await navigator.clipboard?.writeText(item.path);
  copied.value = item.key;
  setTimeout(() => {
    if (copied.value === item.key) copied.value = '';
  }, 1500);
}
</script>
<template>
  <div class="storage-panel" data-testid="storage-panel">
    <p v-if="storage.isPending.value" role="status">Loading storage…</p>
    <div v-else-if="storage.isError.value" role="alert" class="error">
      Could not load storage. {{ storage.error.value?.message }}
      <button class="button compact" @click="storage.refetch()">Retry</button>
    </div>
    <p v-else-if="!storage.data.value?.machines.length" class="description">
      No machines registered to you in this workspace.
    </p>
    <template v-else>
      <article
        v-for="machine in storage.data.value?.machines"
        :key="machine.daemon_id"
        class="machine"
        data-testid="storage-machine"
      >
        <header>
          <h3>{{ machine.name }}</h3>
          <span class="status" :class="{ online: machine.online }">{{
            machine.online ? 'Online' : 'Offline'
          }}</span>
        </header>
        <p
          v-for="filesystem in lowDisks(machine)"
          :key="filesystem.id"
          class="low-space"
          role="alert"
        >
          {{ lowSpaceText(filesystem) }}
        </p>
        <p v-if="!machine.snapshot" class="unavailable">
          {{
            desktop
              ? 'This machine has not reported storage yet.'
              : 'The web app can’t check this machine’s storage directly. Open the Lykeion desktop app on this machine to check local storage.'
          }}
        </p>
        <template v-else-if="machine.snapshot.items">
          <div v-for="filesystem in machine.snapshot.filesystems" :key="filesystem.id" class="disk">
            <div class="disk-heading">
              <span>{{ diskName(filesystem) }}</span>
              <span :class="{ warn: filesystem.low_space }">{{
                filesystem.total_bytes
                  ? `${bytes(filesystem.available_bytes)} free of ${bytes(filesystem.total_bytes)}`
                  : `${bytes(filesystem.available_bytes)} available`
              }}</span>
            </div>
            <div
              v-if="filesystem.total_bytes"
              class="disk-bar"
              role="img"
              :aria-label="`Lykeion ${bytes(lykeionOn(machine, filesystem))}, ${bytes(filesystem.available_bytes)} free of ${bytes(filesystem.total_bytes)}`"
            >
              <span
                class="lykeion"
                :style="{ width: share(lykeionOn(machine, filesystem), filesystem) }"
              ></span>
              <span
                class="other"
                :style="{
                  width: share(
                    filesystem.total_bytes -
                      filesystem.available_bytes -
                      lykeionOn(machine, filesystem),
                    filesystem,
                  ),
                }"
              ></span>
              <span
                class="free"
                :class="{ warn: filesystem.low_space }"
                :style="{ width: share(filesystem.available_bytes, filesystem) }"
              ></span>
            </div>
          </div>
          <p v-if="!tiles(machine).length" class="description">
            Lykeion's folders on this machine are empty.
          </p>
          <template v-else>
            <div class="treemap-caption">
              <span class="description">{{
                zoomed[machine.daemon_id]
                  ? `The ${zoomed[machine.daemon_id]!.length} smaller items`
                  : 'Lykeion’s files, each box sized by the space it uses'
              }}</span>
              <button
                v-if="zoomed[machine.daemon_id]"
                class="button compact"
                @click="back(machine)"
              >
                ← Back
              </button>
            </div>
            <div
              class="treemap"
              role="group"
              aria-label="Lykeion’s storage items"
              @keydown="moveFocus"
            >
              <button
                v-for="tile in tiles(machine)"
                :key="tile.item?.key ?? 'group'"
                class="tile"
                :class="[
                  tile.item?.kind ?? 'group',
                  {
                    tiny: tiny(tile),
                    selected: tile.item && selected(machine)?.key === tile.item.key,
                  },
                ]"
                :style="{
                  left: `${tile.x * 100}%`,
                  top: `${tile.y * 100}%`,
                  width: `${tile.w * 100}%`,
                  height: `${tile.h * 100}%`,
                }"
                :aria-label="tileName(tile)"
                :aria-pressed="tile.item ? selected(machine)?.key === tile.item.key : undefined"
                @click="choose(machine, tile)"
              >
                <template v-if="!tiny(tile)">
                  <span class="tile-name">{{
                    tile.item ? label(tile.item) : `${tile.group!.length} smaller items`
                  }}</span>
                  <strong>{{
                    bytes(tile.item ? tile.item.bytes : groupBytes(tile.group!))
                  }}</strong>
                </template>
              </button>
            </div>
            <ol class="ranked">
              <li v-for="item in ranked(machine)" :key="item.key">
                <button
                  :aria-pressed="selected(machine)?.key === item.key"
                  @click="selectedKey[machine.daemon_id] = item.key"
                >
                  <span>{{ label(item) }}</span
                  ><span>{{ bytes(item.bytes) }}</span>
                </button>
              </li>
            </ol>
            <section v-if="selected(machine)" class="detail" aria-live="polite">
              <div class="detail-heading">
                <h4>
                  {{ label(selected(machine)!)
                  }}<span class="kind">{{ kinds[selected(machine)!.kind] }}</span>
                </h4>
                <span
                  >{{ bytes(selected(machine)!.bytes)
                  }}<template v-if="!selected(machine)!.complete"> · partial</template></span
                >
              </div>
              <code>{{ selected(machine)!.path }}</code>
              <p v-if="selected(machine)!.in_use" class="in-use">In use by a running agent</p>
              <p v-if="deletionNote(selected(machine)!.kind)" class="description">
                {{ deletionNote(selected(machine)!.kind) }}
              </p>
              <div class="detail-actions">
                <button
                  v-if="canReveal(machine)"
                  class="button compact"
                  @click="reveal(selected(machine)!)"
                >
                  {{ revealLabel }}
                </button>
                <button class="button compact" @click="copyPath(selected(machine)!)">
                  {{ copied === selected(machine)!.key ? 'Copied' : 'Copy path' }}
                </button>
                <span v-if="revealFailed === selected(machine)!.key" class="description">
                  This folder is no longer there.
                </span>
              </div>
            </section>
          </template>
        </template>
        <template v-else>
          <div
            v-if="complete(machine)"
            class="usage-bar"
            role="img"
            :aria-label="`Measured Lykeion files: ${bytes(total(machine))}`"
          >
            <span
              v-for="category in machine.snapshot.categories"
              :key="category.key"
              :class="category.key"
              :style="{ width: `${total(machine) ? (category.bytes / total(machine)) * 100 : 0}%` }"
              :title="`${labels[category.key]}: ${bytes(category.bytes)}`"
            ></span>
          </div>
          <dl class="categories">
            <div
              v-for="category in machine.snapshot.categories"
              :key="category.key"
              class="category"
            >
              <dt>
                <i :class="category.key"></i>{{ labels[category.key]
                }}<code>{{ category.path }}</code>
              </dt>
              <dd>
                {{
                  category.complete
                    ? bytes(category.bytes)
                    : category.bytes > 0
                      ? `${bytes(category.bytes)} recorded · partial`
                      : 'Unavailable'
                }}<small v-if="!category.complete">{{
                  category.error || 'Measurement incomplete'
                }}</small>
              </dd>
            </div>
            <div class="total">
              <dt>{{ complete(machine) ? 'Total measured' : 'Partial subtotal' }}</dt>
              <dd>{{ measured(machine) ? bytes(total(machine)) : 'Unavailable' }}</dd>
            </div>
          </dl>
          <div class="filesystems">
            <h4>Available space by filesystem</h4>
            <p v-if="!machine.snapshot.filesystems.length" class="description">
              Available space is unavailable.
            </p>
            <div
              v-for="filesystem in machine.snapshot.filesystems"
              :key="filesystem.id"
              class="filesystem"
            >
              <span
                ><code v-for="path in filesystem.paths" :key="path">{{ path }}</code></span
              ><strong>{{ bytes(filesystem.available_bytes) }} available</strong>
            </div>
          </div>
        </template>
      </article>
    </template>
  </div>
</template>
<style scoped>
.storage-panel {
  font-size: 13px;
}
.description {
  color: var(--muted);
  line-height: 20px;
  margin: 0 0 12px;
}
.machine {
  background: var(--input);
  border: 1px solid var(--border);
  border-radius: 12px;
  padding: 20px;
  margin-top: 20px;
}
.machine header {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 8px;
}
h3 {
  font-size: 14px;
  font-weight: 600;
  margin: 0;
}
.status {
  font-size: 13px;
  color: var(--muted);
  border: 1px solid var(--border);
  border-radius: 12px;
  padding: 2px 8px;
}
.status.online {
  color: var(--primary-text);
}
.usage-bar {
  height: 12px;
  display: flex;
  overflow: hidden;
  border-radius: 6px;
  background: var(--border);
  margin-top: 20px;
}
.workspaces {
  background: var(--primary);
}
.environments {
  background: var(--muted);
}
.state {
  background: var(--selected);
}
.categories {
  margin: 16px 0 0;
}
.category,
.total {
  display: flex;
  justify-content: space-between;
  gap: 20px;
  padding: 14px 0;
  border-top: 1px solid var(--border);
}
dt {
  min-width: 0;
}
dd {
  margin: 0;
  text-align: right;
  flex-shrink: 0;
}
i {
  display: inline-block;
  width: 8px;
  height: 8px;
  border-radius: 2px;
  margin-right: 8px;
}
code {
  display: block;
  color: var(--muted);
  font-size: 11px;
  overflow-wrap: anywhere;
  margin-top: 5px;
}
small {
  display: block;
  color: var(--muted);
  margin-top: 5px;
  max-width: 250px;
}
.total {
  font-weight: 600;
}
h4 {
  font-weight: 500;
  margin: 8px 0 12px;
}
.filesystem {
  display: flex;
  justify-content: space-between;
  gap: 20px;
  margin-top: 10px;
}
.filesystem strong {
  font-size: 13px;
  font-weight: 500;
  white-space: nowrap;
}
.filesystem code {
  margin: 0 0 4px;
}
.unavailable {
  color: var(--muted);
  padding: 12px 0;
}
.error {
  color: var(--error-text);
  display: flex;
  align-items: center;
  gap: 12px;
}
.low-space {
  background: color-mix(in srgb, var(--storage-warn) 16%, transparent);
  border: 1px solid color-mix(in srgb, var(--storage-warn) 45%, transparent);
  border-radius: 8px;
  padding: 8px 12px;
  margin: 12px 0;
  line-height: 20px;
}
.storage-panel {
  --storage-warn: #d9a441;
}
.disk {
  margin-top: 16px;
}
.disk-heading,
.treemap-caption,
.detail-heading {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
}
.warn {
  color: var(--storage-warn);
}
.disk-bar {
  height: 12px;
  display: flex;
  overflow: hidden;
  border-radius: 6px;
  background: var(--border);
  margin-top: 8px;
}
.disk-bar .lykeion {
  background: var(--primary);
}
.disk-bar .other {
  background: var(--muted);
}
.disk-bar .free.warn {
  background: color-mix(in srgb, var(--storage-warn) 45%, transparent);
}
.treemap-caption {
  margin-top: 20px;
}
.treemap-caption .description {
  margin: 0;
}
.treemap {
  position: relative;
  height: 220px;
  margin-top: 10px;
}
.tile {
  position: absolute;
  box-sizing: border-box;
  border: 2px solid var(--input);
  border-radius: 6px;
  padding: 6px 8px;
  overflow: hidden;
  text-align: left;
  color: #fff;
  font: inherit;
  font-size: 12px;
  display: flex;
  flex-direction: column;
  gap: 2px;
  cursor: pointer;
  background: #5a5a62;
}
.tile.tiny {
  padding: 0;
}
.tile:hover {
  filter: brightness(1.1);
}
.tile:focus-visible,
.tile.selected {
  border-color: var(--text);
}
.tile.study {
  background: #2f6fd1;
}
.tile.cache {
  background: #3a7d5c;
}
.tile.environment {
  background: #6a4fb0;
}
.tile.builds,
.tile.chats {
  background: #2c7a85;
}
.tile-name {
  overflow: hidden;
  text-overflow: ellipsis;
}
.ranked {
  display: none;
  list-style: none;
  padding: 0;
  margin: 12px 0 0;
}
.ranked button {
  width: 100%;
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 0;
  border: 0;
  border-top: 1px solid var(--border);
  background: none;
  color: inherit;
  font: inherit;
  text-align: left;
}
.ranked button[aria-pressed='true'] {
  font-weight: 600;
}
.detail {
  margin-top: 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 12px;
}
.detail h4 {
  margin: 0;
}
.kind {
  font-size: 11px;
  font-weight: 400;
  color: var(--muted);
  border: 1px solid var(--border);
  border-radius: 4px;
  padding: 0 4px;
  margin-left: 8px;
}
.detail .description,
.in-use {
  margin: 8px 0 0;
}
.in-use {
  color: var(--storage-warn);
}
.detail-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 10px;
}
@media (width < 48rem) {
  .treemap {
    display: none;
  }
  .ranked {
    display: block;
  }
  .machine {
    padding: 16px;
  }
  .category,
  .filesystem {
    flex-wrap: wrap;
    gap: 8px;
  }
  dd {
    text-align: left;
  }
}
</style>
