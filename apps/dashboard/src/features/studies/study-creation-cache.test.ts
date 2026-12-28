// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import {
  agent,
  card,
  closeLab,
  fill,
  one,
  openLab,
  page,
  press,
  project,
  settle,
} from '../../../../../tests/lab';

afterEach(closeLab);

const submit = () => one<HTMLButtonElement>('.study-composer button[type="submit"]');
const assign = async (name: RegExp) => {
  await press(one('.assignee-pill'));
  await press(one('.assignee-menu [role="menuitem"]', name));
};

it('shows the first study when the study list still answers empty', async () => {
  let created = false;
  const study = card({
    id: 'c1',
    number: 1,
    title: 'First study',
    research_id: 'p1',
    assignee_type: 'agent',
    assignee_id: 'a1',
  });
  const { router, queryClient } = await openLab('/projects/p1', {
    'GET /api/researches': [project()],
    'GET /api/researches/p1': () => ({ ...project(), studies: created ? [study] : [] }),
    // The list read still answers empty after the study was created.
    'GET /api/cards': [],
    'GET /api/agents': [agent()],
    'POST /api/cards': () => {
      created = true;
      return study;
    },
  });
  queryClient.setDefaultOptions({ queries: { retry: false, staleTime: 30_000 } });
  expect(page()).toContain('Start a new study or add an existing one');
  await press(one('button', /^New study$/));
  await fill('Describe your study', 'Does sleep help?');
  await assign(/Reader$/);
  await press(submit());
  await settle(30);
  expect(page()).toContain('0/1');
  expect(page()).toContain('First study');
  expect(page()).not.toContain('Start a new study or add an existing one');
  await router.push('/studies');
  await settle(30);
  expect(page()).toContain('First study');
  expect(page()).not.toContain('No studies yet');
});

it('does not list the created study twice once the list read includes it', async () => {
  let created = false;
  const study = card({ id: 'c1', number: 1, title: 'First study', research_id: 'p1' });
  await openLab('/projects/p1', {
    'GET /api/researches': [project()],
    'GET /api/researches/p1': () => ({ ...project(), studies: created ? [study] : [] }),
    'GET /api/cards': () => (created ? [study] : []),
    'GET /api/agents': [agent()],
    'POST /api/cards': () => {
      created = true;
      return study;
    },
  });
  await press(one('button', /^New study$/));
  await fill('Describe your study', 'Does sleep help?');
  await assign(/Reader$/);
  await press(submit());
  await settle(30);
  expect(document.body.textContent!.split('First study').length - 1).toBe(1);
});
