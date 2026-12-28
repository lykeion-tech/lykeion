// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import {
  allOf,
  button,
  card,
  closeLab,
  fill,
  key,
  one,
  openLab,
  page,
  press,
  project,
  settle,
} from '../../../../../tests/lab';

afterEach(closeLab);
const tabs = () => allOf('[aria-label="Workspace tabs"] [role="tab"]');
const names = () => tabs().map((t) => t.getAttribute('aria-label'));
const chord = (name: string, more: KeyboardEventInit = { metaKey: true }) =>
  key(document.body, name, more);
const current = () =>
  tabs()
    .find((t) => t.getAttribute('aria-selected') === 'true')
    ?.getAttribute('aria-label');

it('opens, walks and closes tabs, each remembering where it was', async () => {
  const { router } = await openLab('/projects', { 'GET /api/researches': [project()] });
  expect(names()).toEqual(['Projects']);
  await chord('t');
  expect(tabs()).toHaveLength(2);
  await router.push('/teams');
  await settle();
  expect(current()).toBe('Teams');
  await key(tabs()[1]!, 'ArrowRight');
  expect(router.currentRoute.value.path).toBe('/projects');
  await chord('Tab', { ctrlKey: true });
  expect(router.currentRoute.value.path).toBe('/teams');
  await router.push('/agents');
  await settle();
  await press('Go back');
  expect(router.currentRoute.value.path).toBe('/teams');
  await chord(']');
  expect(router.currentRoute.value.path).toBe('/agents');
  await chord('w');
  expect(names()).toEqual(['Projects']);
  await chord('w');
  expect(names()).toEqual(['Projects']);
});

it('pins a tab so it cannot be closed, and closes the others', async () => {
  await openLab('/projects');
  await press('New tab');
  await press('New tab');
  expect(tabs()).toHaveLength(3);
  await key(tabs()[0]!, 'F10', { shiftKey: true });
  await press(one('[role="menuitem"]', 'Pin tab'));
  expect(names()[0]).toBe('Projects · pinned');
  await key(tabs()[0]!, 'F10', { shiftKey: true });
  expect(one<HTMLButtonElement>('[role="menuitem"]', 'Close tab').disabled).toBe(true);
  await key(document.activeElement as HTMLElement, 'ArrowDown');
  await key(document.activeElement as HTMLElement, 'Escape');
  expect(allOf('[aria-label="Tab actions"]')).toHaveLength(0);
  tabs()[1]!
    .closest('.workspace-tab')!
    .dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }));
  await settle();
  await press(one('[role="menuitem"]', 'Close other tabs'));
  expect(tabs()).toHaveLength(2);
});

it('reorders tabs by dragging', async () => {
  const { router } = await openLab('/projects');
  await press('New tab');
  await router.push('/teams');
  await settle();
  expect(names()).toEqual(['Projects', 'Teams']);
  const [first, second] = allOf('.workspace-tab');
  second!.dispatchEvent(new Event('dragstart', { bubbles: true }));
  first!.dispatchEvent(new Event('drop', { bubbles: true }));
  await settle();
  expect(names()).toEqual(['Teams', 'Projects']);
});

it('finds a study from the palette and opens it with the keyboard', async () => {
  const { router } = await openLab('/projects', {
    'GET /api/cards': [
      card(),
      card({ id: 'c2', number: 2, title: 'Colour vision', question: 'Why?' }),
    ],
    'GET /api/cards/c2': card({ id: 'c2', number: 2, title: 'Colour vision' }),
  });
  await chord('k');
  const box = one<HTMLInputElement>('[role="combobox"]', /search/i);
  await fill(box, 'colour');
  expect(allOf('#palette-results [role="option"]')[0]!.textContent).toContain('Colour');
  expect(one('.palette-match').textContent?.toLowerCase()).toBe('colour');
  await key(box, 'Enter');
  expect(router.currentRoute.value.path).toMatch(/studies\/c2$/);
  await chord('k');
  await fill(one('[role="combobox"]', /search/i), 'zzzz');
  expect(page()).toContain('No matching results');
});

it('folds the sidebar away and brings it back', async () => {
  await openLab('/projects');
  const toggle = button(/Toggle left sidebar/);
  const before = document.querySelector('#app')!.innerHTML.length;
  await press(toggle);
  expect(document.querySelector('#app')!.innerHTML.length).not.toBe(before);
  await press(button(/Toggle left sidebar/));
  expect(allOf('nav a, nav button', /Teams/).length).toBeGreaterThan(0);
});
