// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import {
  allOf,
  answer,
  button,
  closeLab,
  field,
  fill,
  hasButton,
  key,
  one,
  page,
  press,
  project,
  refuse,
  sent,
  settle,
  show,
} from '../../../../../tests/lab';
import ConversationActions from './ConversationActions.vue';

afterEach(closeLab);
const chat = { id: 'v1', title: 'Naps', research_id: null };
const url = '/api/coresearch/conversations/v1';
const changed = vi.fn();
const open = (props = {}, answers = {}, path?: string) => {
  changed.mockClear();
  return show(
    ConversationActions,
    { conversation: chat, onChanged: changed, ...props },
    { 'GET /api/researches': [project(), project({ id: 'p2', name: 'Dreams' })], ...answers },
    path,
  );
};
const menu = () => button('Actions for Naps');
const items = () => allOf('[role="menuitem"]').map((el) => el.textContent!.trim());
const isOpen = () => menu().getAttribute('aria-expanded') === 'true';

it('renames a chat, and keeps the new name on screen when that fails', async () => {
  await open({}, { [`PATCH ${url}`]: refuse(500, 'Could not save.') });
  await press(menu());
  await press('Rename');
  expect(field('Chat title').value).toBe('Naps');
  await fill('Chat title', '   ');
  expect(button('Save').disabled).toBe(true);
  await fill('Chat title', ' Long naps ');
  await press('Save');
  expect(sent('PATCH', url)[0]!.body).toEqual({ title: 'Long naps' });
  expect(one('[role="alert"]').textContent).toBe('Could not save.');
  expect(field('Chat title').value).toContain('Long naps');
  expect(changed).not.toHaveBeenCalled();
  answer({ [`PATCH ${url}`]: undefined });
  await press('Save');
  expect(isOpen()).toBe(false);
  expect(changed).toHaveBeenCalledOnce();
});

it('moves a chat into a project, a new project, or out of its own', async () => {
  await open({ conversation: { ...chat, research_id: 'p1' } }, { [`PATCH ${url}`]: undefined });
  const pick = async () => {
    await press(menu());
    await press('Add to project');
  };
  await pick();
  expect(button('Memory').disabled).toBe(true);
  await fill('Search projects', 'dre');
  expect(hasButton('Memory')).toBe(false);
  await press('Dreams');
  await pick();
  await fill('Search projects', 'Sleep lab');
  expect(page()).toContain('No matching projects');
  await press('New project');
  expect(field('Project name').value).toBe('Sleep lab');
  await press('Create and add');
  await pick();
  await press('Remove from project');
  expect(sent('PATCH', url).map((r) => r.body)).toEqual([
    { research_id: 'p2' },
    { new_project_name: 'Sleep lab' },
    { research_id: null },
  ]);
});

it('can try again when the projects do not load', async () => {
  await open({}, { 'GET /api/researches': refuse(500, 'busy') });
  await press(menu());
  await press('Add to project');
  expect(page()).toContain('Could not load projects.');
  answer({ 'GET /api/researches': [project()] });
  await press('Retry');
  expect(hasButton('Memory')).toBe(true);
  await press('Back to chat actions');
  expect(items()).toEqual(['Rename', 'Add to project', 'Delete']);
});

it.each([
  [{}, ['Pin', 'Rename', 'Archive', 'Delete'], { pinned: true }, { archived: true }],
  [
    { pinned_at: 'x', archived_at: 'x' },
    ['Unpin', 'Rename', 'Unarchive', 'Delete'],
    { pinned: false },
    { archived: false },
  ],
])('pins and archives from a project', async (state, names, pinned, archived) => {
  await open(
    { conversation: { ...chat, ...state }, variant: 'project' },
    { [`PATCH ${url}`]: undefined },
  );
  await press(menu());
  expect(items()).toEqual(names);
  await press(names[0]!);
  await press(menu());
  await press(names[2]!);
  expect(sent('PATCH', url).map((r) => r.body)).toEqual([pinned, archived]);
});

it('deletes only when confirmed, then leaves the chat that is gone', async () => {
  const { router } = await open(
    {},
    { [`DELETE ${url}`]: refuse(500, 'Could not delete.') },
    '/coresearch/conversations/v1',
  );
  const confirm = vi.fn(() => false);
  vi.stubGlobal('confirm', confirm);
  await press(menu());
  await press('Delete');
  expect(confirm.mock.calls[0]).toEqual([
    'Delete “Naps” and its Coresearch files and paper? This cannot be undone.',
  ]);
  expect(sent('DELETE', url)).toHaveLength(0);
  confirm.mockReturnValue(true);
  await press('Delete');
  expect(one('[role="alert"]').textContent).toBe('Could not delete.');
  expect(router.currentRoute.value.path).toBe('/coresearch/conversations/v1');
  answer({ [`DELETE ${url}`]: undefined });
  await press('Delete');
  expect(router.currentRoute.value.path).toBe('/coresearch/new');
  expect(changed).toHaveBeenCalledOnce();
});

it('sends one change at a time and stays open until it is done', async () => {
  let done!: (value: unknown) => void;
  await open(
    { variant: 'project' },
    { [`PATCH ${url}`]: () => new Promise((resolve) => (done = resolve)) },
  );
  await press(menu());
  await press('Pin');
  expect(button('Archive').disabled).toBe(true);
  await press(menu());
  document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }));
  await key(one('[role="menu"]'), 'Escape');
  expect(isOpen()).toBe(true);
  done(undefined);
  await settle();
  expect(isOpen()).toBe(false);
  expect(sent('PATCH', url)).toHaveLength(1);
});

it('works by keyboard, and closes on Escape, Tab or a press elsewhere', async () => {
  await open();
  const focused = () => document.activeElement!.textContent!.trim();
  await key(menu(), 'ArrowUp');
  expect(focused()).toBe('Delete');
  const press1 = (name: string) => key(document.activeElement as HTMLElement, name);
  await press1('ArrowDown');
  expect(focused()).toBe('Rename');
  await press1('ArrowUp');
  expect(focused()).toBe('Delete');
  await press1('Home');
  expect(focused()).toBe('Rename');
  await press1('End');
  expect(focused()).toBe('Delete');
  await press1('Escape');
  expect(isOpen()).toBe(false);
  expect(document.activeElement).toBe(menu());
  await key(menu(), 'ArrowDown');
  await press1('Tab');
  expect(isOpen()).toBe(false);
  await press(menu());
  document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }));
  await settle();
  expect(isOpen()).toBe(false);
});
