import { invalidationsFor } from '../../api/realtime';
import { keys } from '../../api/keys';
import { describe, it, expect } from 'vitest';
import {
  acceptanceRequest,
  defaultStarters,
  composeQuotes,
  restoreConversation,
} from './aristotle';
import { stripChatTitle } from './assistant-paths';
describe('Aristotle request and restoration state', () => {
  it('retains a UUID on transport retry, replaces it after edits or target changes', () => {
    const first = acceptanceRequest(null, 'question', '');
    expect(acceptanceRequest(first, 'question', '')).toBe(first);
    expect(acceptanceRequest(first, 'edited', '').request_id).not.toBe(first.request_id);
    expect(acceptanceRequest(first, 'question', 'welcome').request_id).not.toBe(first.request_id);
  });
  it('restores a saved conversation and falls back to the starter', () => {
    const list = [
      { id: 'welcome', is_welcome: true },
      { id: 'saved', is_welcome: false },
    ];
    expect(restoreConversation(list, 'saved')).toBe('saved');
    expect(restoreConversation(list, 'deleted')).toBe('welcome');
    expect(restoreConversation(list, 'welcome')).toBe('welcome');
    expect(restoreConversation(list.slice(0, 1), null)).toBe('welcome');
  });
  it('does not restore a Cowrite session as the Coresearch home', () => {
    const list = [
      { id: 'welcome', is_welcome: true, mode: 'experiment' },
      { id: 'paper', is_welcome: false, mode: 'cowrite' },
    ];
    expect(restoreConversation(list, 'paper')).toBe('welcome');
    expect(restoreConversation(list.slice(1), 'paper')).toBeUndefined();
  });
  it('ships research prompts rather than workplace actions', () => {
    expect(defaultStarters).toHaveLength(3);
    expect(defaultStarters[0]!.prompt).toContain('constraints first');
  });
  it('refreshes conversation previews from actual Coresearch events', () => {
    expect(
      invalidationsFor('lab', {
        type: 'coresearch.reply',
        workspace_id: 'lab',
        card_id: null,
        payload: { project_id: 'private-project' },
      } as never),
    ).toContainEqual(keys.coresearchConversations('lab'));
  });
});

describe('stripChatTitle', () => {
  it('removes the trailing chat-title block the way the stored reply does', () => {
    expect(stripChatTitle('Hi Diego.\n\n```chat-title\nGetting started\n```\n')).toBe('Hi Diego.');
    expect(stripChatTitle('```chat-title\nOnly a title\n```')).toBe('(no reply)');
    expect(stripChatTitle('Use:\n```chat-title\nx\n```\nthen more')).toBe(
      'Use:\n```chat-title\nx\n```\nthen more',
    );
    expect(stripChatTitle('  Plain reply  ')).toBe('  Plain reply  ');
  });
});
describe('quoting an agent reply into the message', () => {
  it('quotes each line, labels the kind and adds the comment', () => {
    expect(
      composeQuotes(
        [
          {
            kind: 'challenge',
            passage: '  The effect is large.\n\nn = 12  ',
            comment: ' Too small. ',
          },
          { kind: 'ask', passage: 'p < 0.05', comment: '' },
        ],
        '',
      ),
    ).toBe(
      '> The effect is large.\n>\n> n = 12\n\nChallenge: Too small.\n\n> p < 0.05\n\nQuestion',
    );
  });
  it('puts the quotes before what the researcher typed', () => {
    expect(composeQuotes([{ kind: 'ask', passage: 'x', comment: 'Why?' }], 'Also this.\n')).toBe(
      '> x\n\nQuestion: Why?\n\nAlso this.',
    );
    expect(composeQuotes([], ' Plain. ')).toBe('Plain.');
  });
});
