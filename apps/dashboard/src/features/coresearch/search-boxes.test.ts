// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import {
  agent,
  allOf,
  card,
  closeLab,
  fill,
  key,
  one,
  page,
  refuse,
  show,
} from '../../../../../tests/lab';
import DecisionSearch from '../decisions/DecisionSearch.vue';
import ConversationSearch from './ConversationSearch.vue';

afterEach(closeLab);
const close = vi.fn();
const at = '2026-12-01T09:00:00Z';
const options = () => allOf('[role="option"] .palette-label').map((el) => el.textContent);
const box = () => one('[role="combobox"]');

const conversation = (over = {}) => ({
  id: 'v1',
  title: 'Naps',
  preview: 'About short sleep',
  mode: 'chat',
  created_at: at,
  updated_at: at,
  ...over,
});
const conversations = (more = {}) => ({
  'POST /api/coresearch/bootstrap': { agent: agent(), conversation: conversation() },
  'GET /api/coresearch/conversations': [
    conversation(),
    conversation({
      id: 'v2',
      title: 'Dreams paper',
      preview: '',
      mode: 'cowrite',
      project_id: 'p1',
      chat_id: 'k1',
    }),
    conversation({
      id: 'v3',
      title: 'Memory paper',
      preview: '',
      mode: 'cowrite',
      shared: true,
      project_id: 'p2',
      chat_id: 'k2',
    }),
  ],
  ...more,
});

it('finds a conversation by its title or its words, and opens it', async () => {
  close.mockClear();
  const { router } = await show(ConversationSearch, { onClose: close }, conversations());
  expect(options()).toHaveLength(3);
  await fill(box(), 'short sleep');
  expect(options()).toEqual(['Naps']);
  await key(box(), 'Enter');
  expect(router.currentRoute.value.path).toBe('/coresearch/conversations/v1');
  expect(close).toHaveBeenCalled();
});

it.each([
  ['Dreams', '/coresearch/p1/k1', 'Conversation'],
  ['Memory', '/coresearch/p2/k2', 'Shared paper'],
])('opens the paper %s where it is written', async (words, path, kind) => {
  const { router } = await show(ConversationSearch, {}, conversations());
  await fill(box(), words);
  expect(one('.palette-preview-subtitle').textContent).toBe(kind);
  one('[role="option"]').click();
  await vi.waitFor(() => expect(router.currentRoute.value.path).toBe(path), 10_000);
});

const decision = (over = {}) => ({
  id: 'd1',
  workspace_id: 'w1',
  card_id: null,
  autoresearch_run_id: null,
  user_id: 'u1',
  kind: 'manual_decision',
  title: 'Use the older cohort',
  context: 'The new one is too small',
  text: '',
  status: 'open',
  read_at: null,
  resolved_at: null,
  archived_at: null,
  created_at: at,
  ...over,
});

it('finds a decision by its title, context or study, and opens it', async () => {
  const { router } = await show(
    DecisionSearch,
    {},
    {
      'GET /api/cards': [card()],
      'GET /api/decisions': [
        decision(),
        decision({
          id: 'd2',
          kind: 'blocked',
          card_id: 'c1',
          title: undefined,
          context: undefined,
          text: 'No data',
        }),
        decision({ id: 'd3', title: 'Someone else’s note', user_id: 'u2' }),
      ],
    },
  );
  expect(options()).toHaveLength(2);
  expect(page()).not.toContain('Someone else’s note');
  await fill(box(), 'too small');
  expect(options()).toEqual(['Use the older cohort']);
  expect(one('.palette-preview').textContent).toMatch(/StatusOpen/);
  await fill(box(), 'Sleep and memory');
  expect(options()).toHaveLength(1);
  await key(box(), 'Enter');
  expect(router.currentRoute.value.path).toBe('/decisions/d2');
});

it('says when nothing matches, and when the search could not load', async () => {
  await show(DecisionSearch, {}, { 'GET /api/decisions': [decision()] });
  await fill(box(), 'zebra');
  expect(page()).toContain('No matching results');
  closeLab();
  await show(DecisionSearch, {}, { 'GET /api/decisions': refuse(500, 'Database is busy') });
  expect(one('[role="alert"]').textContent).toBe('Could not load search results. Database is busy');
  closeLab();
  await show(
    ConversationSearch,
    {},
    conversations({ 'GET /api/coresearch/conversations': refuse(500, 'Offline') }),
  );
  expect(one('[role="alert"]').textContent).toBe('Could not load search results. Offline');
});
