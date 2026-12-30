import { expect, test, type Page } from './test';
import { LAB, labFixture, labPack } from './lab';

const artifacts = 'test-results/ui-lab/agents';

// Seeds a study the agent works in the fixture's workspace, as an Autoresearch
// would open one; a researcher's studies are always worked by Teams.
async function assignNewStudy(page: Page, headers: Record<string, string>, agentId: string) {
  const res = await page.request.post(`${LAB}/lab/idle-study`, {
    headers,
    data: { question: `Assigned study ${Date.now()}?`, agent_id: agentId },
  });
  expect(res.status()).toBe(201);
  return ((await res.json()) as { id: string }).id;
}

async function inFixture(page: Page) {
  const f = await labFixture(page.request);
  await page.addInitScript((ws) => localStorage.setItem('lykeion.workspace', ws), f.workspace_id);
  return { f, headers: { 'X-Workspace-ID': f.workspace_id } };
}

test('the Agents list filters Mine, All and Archived through one compact Filter button', async ({
  page,
}) => {
  const { headers } = await inFixture(page);
  const post = async (data: object) =>
    (
      await page.request.post('/api/agents', {
        headers,
        data: { stage: 'experimentation', ...data },
      })
    ).json();
  await post({
    name: 'Evidence curator',
    harness: 'claude',
    description: 'Keeps sources traceable',
  });
  await post({ name: 'Private reviewer', harness: 'codex', visibility: 'private' });
  const retired = await post({ name: 'Retired analyst', harness: 'claude' });
  await page.request.post(`/api/agents/${retired.id}/archive`, { headers });

  await page.goto('/#/agents');
  await expect(page.locator('#page-header-count')).toBeEmpty();
  const filter = page.getByRole('button', { name: 'Filter', exact: true });
  await expect(filter).toBeVisible();
  const sort = page.getByRole('button', { name: 'Last updated', exact: true });
  expect((await filter.boundingBox())!.height).toBe((await sort.boundingBox())!.height);
  for (const property of [
    'padding-left',
    'padding-right',
    'font-size',
    'font-weight',
    'border-radius',
  ]) {
    await expect(filter).toHaveCSS(
      property,
      await sort.evaluate((el, p) => getComputedStyle(el).getPropertyValue(p), property),
    );
  }
  await expect(filter.locator('svg')).toHaveClass(/lucide-funnel/);
  await expect(page.locator('.agent-tabs')).toHaveCount(0);
  await filter.click();
  const menu = page.getByRole('menu', { name: 'Filter agents' });
  await expect(menu.getByRole('menuitemradio', { name: 'Mine 3' })).toHaveAttribute(
    'aria-checked',
    'true',
  );
  await expect(menu.getByRole('menuitemradio', { name: 'All 3' })).toBeVisible();
  await expect(menu.getByRole('menuitemradio', { name: 'Archived 1' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(menu).toHaveCount(0);
  await expect(filter).toBeFocused();
  const table = page.getByRole('table', { name: 'Agents' });
  const curatorRow = table.getByRole('row').filter({ hasText: 'Evidence curator' });
  await expect(curatorRow).toContainText('Keeps sources traceable');
  await expect(curatorRow).toContainText('Claude Code');
  await expect(curatorRow).toContainText('You');
  await expect(curatorRow.getByRole('cell')).toHaveCount(5);
  const privateRow = table.getByRole('row').filter({ hasText: 'Private reviewer' });
  await expect(privateRow).toContainText('Codex');
  await expect(privateRow.getByRole('cell')).toHaveCount(5);
  await expect(table.getByRole('columnheader')).toHaveText([
    'Name',
    'Owner',
    'Stage',
    'Harness',
    'Last updated',
  ]);
  await expect(table.getByRole('columnheader', { name: 'Studies', exact: true })).toHaveCount(0);
  await expect(table.getByRole('row').filter({ hasText: 'Retired analyst' })).toHaveCount(0);
  await page.screenshot({ path: `${artifacts}/agents-list.png` });

  await page.getByRole('textbox', { name: 'Search agents' }).fill('traceable');
  await expect(table.getByRole('row')).toHaveCount(2);
  await page.getByRole('textbox', { name: 'Search agents' }).fill('');
  await filter.click();
  await menu.getByRole('menuitemradio', { name: 'Archived 1' }).click();
  await expect(menu).toHaveCount(0);
  await expect(filter).toBeFocused();
  await expect(table.getByRole('row').filter({ hasText: 'Retired analyst' })).toBeVisible();
  await expect(table.getByRole('row').filter({ hasText: 'Evidence curator' })).toHaveCount(0);
  await expect(table.getByRole('row')).toHaveCount(2);
  await filter.press('ArrowDown');
  await page.keyboard.press('Home');
  await expect(menu.getByRole('menuitemradio', { name: 'Mine 3' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(menu).toHaveCount(0);
  await expect(table.getByRole('row').filter({ hasText: 'Retired analyst' })).toHaveCount(0);
  await filter.click();
  await page.getByRole('textbox', { name: 'Search agents' }).click();
  await expect(menu).toHaveCount(0);
});

test('New agent opens the Create Agent form, and /agents/new opens it directly', async ({
  page,
}) => {
  await page.addInitScript(() =>
    localStorage.setItem('lykeion.preferences', JSON.stringify({ theme: 'dawn' })),
  );
  await inFixture(page);
  await page.goto('/#/agents');
  await page.getByRole('button', { name: 'New agent', exact: true }).click();
  await page.getByRole('menuitem', { name: /^Create agent/ }).click();
  const dialog = page.getByRole('dialog', { name: 'Create Agent', exact: true });
  const name = dialog.getByRole('textbox', { name: 'Agent name', exact: true });
  await expect(name).toBeVisible();
  const model = dialog.getByRole('button', { name: /^Model:/ });
  expect((await model.boundingBox())!.width).toBeLessThan((await name.boundingBox())!.width * 0.75);
  const colors = [];
  for (const label of ['Stage', 'Harness', 'Model']) {
    const picker = dialog.getByRole('button', { name: new RegExp(`^${label}:`) });
    const trigger = await picker.evaluate((el) => getComputedStyle(el).backgroundColor);
    await picker.click();
    const menu = dialog.getByRole('listbox', { name: `${label} options` });
    const selected = menu.getByRole('option', { selected: true });
    colors.push({
      trigger,
      menu: await menu.evaluate((el) => getComputedStyle(el).backgroundColor),
      selected: await selected.evaluate((el) => getComputedStyle(el).backgroundColor),
      check: await selected.locator('svg path').evaluate((el) => getComputedStyle(el).stroke),
    });
    await selected.click();
  }
  expect(colors[0]).toEqual(colors[1]);
  expect(colors[0]).toEqual(colors[2]);
  const stage = dialog.getByRole('button', { name: 'Stage: Grounding' });
  await stage.click();
  const stageOptions = dialog.getByRole('listbox', { name: 'Stage options' });
  await expect(stageOptions).toHaveCSS('width', '200px');
  await dialog.getByRole('option', { name: 'Validation', exact: true }).click();
  await expect(dialog.getByRole('button', { name: 'Stage: Validation' })).toBeVisible();
  await page.screenshot({ path: `${artifacts}/agent-create.png` });
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page).toHaveURL(/#\/agents$/);
  await page.goto('/#/agents/new');
  await expect(dialog).toBeVisible();
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(page).toHaveURL(/#\/agents$/);
});

for (const theme of ['ash', 'midnight', 'dawn', 'pale']) {
  test(`${theme}: Skills and Connectors have the background of the other fields`, async ({
    page,
  }) => {
    await page.addInitScript(
      (theme) => localStorage.setItem('lykeion.preferences', JSON.stringify({ theme })),
      theme,
    );
    await inFixture(page);
    await page.goto('/#/agents/new');
    const dialog = page.getByRole('dialog', { name: 'Create Agent', exact: true });
    const field = await dialog
      .getByRole('button', { name: /^Harness:/ })
      .evaluate((el) => getComputedStyle(el).backgroundColor);
    for (const name of [/^Skills/, /^Connectors/]) {
      const choice = dialog.getByRole('button', { name });
      await expect(choice).toBeEnabled();
      await expect(choice).toHaveCSS('background-color', field);
    }
    await dialog.screenshot({ path: `${artifacts}/agent-create-${theme}.png` });
  });
}

test('creates an agent with the skills chosen in the form, also in a narrow window', async ({
  page,
}) => {
  await inFixture(page);
  await page.setViewportSize({ width: 390, height: 800 });
  await page.goto('/#/agents/new');
  const dialog = page.getByRole('dialog', { name: 'Create Agent', exact: true });
  await dialog.getByRole('textbox', { name: 'Agent name', exact: true }).fill('Skilled scout');
  await expect(dialog.getByRole('button', { name: 'Connectors All connectors' })).toBeVisible();
  await dialog.getByRole('button', { name: 'Skills None yet' }).click();
  await dialog.getByRole('searchbox', { name: 'Search skills' }).fill('aeon');
  await dialog.getByRole('checkbox', { name: 'aeon', exact: true }).check();
  await expect(dialog.getByRole('button', { name: 'Skills aeon' })).toBeVisible();
  expect(await dialog.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
  await page.screenshot({ path: `${artifacts}/agent-create-customize.png` });
  await dialog.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(page).toHaveURL(/#\/agents\/[0-9a-f-]{36}$/);
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.getByRole('tab', { name: /capabilities/i }).click();
  await page.getByRole('button', { name: 'Customize', exact: true }).click();
  await expect(page.getByRole('region', { name: 'Skills' }).getByText('aeon')).toBeVisible();
});

test('deletes an unused agent from its detail page', async ({ page }) => {
  const { headers } = await inFixture(page);
  const response = await page.request.post('/api/agents', {
    headers,
    data: { name: 'Agent to delete', stage: 'experimentation', harness: 'claude' },
  });
  expect(response.status()).toBe(201);
  const agent = await response.json();
  await page.goto('/#/agents/' + agent.id);
  await expect(page.getByRole('heading', { name: 'Agent to delete' })).toBeVisible();
  page.once('dialog', (dialog) => dialog.accept());
  await page.getByRole('button', { name: 'Delete agent' }).click();
  await expect(page).toHaveURL(/#\/agents$/);
  await expect(page.getByRole('row').filter({ hasText: 'Agent to delete' })).toHaveCount(0);
  expect((await page.request.get(`/api/agents/${agent.id}`, { headers })).status()).toBe(404);
});

test('starts a new study with the viewed agent selected', async ({ page }) => {
  const { headers } = await inFixture(page);
  const response = await page.request.post('/api/agents', {
    headers,
    data: { name: 'Study agent', stage: 'experimentation', harness: 'claude' },
  });
  expect(response.status()).toBe(201);
  const agent = await response.json();
  await page.goto('/#/agents/' + agent.id);
  await page.getByRole('button', { name: 'Start new' }).click();
  await page.getByRole('menuitem', { name: 'New study' }).click();
  await expect(page.getByRole('dialog')).toContainText('Study agent');
});

test('starts a new study with a Team copy, and explains Aristotle cannot take one', async ({
  page,
}) => {
  const { f, headers } = await inFixture(page);
  const team = await labPack(page.request, 'agent-study-team', f.workspace_id, {
    stage: 'grounding',
  });
  const added = await page.request.post(`/api/teams/${team.id}/add`, { headers });
  expect(added.status()).toBe(200);
  const copies = await added.json();
  const bootstrap = await page.request.post('/api/coresearch/bootstrap', { headers });
  expect(bootstrap.status()).toBe(200);
  const builtin = (await bootstrap.json()).agent;
  await page.goto('/#/agents/' + copies[0].id);
  await page.getByRole('button', { name: 'Start new' }).click();
  await page.getByRole('menuitem', { name: 'New study' }).click();
  await expect(
    page.getByRole('dialog').getByRole('button', { name: `Assignee: ${copies[0].name}` }),
  ).toBeVisible();
  await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click();

  await page.goto('/#/agents/' + builtin.id);
  await page.getByRole('button', { name: 'Start new' }).click();
  await page.getByRole('menuitem', { name: 'New study' }).click();
  const unavailable = page.getByRole('dialog', { name: 'Study unavailable' });
  await expect(unavailable).toContainText('Aristotle cannot be assigned to a study');
  await expect(unavailable.getByRole('button', { name: /^Assignee:/ })).toHaveCount(0);
  await unavailable.getByRole('button', { name: 'Got it' }).click();
  await expect(unavailable).toHaveCount(0);
});

test('the agent page shows its studies and edits instructions, profile and access', async ({
  page,
}) => {
  const { headers } = await inFixture(page);
  const meId = (await (await page.request.get('/api/me')).json()).id;
  await page.route('**/api/runtimes', (r) =>
    r.fulfill({
      json: [
        {
          id: 'own',
          owner_id: meId,
          harness: 'codex',
          status: 'online',
          models: [{ value: 'gpt-lab', label: 'GPT Lab' }],
        },
      ],
    }),
  );
  const agent = await (
    await page.request.post('/api/agents', {
      headers,
      data: {
        name: 'Methods reviewer',
        stage: 'experimentation',
        harness: 'claude',
        description: 'Reviews methods',
      },
    })
  ).json();
  const studyId = await assignNewStudy(page, headers, agent.id);
  const card = await (await page.request.get(`/api/cards/${studyId}`, { headers })).json();
  const read = async () => (await page.request.get(`/api/agents/${agent.id}`, { headers })).json();

  await page.goto('/#/agents/' + agent.id);
  await expect(page.getByRole('heading', { name: 'Methods reviewer', exact: true })).toBeVisible();
  await expect(page.getByRole('navigation', { name: 'Breadcrumb' })).toHaveCount(0);
  await expect(page.locator('.agent-inspector')).toContainText('Harness default');
  await expect(page.locator('.agent-inspector')).toContainText('Claude Code');
  await expect(page.locator('.agent-inspector')).toContainText('Workspace');
  await expect(page.locator('.agent-activity')).toContainText(card.title || card.question);
  await page.screenshot({ path: `${artifacts}/agent-overview.png` });

  await page.getByRole('tab', { name: 'Work' }).click();
  const column = card.flag === 'escalated' ? 'Blocked' : null;
  const group = page
    .locator('.agent-group')
    .filter({ has: page.locator('.agent-study', { hasText: card.title || card.question }) });
  await expect(group).toHaveCount(1);
  if (column) await expect(group.locator('.agent-group-head')).toContainText(column);
  await page.getByRole('textbox', { name: 'Search studies' }).fill('no study matches this');
  await expect(page.locator('.agent-study')).toHaveCount(0);
  await page.screenshot({ path: `${artifacts}/agent-work.png` });

  await page.getByRole('tab', { name: 'Capabilities' }).click();
  await page.getByRole('textbox', { name: 'Agent instructions' }).fill('Cite every source.');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect.poll(async () => (await read()).instructions).toBe('Cite every source.');
  await page.screenshot({ path: `${artifacts}/agent-capabilities.png` });

  await page.getByRole('tab', { name: 'Settings' }).click();
  await page.getByRole('textbox', { name: 'Agent name' }).fill('Methods lead');
  await page.getByRole('button', { name: /^Harness:/ }).click();
  await page
    .getByRole('listbox', { name: 'Harness options' })
    .getByRole('option', { name: 'Codex', exact: true })
    .click();
  await page.getByRole('button', { name: /^Model:/ }).click();
  await page
    .getByRole('listbox', { name: 'Models' })
    .getByRole('option', { name: 'GPT Lab', exact: true })
    .click();
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByRole('heading', { name: 'Methods lead', exact: true })).toBeVisible();
  const saved = await read();
  expect([saved.harness, saved.model]).toEqual(['codex', 'gpt-lab']);
  await page.screenshot({ path: `${artifacts}/agent-settings.png` });

  await page.getByRole('button', { name: 'Access' }).click();
  await page.getByRole('radio', { name: /Only me/ }).check();
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect.poll(async () => (await read()).visibility).toBe('private');
  await expect(page.locator('.agent-inspector')).toContainText('Personal');

  expect((await page.request.delete(`/api/cards/${studyId}`, { headers })).ok()).toBeTruthy();
  page.once('dialog', (d) => d.accept());
  await page.getByRole('button', { name: 'Delete agent' }).click();
  await expect(page).toHaveURL(/#\/agents$/);
  await expect(page.getByRole('row').filter({ hasText: 'Methods lead' })).toHaveCount(0);
});

test('supported backend selectors persist provider labels', async ({ page }) => {
  const { headers } = await inFixture(page);
  // The picker lists only providers an online machine of yours reported.
  const meId = (await (await page.request.get('/api/me')).json()).id;
  await page.route('**/api/runtimes', (r) =>
    r.fulfill({
      json: ['claude', 'codex'].map((harness) => ({
        id: harness,
        owner_id: meId,
        harness,
        status: 'online',
        models: [],
      })),
    }),
  );
  for (const [harness, label] of [
    ['claude', 'Claude Code'],
    ['codex', 'Codex'],
  ]) {
    await page.goto('/#/agents/new');
    const form = page.getByRole('dialog', { name: 'Create Agent', exact: true });
    await form.getByRole('button', { name: /^Harness:/ }).click();
    await expect(
      form.getByRole('listbox', { name: 'Harness options' }).getByRole('option'),
    ).toHaveCount(2);
    await form.getByRole('option', { name: label!, exact: true }).click();
    await form.getByRole('textbox', { name: 'Agent name', exact: true }).fill(`${label} task16`);
    await form.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(page.locator('.agent-inspector')).toContainText(label!);
    await page.getByRole('tab', { name: 'Settings', exact: true }).click();
    await expect(page.getByRole('button', { name: /^Harness:/ })).toHaveText(label!);
    const id = new URL(page.url().replace('#', '')).pathname.split('/').pop();
    const saved = await (await page.request.get(`/api/agents/${id}`, { headers })).json();
    expect(saved.harness).toBe(harness);
  }
});

test('the Agents list shows a built-in agent with the emoji icon it was given, as the new-study picker does', async ({
  page,
}) => {
  const { headers } = await inFixture(page);
  const made = await page.request.post('/api/agents', {
    headers,
    data: { name: 'Built-in icon check', harness: 'claude', stage: 'experimentation' },
  });
  expect(made.status()).toBe(201);
  const plain = await made.json();
  await page.route(/\/api\/agents(\?|$)/, async (route) => {
    if (route.request().method() !== 'GET') return route.fallback();
    const response = await route.fetch();
    const list = (await response.json()) as Array<Record<string, unknown>>;
    await route.fulfill({
      response,
      json: list.map((a) =>
        a.id === plain.id
          ? { ...a, source: 'built_in', built_in_key: 'icon-check', avatar_url: 'emoji:🦊' }
          : a,
      ),
    });
  });
  await page.goto('/#/agents');
  const row = page.getByRole('row', { name: /Built-in icon check/ });
  await expect(row.locator('.avatar .avatar-emoji')).toHaveText('🦊');
  await expect(row.locator('.avatar > svg')).toHaveCount(0);
  // A refetch in flight when the test ends must not reach the handler.
  await page.unrouteAll({ behavior: 'ignoreErrors' });
});

test('starts a chat or a proof from the viewed agent', async ({ page }) => {
  const { headers } = await inFixture(page);
  const create = async (name: string, stage: string) => {
    const response = await page.request.post('/api/agents', {
      headers,
      data: { name, stage, harness: 'claude' },
    });
    expect(response.status()).toBe(201);
    return response.json();
  };
  const reader = await create('Chat reader', 'grounding');
  await page.goto('/#/agents/' + reader.id);
  const start = page.getByRole('button', { name: 'Start new' });
  await start.click();
  await expect(page.getByRole('menuitem', { name: 'New study' })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('menu')).toHaveCount(0);
  await expect(start).toBeFocused();
  await start.click();
  await page.getByRole('menuitem', { name: 'New chat' }).click();
  await expect(page.getByRole('heading', { name: 'Chat with Chat reader' })).toBeVisible();

  const prover = await create('Lemma prover', 'proof');
  await page.goto('/#/agents/' + prover.id);
  await expect(start).toHaveCount(0);
  await page.getByRole('button', { name: 'New proof' }).click();
  await expect(
    page.getByRole('dialog').getByRole('button', { name: 'Assignee: Lemma prover' }),
  ).toBeVisible();
});
