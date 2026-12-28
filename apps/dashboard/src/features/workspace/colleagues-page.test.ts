// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import {
  allOf,
  answer,
  button,
  card,
  closeLab,
  field,
  fill,
  hasButton,
  members,
  one,
  openLab,
  page,
  press,
  refuse,
  sent,
  settle,
  workspace,
} from '../../../../../tests/lab';

afterEach(closeLab);
const as = (role: string) => ({ 'GET /api/workspaces': [{ ...workspace, role }] });
const invitation = {
  id: 'i1',
  email: 'cy@lab.test',
  role: 'admin',
  created_at: '2026-12-01T09:00:00Z',
};
const names = () =>
  allOf('.members tbody .colleague-name').map((el) => el.querySelector('b')!.textContent);
const alert = () => one('[role="alert"]').textContent!.replace(/\s+/g, ' ').trim();

it('finds colleagues by name, email and role', async () => {
  await openLab('/colleagues');
  expect(names()).toEqual(['Ada', 'Ben']);
  await fill('Search colleagues', 'BEN@');
  expect(names()).toEqual(['Ben']);
  await fill('Filter colleagues by role', 'owner');
  expect(names()).toEqual([]);
  expect(page()).toContain('No colleagues found.');
  await fill('Search colleagues', '');
  expect(names()).toEqual(['Ada']);
});

it('lets a member look but not change anything', async () => {
  await openLab('/colleagues', as('member'));
  expect(names()).toEqual(['Ada', 'Ben']);
  expect(hasButton('Invite')).toBe(false);
  expect(hasButton(/^Remove/)).toBe(false);
  expect(allOf('select', /^Role of/)).toHaveLength(0);
  expect(page()).not.toContain('Pending invitations');
  expect(sent('GET', '/api/workspaces/w1/invitations')).toHaveLength(0);
});

it('keeps an admin from making or changing an owner', async () => {
  await openLab('/colleagues', as('admin'));
  const options = (name: string) =>
    [...one<HTMLSelectElement>('select', `Role of ${name}`).options].map((o) => [
      o.value,
      o.disabled,
    ]);
  expect(options('Ben')).toEqual([
    ['admin', false],
    ['member', false],
  ]);
  expect(options('Ada')[0]).toEqual(['owner', true]);
});

it('changes a role only once the server agrees', async () => {
  let done!: (value: unknown) => void;
  await openLab('/colleagues', {
    'PATCH /api/workspaces/w1/members/u2': () => new Promise((resolve) => (done = resolve)),
  });
  const role = () => one<HTMLSelectElement>('select', 'Role of Ben');
  await fill(role(), 'admin');
  expect(sent('PATCH', '/api/workspaces/w1/members/u2')[0]!.body).toEqual({ role: 'admin' });
  expect(role().value).toBe('member');
  expect(role().disabled).toBe(true);
  answer({ 'GET /api/workspaces/w1/members': [members[0], { ...members[1], role: 'admin' }] });
  done(undefined);
  await settle();
  expect(role().value).toBe('admin');
  expect(role().disabled).toBe(false);

  answer({ 'PATCH /api/workspaces/w1/members/u2': refuse(403, 'Only an owner can do that.') });
  await fill(role(), 'member');
  expect(alert()).toBe('Only an owner can do that.');
  expect(role().value).toBe('admin');
});

it('removes a colleague only when confirmed, and says why it could not', async () => {
  await openLab('/colleagues', {
    'DELETE /api/workspaces/w1/members/u2': refuse(409, 'Ben still owns a study.'),
  });
  expect(hasButton('Remove Ada')).toBe(false);
  const confirm = vi.fn(() => false);
  vi.stubGlobal('confirm', confirm);
  await press('Remove Ben');
  expect(confirm).toHaveBeenCalledWith('Remove Ben from this workspace?');
  expect(sent('DELETE', '/api/workspaces/w1/members/u2')).toHaveLength(0);
  confirm.mockReturnValue(true);
  await press('Remove Ben');
  expect(alert()).toBe('Ben still owns a study.');
  expect(names()).toEqual(['Ada', 'Ben']);
  answer({
    'DELETE /api/workspaces/w1/members/u2': undefined,
    'GET /api/workspaces/w1/members': [members[0]],
  });
  await press('Remove Ben');
  expect(names()).toEqual(['Ada']);
  expect(allOf('[role="alert"]')).toHaveLength(0);
});

