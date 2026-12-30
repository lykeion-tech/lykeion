import { selectPicker } from './select-picker';
import { expect, test, type Locator, type Page } from './test';
import { labWorkspace } from './lab';

// The lab's own daemon answers from the agent files uilab_test.go writes.
const artifacts = 'test-results/ui-lab/agents';
const COMPUTER = { label: 'lab-mac · Claude Code' };

async function openImport(page: Page) {
  const ws = await labWorkspace(page.request);
  await page.addInitScript((id) => localStorage.setItem('lykeion.workspace', id), ws);
  await page.goto('/#/agents');
  await page.getByRole('button', { name: 'New agent', exact: true }).click();
  await page.getByRole('menuitem', { name: /^Import agent/ }).click();
  const dialog = page.getByRole('dialog', { name: 'Import Agent', exact: true });
  await expect(dialog).toBeVisible();
  return { dialog, headers: { 'X-Workspace-ID': ws } };
}
const from = (page: Page) => page.getByRole('combobox', { name: 'Import from', exact: true });

test('imports an agent found on a computer, with its skills', async ({ page }) => {
  const { dialog, headers } = await openImport(page);
  const left = async (item: Locator) => (await item.boundingBox())!.x;
  const edge = await left(dialog.getByText('or', { exact: true }));
  expect(await left(from(page))).toBeCloseTo(edge, 0);
  expect(await left(dialog.getByRole('button', { name: 'Choose an agent file' }))).toBeCloseTo(
    edge,
    0,
  );
  const width = async () => (await dialog.boundingBox())!.width;
  expect(await width()).toBe(320);
  expect(await dialog.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
  await selectPicker(from(page), COMPUTER);
  await expect.poll(width).toBeGreaterThan(400);
  await expect(dialog.getByText('~/.claude/agents/scout.md')).toBeVisible();
  await expect(dialog.getByRole('radio', { name: /^broken\.md/ })).toBeDisabled();
  await page.screenshot({ path: `${artifacts}/agent-import-list.png` });
  await dialog.getByRole('radio', { name: /^scout/ }).check();
  await dialog.getByRole('button', { name: 'Continue' }).click();

  await expect(dialog.getByText('From Claude Code: ~/.claude/agents/scout.md')).toBeVisible();
  await expect(dialog.getByText('To set up again: notion.')).toBeVisible();
  await expect(dialog.getByText('Not imported: tools.')).toBeVisible();
  await expect(dialog.getByRole('checkbox', { name: /^agent-method/ })).toBeChecked();
  const shared = dialog.getByText('Everyone in this lab will be able to see these skills.');
  await expect(shared).toHaveCount(0);
  await dialog.getByRole('radio', { name: /^Private/ }).check();
  await expect(shared).toBeVisible();
  await page.screenshot({ path: `${artifacts}/agent-import-form.png` });

  const name = `Scout ${Date.now()}`;
  await dialog.getByRole('textbox', { name: 'Agent name' }).fill(name);
  await dialog.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(dialog.getByText('Choose a stage, or No stage.')).toBeVisible();
  await dialog.getByRole('button', { name: /^Stage:/ }).click();
  await dialog.getByRole('option', { name: 'Grounding', exact: true }).click();
  await dialog.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(page).toHaveURL(/#\/agents\/[0-9a-f-]{36}$/);
  await expect(page.getByRole('heading', { name, exact: true })).toBeVisible();

  const id = page.url().split('/').at(-1)!;
  const agent = await (await page.request.get(`/api/agents/${id}`, { headers })).json();
  expect(agent).toMatchObject({
    name,
    description: 'Reads papers.',
    instructions: 'Read closely.',
    harness: 'claude',
    stage: 'grounding',
    visibility: 'private',
  });
  const chosen = await (await page.request.get(`/api/agents/${id}/customize`, { headers })).json();
  expect(chosen.skills.sort()).toEqual(['aeon', 'agent-method']);
});

test('imports a chosen file without a computer, by keyboard in a narrow window', async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 800 });
  await page.route('**/api/runtimes', (route) => route.fulfill({ json: [] }));
  const ws = await labWorkspace(page.request);
  await page.addInitScript((id) => localStorage.setItem('lykeion.workspace', id), ws);
  await page.goto('/#/agents');
  await page.getByRole('button', { name: 'Toggle left sidebar', exact: true }).click();
  await page.getByRole('button', { name: 'New agent', exact: true }).press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  const item = page.getByRole('menuitem', { name: /^Import agent/ });
  await expect(item).toBeFocused();
  const box = (await item.boundingBox())!;
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(390);
  await page.screenshot({ path: `${artifacts}/new-agent-menu-390.png` });
  await page.keyboard.press('Enter');

  const dialog = page.getByRole('dialog', { name: 'Import Agent', exact: true });
  await expect(dialog.getByText('Connect a computer to find its agents.')).toBeVisible();
  const choosing = page.waitForEvent('filechooser');
  await dialog.getByRole('button', { name: 'Choose an agent file' }).press('Enter');
  const name = `Judge ${Date.now()}`;
  await (
    await choosing
  ).setFiles({
    name: 'judge.toml',
    mimeType: 'application/toml',
    buffer: Buffer.from(
      `name = "${name}"\ndeveloper_instructions = "Judge fairly."\nmodel = "gpt-5.6-codex"\n`,
    ),
  });
  await expect(dialog.getByText('judge.toml')).toBeVisible();
  await dialog.getByRole('button', { name: 'Continue' }).press('Enter');
  await expect(dialog.getByText('From Codex: judge.toml')).toBeVisible();
  await expect(dialog.getByText(/^Codex is not connected on your computer/)).toBeVisible();
  await expect(dialog.getByText(/^This agent used gpt-5.6-codex/)).toBeVisible();
  expect(await dialog.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
  await page.screenshot({ path: `${artifacts}/agent-import-390.png` });
  // Not on "Choose another agent", where a second Enter would go back.
  await expect(dialog.getByLabel('Agent name')).toBeFocused();
  await expect(dialog.getByRole('button', { name: 'Create', exact: true })).toBeEnabled();
  await dialog.getByRole('button', { name: 'Create', exact: true }).press('Enter');
  const stage = dialog.getByRole('button', { name: 'Stage: Choose a stage' });
  await expect(stage).toBeFocused();
  await page.keyboard.press('Enter');
  await page.keyboard.press('End');
  await page.keyboard.press('Enter');
  await dialog.getByRole('button', { name: 'Create', exact: true }).press('Enter');
  await expect(page).toHaveURL(/#\/agents\/[0-9a-f-]{36}$/);
});

test('asks for an update when Lykeion on the computer is older', async ({ page }) => {
  await page.route('**/api/runtimes', async (route) => {
    const runtimes = (await (await route.fetch()).json()) as object[];
    await route.fulfill({ json: runtimes.map((r) => ({ ...r, agent_import: false })) });
  });
  const { dialog } = await openImport(page);
  await selectPicker(from(page), COMPUTER);
  await expect(
    dialog.getByText('Update Lykeion on this computer to find its agents.'),
  ).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Choose an agent file' })).toBeEnabled();
});
