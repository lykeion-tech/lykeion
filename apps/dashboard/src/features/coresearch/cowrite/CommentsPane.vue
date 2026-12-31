<script setup lang="ts">
import { computed, nextTick, ref } from 'vue';
import type { Comment } from './types';
import { renderMarkdown } from '../../../lib/markdown';
import { formatAgo } from './lib/pane-time';
import PaneViewPicker from './PaneViewPicker.vue';
import PaneIcon from './PaneIcon.vue';
import { hasMention, highlightMentions } from './lib/comment-anchor';
type Row = Comment & { path: string };
const props = defineProps<{
  comments: Row[];
  people: { id: string; name: string }[];
  meId?: string;
  // An archived project takes no changes, so it offers no Resolve or Reply.
  disabled?: boolean;
}>();
const emit = defineEmits<{
  delete: [id: string];
  resolve: [id: string, resolved: boolean];
  reply: [parent: Row, body: string, mentions: string[]];
  open: [comment: Row];
}>();
const view = ref('all'),
  query = ref('');
const views = [
  { id: 'all', label: 'All Comments' },
  { id: 'unresolved', label: 'Only Unresolved' },
  { id: 'resolved', label: 'Only Resolved' },
  { id: 'mine', label: 'Your Comments and Mentions' },
];
const author = (id: string) => props.people.find((p) => p.id === id)?.name ?? 'A former member';
const mentionedNames = (c: Comment) =>
  c.mentions.flatMap((id) => props.people.find((p) => p.id === id)?.name ?? []);
const body = (c: Comment) => highlightMentions(renderMarkdown(c.body).html, mentionedNames(c));
// A mention whose "@Name" is not written in the body is still listed under it.
const unwrittenMentions = (c: Comment) =>
  mentionedNames(c).filter((name) => !hasMention(c.body, name));
// Any member of the project may resolve or reopen; the server refuses archived projects.
const canResolve = computed(() => !!props.meId && !props.disabled);
const canReply = computed(() => !!props.meId && !props.disabled);
function openComment(e: MouseEvent, c: Row) {
  const target = e.target as Element | null;
  // Following a link in the body, or selecting text to copy it, stays on the comment.
  if (target?.closest('a') || window.getSelection()?.toString()) return;
  emit('open', c);
}
const byId = computed(() => new Map(props.comments.map((c) => [c.id, c])));
// A reply sits under the comment it answers. One whose comment was deleted is a comment of its own.
const rootOf = (c: Row) => (c.parent_id && byId.value.has(c.parent_id) ? c.parent_id : c.id);
const repliesOf = (id: string) =>
  props.comments
    .filter((c) => c.parent_id === id)
    .sort((a, b) => Date.parse(a.created_at) - Date.parse(b.created_at));
const mine = (c: Row) =>
  c.author_user_id === props.meId || (!!props.meId && c.mentions.includes(props.meId));
const matches = (c: Row) =>
  !query.value.trim() ||
  [c.body, c.quote, author(c.author_user_id)].some((s) =>
    s.toLowerCase().includes(query.value.trim().toLowerCase()),
  );
