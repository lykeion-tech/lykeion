import { readFileSync } from 'node:fs';
import { expect, test, type Page } from './test';
import { labFixture } from './lab';
import { installAristotleFixture } from './aristotle-fixture';

const artifacts = 'test-results/ui-lab/model-picker';
const catalog = JSON.parse(readFileSync('packages/model-catalog/catalog.json', 'utf8'));
// A list as long as OpenCode's with OpenRouter connected.
const models = Object.keys(catalog.providers.openrouter).map((id) => ({
  value: `openrouter/${id}`,
  label: `OpenRouter/${id.split('/')[1]}`,
}));

async function inside(page: Page, selector: string) {
  const box = (await page.locator(selector).boundingBox())!;
  const view = page.viewportSize()!;
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.y).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(view.width);
  expect(box.y + box.height).toBeLessThanOrEqual(view.height);
  // Nothing around the menu cuts it off.
  const edges = await page.locator(selector).evaluate((menu) => {
    const r = menu.getBoundingClientRect();
    return [r.left + 4, r.right - 4].map((x) =>
      menu.contains(document.elementFromPoint(x, r.top + r.height / 2)),
    );
  });
  expect(edges).toEqual([true, true]);
  expect(await page.locator(selector).evaluate((e) => e.scrollWidth - e.clientWidth)).toBe(0);
  return box;
}

for (const width of [1440, 390]) {
  test(`a long model list is searched in the Create Agent form at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const f = await labFixture(page.request);
    await page.addInitScript((ws) => localStorage.setItem('lykeion.workspace', ws), f.workspace_id);
    await page.route('**/api/runtimes', async (route) => {
      const response = await route.fetch();
      const runtimes = await response.json();
      await route.fulfill({
        json: runtimes.map((r: object) => ({
          ...r,
          status: 'online',
          unhealthy_reason: '',
          models,
        })),
      });
    });
    await page.goto('/#/agents/new');
    const form = page.getByRole('dialog', { name: 'Create Agent', exact: true });
    const field = form.getByRole('button', { name: /^Model:/ });
    await field.click();
    const search = form.getByRole('combobox', { name: 'Search models' });
    await expect(search).toBeFocused();
    await expect(form.getByText('List prices per million tokens')).toBeVisible();
    await inside(page, '.cli-menu--long');
    await page.screenshot({ path: `${artifacts}/form-${width}.png` });

    // The search field stays in view while the list scrolls under it.
    for (let i = 0; i < 40; i++) await search.press('ArrowDown');
    const active = form.locator('.model-browser-row.is-active');
    await expect(active).toBeInViewport({ ratio: 1 });
    const head = (await form.locator('.model-browser-head').boundingBox())!;
    const row = (await active.boundingBox())!;
    const foot = (await form.locator('.model-browser-foot').boundingBox())!;
    expect(row.y).toBeGreaterThanOrEqual(head.y + head.height - 1);
    expect(row.y + row.height).toBeLessThanOrEqual(foot.y + 1);
    await page.screenshot({ path: `${artifacts}/form-${width}-scrolled.png` });

    await form.getByRole('button', { name: 'Open-weight', exact: true }).click();
    await search.fill('claude');
    await expect(form.getByText('No open-weight model matches')).toBeVisible();
    await inside(page, '.cli-menu--long');
    await page.screenshot({ path: `${artifacts}/form-${width}-none.png` });
    await search.fill('glm 5.3');
    await search.press('Enter');
    await expect(page.locator('.model-browser')).toHaveCount(0);
    await expect(field).toBeFocused();
    await expect(form).toBeVisible();
    await expect(field).toHaveAccessibleName(/glm-5\.3/);
  });
}

test('the agent settings search the same list', async ({ page }) => {
  const f = await labFixture(page.request);
  await page.addInitScript((ws) => localStorage.setItem('lykeion.workspace', ws), f.workspace_id);
  await page.route('**/api/runtimes', async (route) => {
    const runtimes = await (await route.fetch()).json();
    await route.fulfill({
      json: runtimes.map((r: object) => ({ ...r, status: 'online', models })),
    });
  });
  const made = await page.request.post('/api/agents', {
    headers: { 'X-Workspace-ID': f.workspace_id },
    data: { name: `Picker ${Date.now()}`, harness: 'claude', stage: 'experimentation' },
  });
  expect(made.ok()).toBe(true);
  await page.goto(`/#/agents/${(await made.json()).id}`);
  await page.getByRole('tab', { name: 'Settings' }).click();
  await page.getByRole('button', { name: /^Model:/ }).click();
  await expect(page.getByRole('combobox', { name: 'Search models' })).toBeFocused();
  await inside(page, '.cli-menu--long');
  await page.screenshot({ path: `${artifacts}/settings.png` });
  await page.getByRole('combobox', { name: 'Search models' }).fill('glm 5.3');
  await page.keyboard.press('Enter');
  const field = page.getByRole('button', { name: /^Model:/ });
  await expect(field).toHaveAccessibleName(/glm-5\.3/);
  await field.click();
  await page.getByRole('option', { name: 'Default', exact: true }).click();
  await expect(field).toHaveAccessibleName('Model: Default');
});

test('the composer and the Aristotle window search the same list, in a dark theme', async ({
  page,
}) => {
  await page.addInitScript(() =>
    localStorage.setItem('lykeion.preferences', JSON.stringify({ theme: 'midnight' })),
  );
  await installAristotleFixture(page, true);
  await page.route('**/api/runtimes', (r) =>
    r.fulfill({
      json: [{ id: 'own', owner_id: 'me', harness: 'opencode', status: 'online', models }],
    }),
  );
  await page.goto('/#/coresearch/new');
  await page.getByRole('button', { name: /^CLI and model:/ }).click();
  await expect(page.getByRole('combobox', { name: 'Search models' })).toBeFocused();
  await inside(page, '.cli-menu--long');
  await page.screenshot({ path: `${artifacts}/composer.png` });
  await page.keyboard.press('Escape');

  await page.goto('/#/studies');
  await page.keyboard.press('Control+Shift+m');
  const menu = page.locator('.lab-window .menu');
  await menu.getByRole('combobox', { name: 'Search models' }).fill('glm 5.3');
  await expect(menu.getByRole('option', { name: /^glm-5\.3 / }).first()).toBeVisible();
  await inside(page, '.lab-window .menu');
  await expect(menu).toHaveCSS('opacity', '1');
  await page.screenshot({ path: `${artifacts}/aristotle.png` });
});
