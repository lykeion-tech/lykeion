// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import {
  agent,
  card,
  closeLab,
  field,
  fill,
  one,
  openLab,
  press,
  sent,
} from '../../../../../tests/lab';

afterEach(closeLab);

it('limits the new study title to 200 characters', async () => {
  await openLab('/studies', {
    'GET /api/agents': [agent()],
    'POST /api/cards': card(),
  });
  await press(one('button', /^New( ?C)?$/));
  const input = field('Study title') as HTMLInputElement;
  expect(input.getAttribute('maxlength')).toBe('200');
  expect(input.required).toBe(false);

  await fill('Study title', 'é'.repeat(200));
  await fill('Describe your study', 'Does sleep help?');
  await press(one('.assignee-pill'));
  await press(one('.assignee-menu [role="menuitem"]', /Reader$/));
  await press(one<HTMLButtonElement>('.study-composer button[type="submit"]'));
  expect(sent('POST', '/api/cards')[0]!.body).toMatchObject({ title: 'é'.repeat(200) });
});
