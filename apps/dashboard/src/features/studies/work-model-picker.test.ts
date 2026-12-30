// @vitest-environment happy-dom
import { afterEach, expect, it } from 'vitest';
import {
  agent,
  allOf,
  answer,
  button,
  closeLab,
  field,
  fill,
  hasButton,
  key,
  me,
  one,
  openLab,
  page,
  press,
  refuse,
  runtime,
  team,
} from '../../../../../tests/lab';

afterEach(closeLab);
const deepseek = {
  value: 'openrouter/deepseek/deepseek-v4.1-flash',
  label: 'OpenRouter/DeepSeek V4.1 Flash',
};
const pickle = { value: 'opencode/big-pickle', label: 'OpenCode Zen/Big Pickle' };
const openCode = (more = {}) =>
  runtime({ id: 'r2', harness: 'opencode', models: [deepseek, pickle], ...more });
const model = (name: string) => ({
  models: [{ value: `openrouter/acme/${name}`, label: `OpenRouter/${name}` }],
});

const open = async (runtimes: unknown, more = {}) => {
  const lab = await openLab('/studies', {
    'GET /api/runtimes': runtimes,
    'GET /api/teams': [team({ source: 'shipped', added: false })],
    'GET /api/agents': [agent()],
    ...more,
  });
  await press(one('button', /^New( ?C)?$/));
  await fill('Describe your study', 'Does sleep help?');
  await press(pill());
  return lab;
};
const pill = () => one<HTMLButtonElement>('.model-pill', /^Work model:/);
const label = (el: HTMLElement) => el.getAttribute('aria-label');
const menu = () => one('.work-model-menu');
const listed = () => allOf('.model-browser-name').map((n) => n.textContent);
const choose = (name: string) =>
  press(one('.model-browser [role="option"]', new RegExp(`^${name}`)));
const assign = async (name: RegExp) => {
  await press(one('.assignee-pill'));
  await press(one('.assignee-menu [role="menuitem"]', name));
};

it('lists only OpenRouter models from my own healthy computers', async () => {
  await open([
    openCode(),
    openCode({ id: 'r3', daemon_id: 'd3' }),
    openCode({ id: 'r4', owner_id: 'u2', ...model('Colleague') }),
    openCode({ id: 'r5', status: 'offline', ...model('Offline') }),
    openCode({ id: 'r6', unhealthy_reason: 'Out of date', ...model('Unhealthy') }),
    openCode({ id: 'r7', harness: 'hermes', ...model('Hermes') }),
  ]);
  expect(listed()).toEqual(["Agents' own models", 'DeepSeek V4.1 Flash']);
});

it('opens on its search, and gives the focus back when it closes', async () => {
  await open([openCode()]);
  expect(label(pill())).toBe("Work model: Agents' own models");
  expect(pill().getAttribute('aria-expanded')).toBe('true');
  expect(document.activeElement).toBe(field('Search models'));
  await key(field('Search models'), 'Escape');
  expect(allOf('.work-model-menu')).toHaveLength(0);
  expect(document.activeElement).toBe(pill());
  expect(allOf('.study-composer')).toHaveLength(1);
  await press(pill());
  await choose('DeepSeek');
  expect(allOf('.work-model-menu')).toHaveLength(0);
  expect(document.activeElement).toBe(pill());
  expect(label(pill())).toBe('Work model: DeepSeek V4.1 Flash');
  expect(pill().title).toBe('DeepSeek V4.1 Flash');
});

it('says who pays once a model is picked', async () => {
  await open([openCode()]);
  expect(page()).not.toContain('with your OpenRouter key');
  await choose('DeepSeek');
  const withTeam =
    'The leader and members run on your computer with your OpenRouter key. The auditor keeps its own model.';
  expect(page()).toContain(withTeam);
  await assign(/^All built-in Teams/);
  expect(page()).toContain(withTeam);
  await assign(/Reader$/);
  expect(page()).toContain('The agent runs on your computer with your OpenRouter key.');
  expect(page()).not.toContain('auditor');
  await press(pill());
  await choose("Agents' own models");
  expect(page()).not.toContain('with your OpenRouter key');
});

it('offers the key without losing the form', async () => {
  await open([openCode({ models: [pickle] })]);
  await press('Add an OpenRouter key…');
  expect(field('OpenRouter key')).toBeTruthy();
  await press('Cancel');
  expect(allOf('dialog', 'Add an OpenRouter key')).toHaveLength(0);
  expect(field('Describe your study').value).toBe('Does sleep help?');
  expect(document.activeElement).toBe(pill());
});

it('says models are on their way after the key is saved', async () => {
  await open([openCode({ models: [pickle] })], {
    'GET /api/me': { ...me, openrouter_key_set: true },
  });
  expect(menu().textContent).toContain('OpenRouter models appear here within a minute or two.');
  expect(hasButton('Add an OpenRouter key…')).toBe(false);
});

it('promises no models when the server says nothing of a key', async () => {
  await open([openCode({ models: [pickle] })], {
    'GET /api/me': { ...me, openrouter_key_set: undefined },
  });
  expect(menu().textContent!.trim()).toBe('OpenCode lists no OpenRouter models.');
});

it('asks for OpenCode when none is online', async () => {
  const { router } = await open([runtime(), openCode({ status: 'offline' })]);
  const link = one<HTMLAnchorElement>('a', 'Connect OpenCode on one of your computers');
  expect(link.getAttribute('href')).toBe('#/machines');
  await press(link);
  expect(router.currentRoute.value.path).toBe('/machines');
  expect(allOf('.study-composer')).toHaveLength(0);
});

it('does not ask for OpenCode when the computers could not be read', async () => {
  await open(refuse(500, 'Down'));
  expect(menu().textContent).toContain('Could not load your computers.');
  expect(allOf('a', /^Connect OpenCode/)).toHaveLength(0);
});

it('can still be cleared when its computer goes away', async () => {
  const { queryClient } = await open([openCode()]);
  await choose('DeepSeek');
  answer({ 'GET /api/runtimes': [] });
  await queryClient.invalidateQueries();
  await press(pill());
  expect(menu().textContent).toContain('Connect OpenCode on one of your computers');
  expect(listed()).toHaveLength(2);
  await choose("Agents' own models");
  expect(label(button(/^Work model:/))).toBe("Work model: Agents' own models");
});
