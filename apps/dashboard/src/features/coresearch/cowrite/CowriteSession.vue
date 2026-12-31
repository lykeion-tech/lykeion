<script setup lang="ts">
import { computed, ref, watch, nextTick } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { useQueries, useQueryClient } from '@tanstack/vue-query';
import { api, ApiError, uploadForm } from '../../../api/client';
import { useMe, useMembers, useRuntimes } from '../../../api/queries';
import { workspaceId } from '../../../api/session';
import { guardResourceDrafts } from '../../../state/resource-draft';
import { useWorkspaceTabs } from '../../../state/workspace-tabs';
import {
  useCoresearchChats,
  useCoresearchFiles,
  useCoresearchMembers,
  useCoresearchMessages,
  isActiveTurn,
  projectPath,
  chatPath,
  filePath,
} from '../api';
import {
  useAristotle,
  acceptanceRequest,
  wireCapabilities,
  type AcceptanceRequest,
  type ComposerAttachment,
  type Conversation,
  holdComposerContinuation,
  takeComposerContinuation,
} from '../aristotle';
import type { ProjectRow, FileRow, ChatRow } from '../types';
import ChatTranscript from '../ChatTranscript.vue';
import ChatComposer from '../ChatComposer.vue';
import AristotleComposer from '../AristotleComposer.vue';
import CowriteRightPane from './CowriteRightPane.vue';
import FilesPane from '../FilesPane.vue';
import MembersDialog from '../MembersDialog.vue';
import UploadRows from '../UploadRows.vue';
import { useUploads } from '../uploads';
import CowriteSidebar from './CowriteSidebar.vue';
import ManuscriptFiles from './ManuscriptFiles.vue';
import Outline from './Outline.vue';
import Editor from './Editor.vue';
import HomeChatDrawer from './HomeChatDrawer.vue';
import SelectionToolbar, { type SelectionTarget } from './SelectionToolbar.vue';
import RunStatus from '../../runs/RunStatus.vue';
import MergeChangesRow, { type Proposal } from './MergeChangesRow.vue';
import TurnRail from '../TurnRail.vue';
import RailRow from '../RailRow.vue';
import {
  folderMark,
  outlineOf,
  compileManuscriptNotes,
  type PaperNote,
  bibKeysOf,
  labelsOf,
  parseTexLog,
} from './lib/manuscript';
import { shouldAutoBuild } from './lib/auto-build';
import { docPath, useBuilds, useVersions } from './api';
import { keys } from '../api';
import type { Doc, Comment, Change, Version } from './types';
import { commentLine, indexLines, type LineIndex } from './lib/comment-anchor';
const props = defineProps<{ project: ProjectRow; chatId?: string }>();
const route = useRoute(),
  router = useRouter(),
  client = useQueryClient(),
  tabs = useWorkspaceTabs();
const me = useMe(),
  members = useMembers(),
  runtimes = useRuntimes(),
  aristotle = useAristotle();
const chats = useCoresearchChats(() => props.project.id),
  files = useCoresearchFiles(() => props.project.id),
  projectMembers = useCoresearchMembers(() => props.project.id);
const chat = computed(
  () =>
    chats.data.value?.find((c) => c.id === props.chatId) ??
    (!props.chatId ? chats.data.value?.[0] : undefined),
);
const messages = useCoresearchMessages(
  () => props.project.id,
  () => chat.value?.id ?? '',
);
const owner = computed(() => !!me.data.value && chat.value?.owner_id === me.data.value.id);
const conversation = computed(() =>
  aristotle.conversations.data.value?.find((c) => !c.shared && c.chat_id === chat.value?.id),
);
const managedConversation = computed(() =>
  aristotle.conversations.data.value?.find(
    (item): item is Conversation => !item.shared && item.project_id === props.project.id,
  ),
);
const chatTitles = computed(() =>
  Object.fromEntries(
    (aristotle.conversations.data.value ?? [])
      .filter((c) => c.project_id === props.project.id)
      .map((c) => [c.chat_id, c.title]),
  ),
);
const chatTimes = computed(() => {
  const last = messages.data.value?.at(-1)?.created_at;
  return chat.value && last ? { [chat.value.id]: last } : {};
});
const model = computed(() =>
  conversation.value && !conversation.value.shared ? (conversation.value.snapshot_model ?? '') : '',
);
// The label the owner's CLI reported for the session's model; the bare value
// only once no runtime of theirs lists it any more.
const sessionModels = computed(() => {
  if (!model.value) return [];
  const listed = (runtimes.data.value ?? [])
    .filter((r) => r.owner_id === chat.value?.owner_id && r.harness === chat.value?.cli)
    .flatMap((r) => r.models ?? [])
    .find((m) => m.value === model.value);
  return [listed ?? { value: model.value, label: model.value }];
});
const activeRun = computed(
  () =>
    messages.data.value?.find((m) => m.kind === 'turn' && isActiveTurn(m.status))?.agent_run_id ??
    undefined,
);
const fileID = ref(''),
  heldFile = ref<FileRow>(),
  text = ref(''),
  line = ref<number>(),
  selection = ref<SelectionTarget>(),
  error = ref(''),
  syncError = ref(''),
  tab = ref<'files' | 'chats'>('files'),
  namingNew = ref<'New file' | 'New folder'>(),
  membersOpen = ref(false),
  compiling = ref(false),
  refusedAfter = ref<number | null>(null),
  drawerOpen = ref(true);
