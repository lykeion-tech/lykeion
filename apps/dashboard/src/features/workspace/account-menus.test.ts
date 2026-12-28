// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import {
  allOf,
  answer,
  button,
  closeLab,
  field,
  fill,
  key,
  LabSocket,
  one,
  openLab,
  page,
  press,
  refuse,
  sent,
  workspace,
} from '../../../../../tests/lab';
import { workspaceId } from '../../api/session';

afterEach(closeLab);
const item = (name: string | RegExp) => one('[role="menuitem"]', name);
const account = () => one('[aria-controls="workspace-menu"]');

it('walks the account menu with the keyboard and gives focus back', async () => {
  await openLab('/projects');
  await key(account(), 'ArrowUp');
  expect(page()).toContain('ada@lab.test');
  const items = allOf('#workspace-menu [role="menuitem"]');
  await key(items[0]!, 'End');
  expect(document.activeElement).toBe(items.at(-1));
  await key(items.at(-1)!, 'ArrowDown');
  expect(document.activeElement).toBe(items[0]);
  await key(items[0]!, 'Escape');
  expect(allOf('#workspace-menu')).toHaveLength(0);
  expect(document.activeElement).toBe(account());
});

it('switches workspace and asks for the new one’s data only', async () => {
  const other = { ...workspace, id: 'w2', name: 'Other Lab', slug: 'other' };
  const { router } = await openLab('/projects', {
    'GET /api/workspaces': [workspace, other],
    'GET /api/workspaces/w2': other,
    'GET /api/workspaces/w2/plan': { on: false },
    'GET /api/workspaces/w2/members': [],
    'GET /api/workspaces/w2/invitations': [],
  });
  await press(account());
  await press(item(/Other Lab/));
  expect(workspaceId.value).toBe('w2');
  expect(router.currentRoute.value.path).toBe('/studies');
  expect(sent('GET', '/api/cards').at(-1)!.workspace).toBe('w2');
});

it('sends feedback, keeping what was written when it fails', async () => {
  await openLab('/projects', { 'POST /api/feedback': refuse(500, 'down') });
  await press('Help');
  await press(item('Feedback'));
  expect(button('Send feedback').disabled).toBe(true);
  await fill('Feedback', ' The board is slow. ');
  await press('Send feedback');
  expect(one('[role="alert"]').textContent).toContain('could not be sent');
  expect(field('Feedback').value).toBe(' The board is slow. ');
  answer({ 'POST /api/feedback': undefined });
  await press('Send feedback');
  expect(sent('POST', '/api/feedback').at(-1)!.body).toEqual({ message: 'The board is slow.' });
  expect(page()).toContain('Feedback sent. Thank you.');
  await press('Dismiss notification');
  expect(page()).not.toContain('Feedback sent');
});

it('opens the documentation from the help menu', async () => {
  await openLab('/projects');
  const open = vi.spyOn(window, 'open').mockReturnValue(null);
  await press('Help');
  await key(one('#help-menu'), 'Escape');
  expect(allOf('#help-menu')).toHaveLength(0);
  await press('Help');
  await press(item(/Docs/));
  expect(open).toHaveBeenCalledWith(
    'https://app.lykeion.tech/docs/',
    '_blank',
    'noopener,noreferrer',
  );
});

it('offers a retry when the workspace cannot be loaded', async () => {
  await openLab('/projects', { 'GET /api/workspaces': refuse(500, 'Database is down') });
  expect(page()).toContain('Database is down');
  answer({ 'GET /api/workspaces': [workspace] });
  await press('Try again');
  expect(page()).not.toContain('Database is down');
  expect(LabSocket.all.length).toBeGreaterThan(0);
});

// Last: the page stays signed out from here.
it('signs out, or stays signed in when the server cannot be told', async () => {
  const { router } = await openLab('/projects', {
    'POST /auth/logout': refuse(500, 'down'),
  });
  await press(account());
  await press(item('Log out'));
  expect(page()).toContain('Could not reach the server to log out. Try again.');
  expect(router.currentRoute.value.path).toBe('/projects');
  answer({ 'POST /auth/logout': undefined, 'GET /api/me': refuse(401, 'signed out') });
  await press(item('Log out'));
  expect(router.currentRoute.value.path).toBe('/signin');
  expect(workspaceId.value).toBe('');
});
