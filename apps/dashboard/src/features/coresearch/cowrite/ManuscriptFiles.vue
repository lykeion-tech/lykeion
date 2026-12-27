<script setup lang="ts">
import { computed, ref } from 'vue';
import type { FileRow } from '../types';
import CoresearchModal from '../CoresearchModal.vue';
import InlineRename from './InlineRename.vue';
import FileMenu from './FileMenu.vue';
import Icon from '../../../ui/Icon.vue';
import { isFolderMark } from './lib/manuscript';
const props = defineProps<{
  files: FileRow[];
  activePath?: string;
  // Set while a new file or folder at the top level is being named.
  namingNew?: 'New file' | 'New folder';
  remove?: (path: string) => Promise<void>;
}>();
const emit = defineEmits<{
  open: [string];
  newFile: [string];
  newFolder: [string];
  upload: [string];
  namingNewDone: [];
  rename: [string, string];
}>();
const naming = ref<string | null>(null),
  removing = ref<string | null>(null),
  removingFolder = ref(false),
  busy = ref(false),
  error = ref(''),
  closed = ref(new Set<string>());
function toggleFolder(folder: string) {
  const next = new Set(closed.value);
  if (!next.delete(folder)) next.add(folder);
  closed.value = next;
}
const folderOf = (path: string) => (path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '');
const nameOf = (path: string) => path.split('/').at(-1);
const within = (path: string, folder: string) => path.startsWith(`${folder}/`);
const shown = computed(() => props.files.filter((f) => !isFolderMark(f.path)));
// Every folder a path goes through, each parent right before what it holds.
const folders = computed(() => {
  const all = new Set<string>();
  for (const f of props.files)
    for (let at = folderOf(f.path); at; at = folderOf(at)) all.add(at);
  const key = (path: string) => path.replaceAll('/', '\0');
  return [...all].sort((a, b) => (key(a) < key(b) ? -1 : 1));
});
const groups = computed(() =>
  ['', ...folders.value.filter((f) => ![...closed.value].some((shut) => within(f, shut)))].map(
    (folder) => ({
      folder,
      depth: folder ? folder.split('/').length : 0,
      open: !closed.value.has(folder),
      empty:
        !shown.value.some((f) => within(f.path, folder)) &&
        !folders.value.some((f) => within(f, folder)),
      files: shown.value
        .filter((f) => folderOf(f.path) === folder)
        .sort(
          (a, b) =>
            Number(b.path === 'main.tex') - Number(a.path === 'main.tex') ||
            a.path.localeCompare(b.path),
        ),
    }),
  ),
);
const adding = ref<{ kind: 'New file' | 'New folder'; folder: string }>();
const fresh = computed(() =>
  props.namingNew ? { kind: props.namingNew, folder: '' } : adding.value,
);
function reveal(folder: string) {
  closed.value = new Set(
    [...closed.value].filter((shut) => shut !== folder && !within(folder, shut)),
  );
}
function doneNaming() {
  adding.value = undefined;
  emit('namingNewDone');
}
function create(name: string) {
  const { kind, folder } = fresh.value!;
  doneNaming();
  if (kind === 'New file') return emit('newFile', folder ? `${folder}/${name}` : name);
  const path = [...folder.split('/'), ...name.split('/')]
    .map((part) => part.trim())
    .filter(Boolean)
    .join('/');
  if (!path) return;
  reveal(path);
  if (!folders.value.includes(path)) emit('newFolder', path);
}
function askRemove(path: string, folder = false) {
  removingFolder.value = folder;
  removing.value = path;
}
function folderAction(item: string, folder: string) {
  if (item === 'Delete') askRemove(folder, true);
  else {
    reveal(folder);
    if (item === 'Upload') emit('upload', folder);
    else adding.value = { kind: item as 'New file' | 'New folder', folder };
  }
}
async function confirmRemove() {
  if (busy.value || !removing.value) return;
  busy.value = true;
  error.value = '';
  try {
    // An empty folder is only its hidden files; one somebody has just filled keeps the rest.
    const paths = removingFolder.value
      ? props.files
          .map((f) => f.path)
          .filter((path) => isFolderMark(path) && folderOf(path) === removing.value)
      : [removing.value];
    for (const path of paths) await props.remove?.(path);
    removing.value = null;
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e);
  } finally {
    busy.value = false;
  }
}
</script>
<template>
  <div class="ms-files">
    <template v-for="group in groups" :key="group.folder"
      ><div
        :class="group.folder ? 'tsb-files-group' : undefined"
        :style="{ '--ms-depth': group.depth }"
      >
        <div v-if="group.folder" class="tsb-file ms-folder-row">
          <button
            type="button"
            class="ms-folder type-label"
            :class="{
              'is-active': !group.open && !!activePath && within(activePath, group.folder),
            }"
            :aria-expanded="group.open"
            :title="group.folder"
            @click="toggleFolder(group.folder)"
          >
            <Icon :name="group.open ? 'down' : 'right'" :size="14" aria-hidden="true" />
            <span>{{ nameOf(group.folder) }}</span>
          </button>
          <div class="tsb-file-actions">
            <FileMenu
              :label="`More — ${group.folder}`"
              :items="['New file', 'New folder', 'Upload', ...(group.empty ? ['Delete'] : [])]"
              @select="folderAction($event, group.folder)"
            />
          </div>
        </div>
        <div
          v-if="fresh?.folder === group.folder"
          class="tsb-file"
          :class="{ 'ms-folder-file': group.folder }"
        >
          <InlineRename
            :key="fresh.kind"
            title=""
            :label="fresh.kind"
            @commit="create"
            @cancel="doneNaming"
          />
        </div>
        <div
          v-for="file in group.open ? group.files : []"
          :key="file.id"
          data-testid="manuscript-file"
          class="tsb-file"
          :class="{ 'is-active': file.path === activePath, 'ms-folder-file': group.folder }"
        >
          <InlineRename
            v-if="naming === file.path"
            :title="file.path"
            :label="`Rename ${file.path}`"
            @commit="
              naming = null;
              $event !== file.path && emit('rename', file.path, $event);
            "
            @cancel="naming = null"
          /><template v-else
            ><button
              type="button"
              class="tsb-file-open"
              :aria-current="file.path === activePath ? 'true' : undefined"
              :title="file.path"
              @click="emit('open', file.path)"
            >
              <span class="tsb-file-glyph" aria-hidden="true"
                ><svg
                  width="22"
                  height="22"
                  viewBox="0 0 24 24"
                  fill="none"
                  stroke="currentColor"
                  stroke-width="1.75"
                  stroke-linecap="round"
                  stroke-linejoin="round"
                >
                  <template v-if="/\.(png|jpg|jpeg|gif|svg|webp)$/i.test(file.path)">
                    <rect x="3.5" y="4.5" width="17" height="15" rx="2" />
                    <circle cx="9" cy="10" r="1.5" />
                    <path d="M4 17l4.5-4 3 2.5 3-3L20 17" />
                  </template>
                  <template v-else-if="/\.(csv|tsv|parquet)$/i.test(file.path)">
                    <rect x="3.5" y="4.5" width="17" height="15" rx="2" />
                    <path d="M3.5 9.5h17M9 4.5v15" />
                  </template>
                  <template v-else-if="/\.ipynb$/i.test(file.path)">
                    <rect x="5" y="3.5" width="14" height="17" rx="2" />
                    <path d="M8 3.5v17M11 8h5M11 12h5" />
                  </template>
                  <path
                    v-else-if="/\.(py|ts|tsx|js|r|json|sh)$/i.test(file.path)"
                    d="M9 8l-4 4 4 4M15 8l4 4-4 4"
                  />
                  <path
                    v-else
                    :d="
                      'M13 3H6.5A1.5 1.5 0 0 0 5 4.5v15A1.5 1.5 0 0 0 6.5 21h11a1.5 1.5 0 0 0 1.5-1.5V9m-6-6 6 6m-6-6v6h6' +
                      (/\.(md|pdf|txt)$/i.test(file.path) ? 'M8.5 13h7M8.5 16.5h5' : '')
                    "
                  /></svg></span
              ><span class="tsb-file-name">{{ nameOf(file.path) }}</span>
            </button>
            <div v-if="file.path !== 'main.tex'" class="tsb-file-actions">
              <FileMenu
                :label="`More — ${file.path}`"
                @select="$event === 'Rename' ? (naming = file.path) : askRemove(file.path)"
              /></div
          ></template>
        </div></div></template
    ><CoresearchModal v-if="removing !== null" :label="removingFolder ? 'Remove folder' : 'Remove file'" @close="removing = null"
      ><div
        class="w-full max-w-[460px] overflow-hidden rounded-xl border border-line bg-surface shadow-2xl"
      >
        <div class="flex items-center justify-between px-5 pb-3 pt-4">
          <h2 class="type-heading text-fg">{{ removingFolder ? 'Remove folder?' : 'Remove file?' }}</h2>
          <button
            type="button"
            aria-label="Close"
            class="grid h-7 w-7 place-items-center rounded-md text-fg-subtle hover:bg-surface-2 hover:text-fg"
            @click="removing = null"
          >
            ×
          </button>
        </div>
        <div class="space-y-3 px-5 pb-1">
          <p v-if="removingFolder" class="type-small text-fg-subtle">
            Remove the empty folder <strong>{{ removing }}</strong>?
          </p>
          <p v-else class="type-small text-fg-subtle">
            Remove <strong>{{ removing }}</strong> from this paper? Any version saved before now
            still holds it; nothing else does.
          </p>
          <p v-if="error" role="alert" class="type-small text-danger">{{ error }}</p>
        </div>
        <div class="mt-4 flex items-center justify-end gap-2 border-t border-line px-5 py-3">
          <button
            type="button"
            class="inline-flex h-8 items-center gap-1.5 rounded-lg px-3 type-label text-fg-muted transition-colors hover:bg-surface-2 hover:text-fg"
            @click="removing = null"
          >
            Cancel</button
          ><button
            type="button"
            autofocus
            :disabled="busy"
            class="inline-flex h-8 items-center gap-1.5 rounded-lg bg-accent px-3 type-label text-white transition-opacity hover:opacity-90 bg-danger disabled:opacity-50"
            @click="confirmRemove"
          >
            Remove
          </button>
        </div>
      </div></CoresearchModal
    >
  </div>
</template>