const editor = ref<InstanceType<typeof Editor>>(),
  drawer = ref<InstanceType<typeof HomeChatDrawer>>(),
  toolbar = ref<InstanceType<typeof SelectionToolbar>>(),
  composer = ref<InstanceType<typeof AristotleComposer>>(),
  uploadInput = ref<HTMLInputElement>();
const file = computed(() => files.data.value?.find((f) => f.id === fileID.value) ?? heldFile.value);
const missing = computed(
  () => !!file.value && !!files.data.value && !files.data.value.some((f) => f.id === fileID.value),
);
const openedJournals = ref(new Set<string>());
const editable = computed(
  () =>
    !!file.value &&
    (file.value.has_doc ||
      openedJournals.value.has(file.value.id) ||
      /\.(tex|bib)$/i.test(file.value.path)),
);
const outline = computed(() =>
  file.value?.path.toLowerCase().endsWith('.tex') ? outlineOf(text.value) : [],
);
const people = computed(() =>
  (members.data.value ?? [])
    .filter((m) => projectMembers.data.value?.some((p) => p.user_id === m.user_id))
    .map((m) => ({ id: m.user_id, name: m.name?.trim() || m.email || m.user_id })),
);
const composerCapabilities = ref({ skills: [] as string[], connectors: [] as string[] });
const draft = ref(''),
  busy = ref(false),
  attachments = ref<ComposerAttachment[]>([]);
const fileUploads = useUploads(),
  chatUploads = useUploads();
let pending: AcceptanceRequest | null = null;
// Proofread and Edit with AI notes waiting for the next message, from any file.
const notes = ref<PaperNote[]>([]);
const quotes = computed(() =>
  notes.value.map((n) => ({ kind: n.kind, passage: n.anchor.quote, comment: n.text })),
);
let noting = false;
// The passage an open selection box is about, whatever is selected meanwhile.
let pinned: ReturnType<InstanceType<typeof Editor>['selection']> | undefined;
const pathFor = (path: string, chatID = chat.value?.id ?? '') =>
  router.resolve({
    path: `/coresearch/${props.project.id}/${chatID}`,
    query: path === 'main.tex' ? {} : { file: path },
  }).fullPath;