// Filters and search look at a thread as a whole: a thread stays when its comment or a reply matches.
const shown = computed(() =>
  props.comments
    .filter((c) => rootOf(c) === c.id)
    .sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at))
    .filter((c) =>
      view.value === 'unresolved'
        ? !c.resolved_at
        : view.value === 'resolved'
          ? !!c.resolved_at
          : view.value === 'mine'
            ? [c, ...repliesOf(c.id)].some(mine)
            : true,
    )
    .filter((c) => [c, ...repliesOf(c.id)].some(matches)),
);
// A resolved thread is collapsed until someone asks to see its replies.
const expanded = ref(new Set<string>());
const repliesShown = (c: Row) => !c.resolved_at || expanded.value.has(c.id);
function toggleReplies(id: string) {
  const next = new Set(expanded.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  expanded.value = next;
}

// One reply box at a time, under the thread it answers.
const replyingTo = ref<string>();
const draft = ref(''),
  caret = ref(0),
  replyField = ref<HTMLInputElement>();
const mentioned = new Map<string, string>();
const atQuery = computed(() =>
  replyingTo.value ? /(?:^|\s)@([^\s@]*)$/.exec(draft.value.slice(0, caret.value))?.[1] : undefined,
);
const mentionMatches = computed(() =>
  atQuery.value === undefined
    ? []
    : props.people
        .filter((p) => p.name.toLowerCase().includes(atQuery.value!.toLowerCase()))
        .slice(0, 6),
);
const trackCaret = (e: Event) => {
  caret.value = (e.target as HTMLInputElement).selectionStart ?? draft.value.length;
};
async function startReply(root: Row) {
  replyingTo.value = root.id;
  draft.value = '';
  caret.value = 0;
  mentioned.clear();
  if (root.resolved_at && !expanded.value.has(root.id)) toggleReplies(root.id);
  await nextTick();
  replyField.value?.focus();
}
async function pick(person: { id: string; name: string }) {
  const before = draft.value.slice(0, caret.value).replace(/@([^\s@]*)$/, `@${person.name} `);
  draft.value = before + draft.value.slice(caret.value);
  mentioned.set(person.name, person.id);
  await nextTick();
  replyField.value?.focus();
  replyField.value?.setSelectionRange(before.length, before.length);
  caret.value = before.length;
}
function sendReply(root: Row) {
  const said = draft.value.trim();
  if (!said) return;
  emit('reply', root, said, [
    ...new Set([...mentioned].filter(([name]) => hasMention(said, name)).map(([, id]) => id)),
  ]);
  replyingTo.value = undefined;
  draft.value = '';
}
function replyKey(e: KeyboardEvent, root: Row) {
  if (e.key === 'Escape') {
    e.preventDefault();
    replyingTo.value = undefined;
  } else if (e.key === 'Enter' && !e.isComposing) {
    e.preventDefault();
    if (mentionMatches.value.length) void pick(mentionMatches.value[0]!);
    else sendReply(root);
  }
}
</script>
<template>
  <div class="ms-pane" data-testid="comments-pane">
    <header class="art-header">
      <span class="art-title"><PaneIcon name="Chat" />Comments</span
      ><PaneViewPicker label="Comments view" :views="views" :value="view" @change="view = $event" />
    </header>
    <div class="ms-comments-body">
      <label class="ms-comments-search"
        ><PaneIcon name="Search" /><input
          v-model="query"
          type="search"
          placeholder="Search"
          aria-label="Search comments"
      /></label>
      <p v-if="!shown.length" class="ms-pane-empty">
        {{
          !comments.length
            ? 'No comments yet — select text in the paper and press Comment.'
            : 'No comments match.'
        }}
      </p>
      <ul v-else class="ms-comments-list">
        <li
          v-for="c in shown"
          :key="c.id"
          class="ms-comment"
          :class="{ 'is-resolved': !!c.resolved_at }"
          data-testid="manuscript-comment"
          @click="openComment($event, c)"
        >
          <div class="ms-comment-head">
            <span class="ms-comment-author">{{ author(c.author_user_id) }}</span
            ><span class="ms-comment-ago">{{ formatAgo(Date.parse(c.created_at) / 1000) }}</span
            ><span v-if="c.resolved_at" class="ms-comment-state"
              >Resolved<template v-if="c.resolved_by">
                by {{ author(c.resolved_by) }}</template
              ></span
            ><span class="ms-comment-acts"
              ><button
                v-if="canReply"
                type="button"
                class="ms-comment-resolve"
                aria-label="Reply to comment"
                :aria-expanded="replyingTo === c.id"
                @click.stop="startReply(c)"
              >
                Reply</button
              ><button
                v-if="canResolve"
                type="button"
                class="ms-comment-resolve"
                :aria-label="c.resolved_at ? 'Reopen comment' : 'Resolve comment'"
                @click.stop="emit('resolve', c.id, !c.resolved_at)"
              >
                {{ c.resolved_at ? 'Reopen' : 'Resolve' }}</button
              ><button
                v-if="c.author_user_id === meId"
                type="button"
                class="ms-comment-act"
                aria-label="Delete comment"
                title="Delete"
                @click.stop="emit('delete', c.id)"
              >
                <PaneIcon name="Trash" width="14" height="14" /></button
            ></span>
          </div>
          <div class="ms-comment-text md-prose" v-html="body(c)" />
          <p v-if="unwrittenMentions(c).length" class="ms-comment-mentions">
            Mentions
            <span v-for="name in unwrittenMentions(c)" :key="name" class="ms-comment-mention"
              >@{{ name }}</span
            >
          </p>
          <button type="button" class="ms-comment-where" @click.stop="emit('open', c)">
            on “{{ c.quote.length > 60 ? `${c.quote.slice(0, 60)}…` : c.quote }}” · {{ c.path }}:{{
              c.line
            }}
          </button>
          <button
            v-if="c.resolved_at && repliesOf(c.id).length"
            type="button"
            class="ms-comment-thread-toggle"
            :aria-expanded="repliesShown(c)"
            @click.stop="toggleReplies(c.id)"
          >
            {{ repliesShown(c) ? 'Hide' : 'Show' }}
            {{ repliesOf(c.id).length === 1 ? '1 reply' : `${repliesOf(c.id).length} replies` }}
          </button>
          <ul
            v-if="repliesOf(c.id).length && repliesShown(c)"
            class="ms-comment-replies"
            :aria-label="`Replies to ${author(c.author_user_id)}'s comment`"
          >
            <li
              v-for="r in repliesOf(c.id)"
              :key="r.id"
              class="ms-comment-reply"
              data-testid="manuscript-reply"
            >
              <div class="ms-comment-head">
                <span class="ms-comment-author">{{ author(r.author_user_id) }}</span
                ><span class="ms-comment-ago">{{ formatAgo(Date.parse(r.created_at) / 1000) }}</span
                ><span class="ms-comment-acts"
                  ><button
                    v-if="r.author_user_id === meId"
                    type="button"
                    class="ms-comment-act"
                    aria-label="Delete reply"
                    title="Delete"
                    @click.stop="emit('delete', r.id)"
                  >
                    <PaneIcon name="Trash" width="14" height="14" /></button
                ></span>
              </div>
              <div class="ms-comment-text md-prose" v-html="body(r)" />
              <p v-if="unwrittenMentions(r).length" class="ms-comment-mentions">
                Mentions
                <span v-for="name in unwrittenMentions(r)" :key="name" class="ms-comment-mention"
                  >@{{ name }}</span
                >
              </p>
            </li>
          </ul>
          <form
            v-if="replyingTo === c.id"
            class="ms-comment-reply-box"
            @submit.prevent="sendReply(c)"
            @click.stop
          >
            <input
              :ref="(el) => (replyField = (el as HTMLInputElement) ?? undefined)"
              v-model="draft"
              class="ms-sel-field"
              type="text"
              :aria-label="`Reply to ${author(c.author_user_id)}'s comment`"
              placeholder="Reply, @ to mention"
              autocomplete="off"
              @input="trackCaret"
              @select="trackCaret"
              @keydown="replyKey($event, c)"
            />
            <div
              v-if="mentionMatches.length"
              class="ms-sel-mentions"
              role="listbox"
              aria-label="Mention a member"
            >
              <button
                v-for="person in mentionMatches"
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
            <div class="ms-comment-reply-acts">
              <button type="button" class="ms-comment-resolve" @click="replyingTo = undefined">
                Cancel</button
              ><button type="submit" class="ms-comment-resolve" :disabled="!draft.trim()">
                Reply
              </button>
            </div>
          </form>
        </li>
      </ul>
    </div>
  </div>
</template>
