// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import { allOf, card, closeLab, members, openLab, refuse, settle } from '../../../../../tests/lab';

afterEach(closeLab);

const owners = () =>
  allOf('[data-card]').map((el) => {
    const meta = (el.querySelector('.card-metadata')?.textContent ?? '').replace(/\s+/g, ' ').trim();
    return el.dataset.card + ':' + meta;
  });

it('does not call an owner a former member before the members are known', async () => {
  let release!: () => void;
  const gate = new Promise<void>((resolve) => (release = resolve));
  await openLab('/studies', {
    'GET /api/cards': [card(), card({ id: 'c2', number: 2, owner_id: 'u2' })],
    'GET /api/workspaces/w1/members': async () => {
      await gate;
      return members;
    },
  });
  await settle();
  expect(owners().join(' ')).not.toContain('Former member');
  release();
  await settle();
  // Only the owner names matter here; the "Updated … ago" suffix depends on today's date.
  expect(owners().map((o) => o.replace(/Updated .*$/, ''))).toEqual(['c2:Ben', 'c1:Ada']);
});

it('does not call an owner a former member when the members cannot be read', async () => {
  await openLab('/studies', {
    'GET /api/cards': [card()],
    'GET /api/workspaces/w1/members': refuse(500, 'boom'),
  });
  await settle(40);
  expect(owners().join(' ')).not.toContain('Former member');
});

it('still names an owner who is no longer a member', async () => {
  await openLab('/studies', {
    'GET /api/cards': [card({ owner_id: 'gone' })],
  });
  await settle();
  expect(owners().join(' ')).toContain('Former member');
});