watch(
  () => route.query.file,
  () => {
    const path = typeof route.query.file === 'string' ? route.query.file : 'main.tex';
    const found = files.data.value?.find((f) => f.path === path);
    if (fileID.value !== (found?.id ?? '')) {
      text.value = '';
      line.value = undefined;
      selection.value = undefined;
    }
    fileID.value = found?.id ?? '';
    heldFile.value = found;
  },
  { immediate: true },
);
watch(
  files.data,
  (list) => {
    if (!list) return;
    if (!fileID.value) {
      const path = typeof route.query.file === 'string' ? route.query.file : 'main.tex';
      const found = list.find((f) => f.path === path);
      if (found) {
        fileID.value = found.id;
        heldFile.value = found;
      }
      return;
    }
    const current = list.find((f) => f.id === fileID.value);
    if (current) {
      const previous = heldFile.value;
      heldFile.value = current;
      if (previous && previous.path !== current.path) {
        const old = pathFor(previous.path),
          next = pathFor(current.path);
        for (const t of tabs.tabs.value) {
          if (t.path === old) {
            t.path = next;
            t.history = t.history.map((p) => (p === old ? next : p));
          }
        }
        void router.replace(next);
      }
    }
  },
  { deep: true },
);
watch(
  () => chat.value?.id,
  () => {
    draft.value = '';
    composerCapabilities.value = { skills: [], connectors: [] };
    pending = null;
    notes.value = [];
    attachments.value = [];
    chatUploads.clear();
    const held = takeComposerContinuation(
      aristotle.scope.value,
      route.fullPath,
      window.history.state?.position,
    );
    if (held) {
      draft.value = held.body;
      attachments.value = held.attachments;
      composerCapabilities.value = held.capabilities ?? { skills: [], connectors: [] };
      pending = held.pending;
      notes.value = held.notes ?? [];
    }
  },
  { immediate: true },
);
watch(messages.data, () => drawer.value?.scrollBottom());
async function invalidate() {
  await client.invalidateQueries({
    queryKey: ['ws', workspaceId.value, 'coresearch', props.project.id],
  });
}
async function openFile(path: string) {
  if (!(await guardResourceDrafts())) return;
  // A file opens inside the session's own tab, as a task's files do in L2.
  await router.push(pathFor(path));
}
async function openChat(id: string) {
  if (!(await guardResourceDrafts())) return;
  await router.push(pathFor(file.value?.path ?? 'main.tex', id));
}
function report(e: unknown) {
  error.value = e instanceof Error ? e.message : String(e);
}
async function newChat() {
  try {
    if (!(await guardResourceDrafts())) return;
    const cli = aristotle.agent.data.value?.harness ?? chat.value?.cli;
    if (cli !== 'claude' && cli !== 'codex')
      throw new Error('Choose a configured agent before starting a chat');
    const created = await api<ChatRow>('POST', `${projectPath(props.project.id)}/chats`, { cli });
    await invalidate();
    await openChat(created.id);
  } catch (e) {
    report(e);
  }
}
const headOf = (path: string) => files.data.value?.find((f) => f.path === path)?.head;
function fileForm(blob: File, path: string, base: number) {
  const form = new FormData();
  form.set('path', path);
  form.set('base', String(base));
  form.set('file', blob);
  return form;
}
async function newFile(path: string) {
  try {
    const blob = new File([''], path, { type: 'text/plain' });
    await api(
      'POST',
      `${projectPath(props.project.id)}/files`,
      fileForm(blob, path, headOf(path)?.n ?? 0),
    );
    await invalidate();
    await openFile(path);
  } catch (e) {
    report(e);
  }
}
// A lost connection can hide a save that went through, so a retry looks for these
// bytes first. It keeps the first base: a version someone else saved is refused.
async function alreadySaved(blob: File, base: number) {
  await files.refetch();
  const head = headOf(blob.name);
  if (!head || head.n <= base || head.size !== blob.size) return false;
  // Browsers only hash on a secure origin. Without it, resending would be refused as a
  // conflict with what may be this very upload.
  if (!globalThis.crypto?.subtle)
    throw new ApiError(409, 'The project already has a newer version, which may be this upload');
  const digest = await crypto.subtle.digest('SHA-256', await blob.arrayBuffer());
  return (
    head.sha256 ===
    Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, '0')).join('')
  );
}
async function upload(e: Event) {
  const input = e.target as HTMLInputElement,
    chosen = Array.from(input.files ?? []),
    workspace = workspaceId.value;
  input.value = '';
  await fileUploads.start(
    chosen.map((blob) => {
      let base: number | undefined;
      return {
        name: blob.name,
        send: async (onProgress) => {
          if (base !== undefined && (await alreadySaved(blob, base))) return;
          base ??= headOf(blob.name)?.n ?? 0;
          await uploadForm(
            `${projectPath(props.project.id)}/files`,
            fileForm(blob, blob.name, base),
            onProgress,
            workspace,
          );
          await invalidate();
        },
      };
    }),
  );
}
async function rename(from: string, to: string) {
  try {
    const f = files.data.value?.find((f) => f.path === from);
    if (f) {
      await api('PATCH', filePath(props.project.id, f.id), { path: to });
      await invalidate();
    }
  } catch (e) {
    report(e);
  }
}
async function remove(path: string) {
  if (!(await guardResourceDrafts())) throw new Error('The document could not be saved');
  const f = files.data.value?.find((f) => f.path === path);
  if (!f) return;
  await api('DELETE', filePath(props.project.id, f.id));
  if (fileID.value === f.id) {
    fileID.value = '';
    heldFile.value = undefined;
    await router.replace(pathFor('main.tex'));
  }
  await invalidate();
}
async function newFolder(folder: string) {
  try {
    if (files.data.value?.some((f) => `${folder}/`.startsWith(`${f.path}/`)))
      throw new Error(`A file is already named ${folder}`);
    const form = new FormData();
    form.set('path', folderMark(folder));
    form.set('base', '0');
    form.set('file', new File([''], '.gitkeep', { type: 'text/plain' }));
    await api('POST', `${projectPath(props.project.id)}/files`, form);
    await invalidate();
  } catch (e) {
    report(e);
  }
}
let uploadFolder = '';
function chooseUploads(folder = '') {
  uploadFolder = folder;
  uploadInput.value?.click();
}
// An upload is saved under its file's name, so the folder goes into the name.
function putInFolder() {
  if (!uploadFolder || !uploadInput.value) return;
  const moved = new DataTransfer();
  for (const f of Array.from(uploadInput.value.files ?? []))
    moved.items.add(new File([f], `${uploadFolder}/${f.name}`, { type: f.type }));
  uploadInput.value.files = moved.files;
}
// The composer cannot send while another turn is being accepted or is running.
const turnBlocked = computed(
  () =>
    !owner.value ||
    busy.value ||
    chatUploads.busy.value ||
    !!activeRun.value ||
    !!props.project.archived_at ||
    !chat.value,
);
// Sends the saved notes with what is typed. A selection box's Send leaves the
// owner's draft alone and may wait behind a running turn.
async function send(capabilities?: { skills: string[]; connectors: string[] }, notesOnly = false) {
  if (!chat.value || (notesOnly ? busy.value : turnBlocked.value)) return;
  // Chips stay until the turn is accepted, so a failed send can be retried.
  const sent = notes.value,
    body = compileManuscriptNotes(sent, notesOnly ? '' : draft.value);
  if (!body) return;
  busy.value = true;
  void drawer.value?.scrollBottom();
  error.value = '';
  const workspace = workspaceId.value,
    project = props.project.id,
    id = chat.value.id;
  try {
    await editor.value?.flush();
    const options = {
      ...(capabilities && (capabilities.skills.length || capabilities.connectors.length)
        ? { capabilities: wireCapabilities(capabilities) }
        : {}),
      ...(!notesOnly && attachments.value.length ? { attachments: attachments.value } : {}),
      // A turn pins one range at most; several notes go by file, line and quote.
      ...(sent.length === 1 ? { selection: sent[0]!.selection } : {}),
      ...(sent.length ? { queue: true } : {}),
    };
    pending = acceptanceRequest(pending, body, id, JSON.stringify(options));
    await api(
      'POST',
      `${chatPath(project, id)}/turns`,
      { body, request_id: pending.request_id, ...options },
      undefined,
      { workspace },
    );
    if (!notesOnly) {
      draft.value = '';
      attachments.value = [];
    }
    pending = null;
    notes.value = notes.value.filter((n) => !sent.includes(n));
    drawerOpen.value = true;
    await invalidate();
    drawer.value?.scrollBottom();
  } catch (e) {
    report(e);
  } finally {
    busy.value = false;
  }
}
function pin() {
  pinned = editor.value?.selection();
  pinned?.catch(() => {}); // Reported when the box is submitted.
}
async function pinnedPassage(target: SelectionTarget) {
  const held = pinned;
  pinned = undefined;
  const at = await (held ?? editor.value!.selection());
  if (at.quote !== target.quote) throw new Error('The passage changed. Select it again.');
  return at;
}
async function note(target: SelectionTarget, kind: PaperNote['kind'], said: string, now: boolean) {
  const id = chat.value?.id;
  if (!owner.value || !!props.project.archived_at || !id || noting) return;
  noting = true;
  try {
    const { path, line, quote, file_id, version, from, to } = await pinnedPassage(target);
    if (chat.value?.id !== id) return;
    notes.value = [
      ...notes.value,
      {
        id: crypto.randomUUID(),
        anchor: { path, line, quote, from: '', to: '' },
        kind,
        text: said,
        selection: { file_id, version, from, to },
      },
    ];
    selection.value = undefined;
    drawerOpen.value = true;
    if (now) await send(undefined, true);
    else {
      await nextTick();
      composer.value?.focusEnd();
    }
  } catch (e) {
    report(e);
  } finally {
    noting = false;
  }
}
async function comment(target: SelectionTarget, body: string, mentions: string[]) {
  try {
    const at = await pinnedPassage(target);
    await api('POST', `${docPath(props.project.id, at.file_id)}/comments`, {
      base: at.version,
      from: at.from,
      to: at.to,
      quote: at.quote,
      line: at.line,
      body,
      mentions,
    });
    await invalidate();
  } catch (e) {
    report(e);
  }
}
async function attach(blobs: File[]) {
  if (busy.value || chatUploads.busy.value) return;
  const id = chat.value?.id,
    workspace = workspaceId.value;
  await chatUploads.start(
    blobs.map((blob) => ({
      name: blob.name,
      send: async (onProgress) => {
        const form = new FormData();
        form.set('file', blob);
        const result = await uploadForm<{ upload_id: string }>(
          '/api/coresearch/uploads',
          form,
          onProgress,
          workspace,
        );
        if (chat.value?.id === id)
          attachments.value.push({ upload_id: result.upload_id, name: blob.name });
      },
    })),
  );
}
async function stop() {
  if (!owner.value || !activeRun.value || !chat.value) return;
  try {
    await api(
      'POST',
      `${chatPath(props.project.id, chat.value.id)}/turns/${activeRun.value}/cancel`,
    );
    await invalidate();
  } catch (e) {
    report(e);
  }
}
async function manage(page: string) {
  if (!(await guardResourceDrafts())) return;
  holdComposerContinuation({
    scope: aristotle.scope.value,
    path: route.fullPath,
    position: window.history.state?.position,
    body: draft.value,
    mode: 'cowrite',
    template: 'blank',
    harness: chat.value?.cli ?? '',
    model: model.value,
    attachments: attachments.value,
    capabilities: composerCapabilities.value,
    notes: notes.value,
    pending,
  });
  await router.push(`/settings?tab=${page}`);
}
const builds = useBuilds(() => props.project.id),
  versions = useVersions(() => props.project.id);