it('invites a colleague, and keeps the address when the invitation is refused', async () => {
  await openLab('/colleagues', {
    'POST /api/workspaces/w1/invitations': refuse(409, 'Already a member.'),
  });
  expect(page()).toContain('No pending invitations');
  await press('Invite');
  await fill('Email', ' cy@lab.test ');
  await fill(one('select', 'Role'), 'admin');
  await press('Send invitation');
  expect(sent('POST', '/api/workspaces/w1/invitations')[0]!.body).toEqual({
    email: 'cy@lab.test',
    role: 'admin',
  });
  expect(alert()).toBe('Already a member.');
  expect(field('Email').value).toContain('cy@lab.test');
  answer({
    'POST /api/workspaces/w1/invitations': undefined,
    'GET /api/workspaces/w1/invitations': [invitation],
  });
  await press('Send invitation');
  expect(allOf('input', 'Email')).toHaveLength(0);
  expect(one('table', 'Pending invitations').textContent).toMatch(/cy@lab\.test.*Admin/);

  answer({
    'DELETE /api/workspaces/w1/invitations/i1': undefined,
    'GET /api/workspaces/w1/invitations': [],
  });
  await press('Revoke');
  expect(sent('DELETE', '/api/workspaces/w1/invitations/i1')).toHaveLength(1);
  expect(page()).toContain('No pending invitations');
});

it.each([
  ['owner', 'See plans'],
  ['admin', 'Ask an owner to change the plan.'],
])('tells an %s what to do when the plan is full', async (role, way) => {
  await openLab('/colleagues', {
    ...as(role),
    'POST /api/workspaces/w1/invitations': refuse(402, 'Your plan is full.', { code: 'plan_full' }),
  });
  await press('Invite');
  await fill('Email', 'cy@lab.test');
  await press('Send invitation');
  expect(alert()).toBe(`Your plan is full. ${way}`);
});

it('shows one colleague: who they are, their studies by stage, and their access', async () => {
  const { router } = await openLab('/colleagues/u2', {
    'GET /api/workspaces/w1/members/u2/research-profile': { profile: null },
    'GET /api/cards': [
      card({ id: 'c1', number: 1, owner_id: 'u2', title: 'Naps' }),
      card({
        id: 'c2',
        number: 2,
        assignee_type: 'member',
        assignee_id: 'u2',
        title: 'Dreams',
        board_column: 'validation',
      }),
      card({ id: 'c3', number: 3, title: 'Not theirs' }),
    ],
    'PATCH /api/workspaces/w1/members/u2': refuse(403, 'Only an owner can do that.'),
  });
  expect(one('h1').textContent).toBe('Ben');
  expect(page()).toContain('2 visible studies');
  expect(page()).toContain('No research profile is published here.');
  await press(one('.colleague-tabs button', 'Studies'));
  const studies = () => allOf('.agent-study').map((el) => el.querySelector('span')!.textContent);
  expect(studies()).toEqual(['Naps', 'Dreams']);
  await fill('Search studies', 'dream');
  expect(studies()).toEqual(['Dreams']);
  const stage = button(/^Validation/);
  await press(stage);
  expect(stage.getAttribute('aria-expanded')).toBe('false');
  expect(studies()).toEqual([]);
  await press('Access');
  await fill('Role of Ben', 'admin');
  expect(alert()).toBe('Only an owner can do that.');
  await router.push('/colleagues/u1');
  await settle();
  await press('Access');
  // One colleague's refusal must not show under another's name.
  expect(one('select', 'Role of Ada')).toBeTruthy();
  expect(page()).not.toContain('Only an owner can do that.');
});

it('says when a colleague is not here, or could not be loaded', async () => {
  await openLab('/colleagues/u9');
  expect(page()).toContain('Colleague not found.');
  closeLab();
  await openLab('/colleagues/u2', {
    'GET /api/workspaces/w1/members': refuse(500, 'Database is busy'),
  });
  expect(alert()).toBe('Database is busy');
});