const paperFiles = computed(() =>
  (files.data.value ?? []).filter((f) => /\.(tex|bib)$/i.test(f.path)),
);
const paperDocs = useQueries({
  queries: computed(() =>
    paperFiles.value.map((f) => ({
      queryKey: keys.cowriteDoc(workspaceId.value, props.project.id, f.id),
      enabled: !!workspaceId.value,
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        api<Doc>('GET', docPath(props.project.id, f.id), undefined, undefined, {
          signal,
          workspace: workspaceId.value,
        }),
      refetchInterval: 4000,
    })),
  ),
});
const paper = computed(() =>
  paperFiles.value.flatMap((f, i) => {
    const doc = paperDocs.value[i]?.data;
    if (f.id === fileID.value && editor.value) return [{ path: f.path, text: text.value }];
    return doc ? [{ path: f.path, text: doc.text }] : [];
  }),
);
const sources = computed(() =>
  paper.value.filter((f) => /\.tex$/i.test(f.path)).map((f) => f.text),
);
const bibliography = computed(() => [
  ...new Map(
    paper.value
      .filter((f) => /\.bib$/i.test(f.path))
      .flatMap((f) => bibKeysOf(f.text))
      .map((k) => [k.key, k]),
  ).values(),
]);
const labels = computed(() => labelsOf(paper.value));
const commentFiles = computed(() =>
  (files.data.value ?? []).filter((f) => f.has_doc || /\.(tex|bib)$/i.test(f.path)),
);
const commentQueries = useQueries({
  queries: computed(() =>
    commentFiles.value.map((f) => ({
      queryKey: keys.cowriteComments(workspaceId.value, props.project.id, f.id),
      enabled: !!workspaceId.value,
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        api<Comment[]>('GET', `${docPath(props.project.id, f.id)}/comments`, undefined, undefined, {
          signal,
          workspace: workspaceId.value,
        }),
    })),
  ),
});
// The paper's tracked changes and documents, every file at once, by file id.
const changeQueries = useQueries({
  queries: computed(() =>
    commentFiles.value.map((f) => ({
      queryKey: keys.cowriteChanges(workspaceId.value, props.project.id, f.id),
      enabled: !!workspaceId.value,
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        api<Change[]>('GET', `${docPath(props.project.id, f.id)}/changes`, undefined, undefined, {
          signal,
          workspace: workspaceId.value,
        }),
      refetchInterval: 4000,
    })),
  ),
});
const documentQueries = useQueries({
  queries: computed(() =>
    commentFiles.value.map((f) => ({
      queryKey: keys.cowriteDoc(workspaceId.value, props.project.id, f.id),
      enabled: !!workspaceId.value,
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        api<Doc>('GET', docPath(props.project.id, f.id), undefined, undefined, {
          signal,
          workspace: workspaceId.value,
        }),
      refetchInterval: 4000,
    })),
  ),
});
const fileData = computed(
  () =>
    new Map(
      commentFiles.value.map((f, i) => [
        f.id,
        {
          changes: changeQueries.value[i]?.data as Change[] | undefined,
          doc: documentQueries.value[i]?.data as Doc | undefined,
        },
      ]),
    ),
);

// The stored line is where the passage was when the comment was made; edits
// above it move the passage, so the line comes from the live document text.
// Each document's line starts are found once per change of its text.
let lineCache = new Map<string, { text: string; index: LineIndex }>();
const commentLines = computed(() => {
  const next = new Map<string, { text: string; index: LineIndex }>();
  for (const f of commentFiles.value) {
    const live =
      f.id === fileID.value && editor.value ? text.value : fileData.value.get(f.id)?.doc?.text;
    if (live === undefined) continue;
    const cached = lineCache.get(f.id);
    next.set(
      f.id,
      cached && cached.text === live ? cached : { text: live, index: indexLines(live) },
    );
  }
  lineCache = next;
  return next;
});
const comments = computed(() =>
  commentFiles.value.flatMap((f, i) => {
    const index = commentLines.value.get(f.id)?.index;
    return (Array.isArray(commentQueries.value[i]?.data) ? commentQueries.value[i]!.data! : []).map(
      (c) => ({
        ...c,
        path: f.path,
        line: index === undefined ? c.line : commentLine(index, c.from_pos, c.line),
      }),
    );
  }),
);

const proposals = computed(() => {
  const held = new Map<string, Proposal & { at: string }>();
  commentFiles.value.forEach((f) => {
    const rows = fileData.value.get(f.id)?.changes;
    const doc = fileData.value.get(f.id)?.doc;
    for (const c of Array.isArray(rows) ? rows : []) {
      const p = held.get(c.proposal_id) ?? { id: c.proposal_id, files: [], at: c.created_at };
      held.set(c.proposal_id, p);
      let file = p.files.find((x) => x.path === f.path);
      if (!file) p.files.push((file = { path: f.path, hunks: [] }));
      file.hunks.push({
        id: c.id,
        status: c.status,
        oldText: c.removed_text,
        newText: doc?.text.slice(c.from_pos, c.to_pos) ?? '',
      });
    }
  });
  // ponytail: the API does not say which turn wrote a proposal, so cards with
  // something still owed follow the transcript instead of sitting on their turn.
  return [...held.values()]
    .filter((p) => p.files.some((f) => f.hunks.some((h) => h.status === 'pending')))
    .sort((a, b) => a.at.localeCompare(b.at));
});
const settling = ref(false);
async function settleHunks(ids: string[], verdict: 'keep' | 'undo') {
  if (settling.value) return;
  settling.value = true;
  const workspace = workspaceId.value,
    path = `${projectPath(props.project.id)}/changes`;
  try {
    await editor.value?.flush();
    try {
      // One at a time: each undo moves the text the next one applies to.
      for (const id of ids)
        await api('POST', `${path}/${encodeURIComponent(id)}/${verdict}`, undefined, undefined, {
          workspace,
        });
    } finally {
      // A failure partway still leaves the earlier ones decided.
      await invalidate();
      await editor.value?.refresh();
    }
  } catch (e) {
    report(e);
  } finally {
    settling.value = false;
  }
}
const latestBuild = computed(() => [...(builds.data.value ?? [])].sort((a, b) => b.seq - a.seq)[0]);
const log = ref<string>(),
  logFailed = ref(false);
watch(
  () => [workspaceId.value, props.project.id, latestBuild.value?.id, latestBuild.value?.has_log],
  async (_, __, cleanup) => {
    const controller = new AbortController();
    cleanup(() => controller.abort());
    const b = latestBuild.value,
      workspace = workspaceId.value,
      p = props.project.id;
    log.value = undefined;
    logFailed.value = false;
    if (!b?.has_log) return;
    try {
      const blob = await api<Blob>(
        'GET',
        `${projectPath(p)}/builds/${b.seq}.log`,
        undefined,
        undefined,
        { workspace, signal: controller.signal, response: 'blob' },
      );
      const value = await blob.text();
      if (!controller.signal.aborted) log.value = value;
    } catch {
      if (!controller.signal.aborted) logFailed.value = true;
    }
  },
  { immediate: true },
);
const texErrors = computed(() => parseTexLog(log.value ?? '').errors);
async function jumpSource(path: string, at: number) {
  const match = (files.data.value ?? [])
    .filter((f) => path === f.path || path.endsWith(`/${f.path}`))
    .sort((a, b) => b.path.length - a.path.length)[0];
  if (!match) return;
  if (match.id !== fileID.value) {
    await openFile(match.path);
    if (fileID.value !== match.id) return;
    await nextTick();
  }
  line.value = at;
  editor.value?.jump(at);
}
async function restore(version: Version) {
  try {
    await editor.value?.flush();
    await api('POST', `${projectPath(props.project.id)}/versions/${version.seq}/restore`);
    await invalidate();
    await editor.value?.refresh();
  } catch (e) {
    report(e);
  }
}
// Any member may resolve or reopen a comment; the server refuses archived projects.
async function resolveComment(id: string, resolved: boolean) {
  try {
    await api(
      'POST',
      `${projectPath(props.project.id)}/comments/${encodeURIComponent(id)}/resolve`,
      { resolved },
    );
    await invalidate();
  } catch (e) {
    report(e);
  }
}
// A reply goes to the file of the comment it answers and takes that comment's passage.
async function replyComment(parent: Comment & { path: string }, body: string, mentions: string[]) {
  try {
    await api('POST', `${docPath(props.project.id, parent.file_id)}/comments`, {
      parent_id: parent.id,
      body,
      mentions,
    });
    await invalidate();
  } catch (e) {
    report(e);
  }
}
async function deleteComment(id: string) {
  try {
    await api('DELETE', `${projectPath(props.project.id)}/comments/${encodeURIComponent(id)}`);
    await invalidate();
  } catch (e) {
    report(e);
  }
}
// A refusal for want of a machine holds until a build newer than it lands,
// whoever's machine ran that build.
const newestBuild = () => Math.max(0, ...(builds.data.value ?? []).map((b) => b.seq));
const noMachine = computed(
  () => refusedAfter.value !== null && newestBuild() <= refusedAfter.value,
);
async function build() {
  if (compiling.value || props.project.archived_at) return;
  compiling.value = true;
  try {
    await editor.value?.flush();
    await api('POST', `${projectPath(props.project.id)}/builds`);
    refusedAfter.value = null;
    await invalidate();
  } catch (e) {
    if (e instanceof ApiError && e.body.code === 'no_machine') refusedAfter.value = newestBuild();
    else report(e);
  } finally {
    compiling.value = false;
  }
}
// Compile once per opened paper, after its build list has loaded.
let autoBuilt = '';
watch(
  () => [props.project.id, builds.isSuccess.value] as const,
  ([id, loaded]) => {
    if (!loaded || autoBuilt === id) return;
    autoBuilt = id;
    if (shouldAutoBuild(latestBuild.value, !!props.project.archived_at)) void build();
  },
  { immediate: true },
);
</script>
<template>
  <div class="task-screen coresearch-project-main">
    <Teleport to="#cowrite-context-rail" defer
      ><CowriteSidebar
        v-model:tab="tab"
        :name="project.name"
        :chats="chats.data.value ?? []"
        :active-chat-id="chat?.id"
        :chat-titles="chatTitles"
        :chat-times="chatTimes"
        :managed-conversation="managedConversation"
        :owner="project.role === 'owner'"
        :members="people"
        @search="editor?.search()"
        @new-chat="newChat"
        @new-file="namingNew = 'New file'"
        @new-folder="namingNew = 'New folder'"
        @upload="chooseUploads()"
        @members="membersOpen = true"
        @open-chat="openChat"
        ><p v-if="files.error.value" class="tsb-files-error" role="alert">
          {{ files.error.value.message }}
        </p>
        <ManuscriptFiles
          :files="files.data.value ?? []"
          :active-path="file?.path"
          :naming-new="namingNew"
          :remove="remove"
          @open="openFile"
          @new-file="newFile"
          @new-folder="newFolder"
          @upload="chooseUploads"
          @naming-new-done="namingNew = undefined"
          @rename="rename" /><Outline
          :entries="outline"
          :at="line"
          @jump="
            line = $event;
            editor?.jump($event);
          " /></CowriteSidebar></Teleport
    ><input
      ref="uploadInput"
      type="file"
      multiple
      hidden
      aria-label="Upload manuscript files"
      @change="
        putInFolder();
        upload($event);
      "
    />
    <div class="task-columns" data-pane-mode="split" style="--task-utility-width: 50%">
      <div class="task-main" data-column="paper">
        <div
          class="task-stage-row"
          :class="{
            'cowrite-image-preview-row':
              file &&
              !editable &&
              !missing &&
              /\.(?:png|jpe?g|gif|webp|svg|bmp|ico|tiff?|heic|heif)$/i.test(file.path),
          }"
        />
        <p v-if="error || syncError" class="tab-strip-error" role="alert">
          {{ error || syncError }}
        </p>
        <UploadRows
          :rows="fileUploads.rows.value"
          @retry="fileUploads.retry"
          @dismiss="fileUploads.dismiss"
        />
        <p v-if="missing" class="tab-strip-error" role="alert">This file is no longer available.</p>
        <div class="task-main-body">
          <div class="manuscript-pane">
            <div class="manuscript-reading">
              <Editor
                v-if="file && editable && me.data.value"
                :key="`${workspaceId}:${project.id}:${file.id}`"
                ref="editor"
                :project-id="project.id"
                :file-id="file.id"
                :path="file.path"
                :disabled="!!project.archived_at || missing"
                :bib-keys="bibliography"
                :labels="labels"
                :errors="texErrors"
                @cursor="line = $event"
                @ready="openedJournals.add(file.id)"
                @text="text = $event"
                @selection="toolbar?.typed() || (selection = $event)"
                @error="error = $event"
                @sync-error="syncError = $event"
                @build="build"
              /><FilesPane
                v-else-if="file && !editable && !missing"
                :project="project"
                :file="file"
                preview-only
              />
              <p v-else class="ms-pane-empty">
                {{ files.isPending.value ? 'Loading files…' : 'This file is not available.' }}
              </p>
              <SelectionToolbar
                v-if="selection && !missing"
                ref="toolbar"
                :target="selection"
                :owner="owner && !project.archived_at"
                :people="people"
                :can-send="!busy"
                @open="pin"
                @note="note"
                @comment="comment"
                @close="selection = undefined"
              /><HomeChatDrawer
                v-if="chat"
                ref="drawer"
                :project-id="project.id"
                :open="drawerOpen"
                @toggle="drawerOpen = !drawerOpen"
                @open="drawerOpen = true"
                ><ChatTranscript
                  :project-id="project.id"
                  :chat-id="chat.id"
                  :messages="messages.data.value ?? []" /><TurnRail
                  v-for="proposal in proposals"
                  :key="proposal.id"
                  ><RailRow marker="ok"
                    ><MergeChangesRow
                      :proposal="proposal"
                      :settling="settling"
                      @settle="settleHunks" /></RailRow
                ></TurnRail>
                <div v-if="busy && !activeRun" class="run-line" role="status">
                  <RunStatus working text="Sending…" />
                </div>
                <template #composer
                  ><AristotleComposer
                    v-if="owner"
                    ref="composer"
                    v-model="draft"
                    mode="cowrite"
                    :busy="busy || chatUploads.busy.value"
                    :blocker="project.archived_at ? 'Project is archived' : undefined"
                    :active-run="activeRun"
                    :selected-model="model"
                    :models="sessionModels"
                    :cli="model && chat.cli !== 'codex' ? undefined : chat.cli"
                    :clis="model && chat.cli !== 'codex' ? undefined : [chat.cli]"
                    :attachments="attachments"
                    :uploads="chatUploads.rows.value"
                    :quotes="quotes"
                    :initial-capabilities="composerCapabilities"
                    @capabilities="composerCapabilities = $event"
                    @send="send($event)"
                    @stop="stop"
                    @files="attach"
                    @retry-upload="chatUploads.retry"
                    @dismiss-upload="chatUploads.dismiss"
                    @remove="attachments = attachments.filter((f) => f.upload_id !== $event)"
                    @remove-quote="notes = notes.filter((_, i) => i !== $event)"
                    @manage="manage" /><ChatComposer
                    v-else
                    :project-id="project.id"
                    :chat-id="chat.id"
                    :owner="false"
                    :disabled="!!project.archived_at" /></template
              ></HomeChatDrawer>
            </div>
          </div>
        </div>
      </div>
      <CowriteRightPane
        :key="`${workspaceId}:${project.id}:${me.data.value?.id}`"
        :project-id="project.id"
        :title="project.name"
        :builds="builds.data.value ?? []"
        :sources="sources"
        :versions="versions.data.value ?? []"
        :comments="comments"
        :people="people"
        :me-id="me.data.value?.id"
        :disabled="!!project.archived_at"
        :no-machine="noMachine"
        :log="log"
        :log-failed="logFailed"
        :errors="log === undefined ? undefined : texErrors.length"
        :cursor="file && editable ? { path: file.path, line: line ?? 1 } : undefined"
        :restore="restore"
        @compile="build"
        @undo="editor?.undo()"
        @redo="editor?.redo()"
        @go-to-source="jumpSource"
        @delete-comment="deleteComment"
        @resolve-comment="resolveComment"
        @reply-comment="replyComment"
      />
    </div>
    <MembersDialog
      v-if="membersOpen"
      :project-id="project.id"
      :editable="project.role === 'owner'"
      @close="membersOpen = false"
    />
  </div>
</template>
