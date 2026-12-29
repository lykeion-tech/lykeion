import { expect, test } from './test';
import { installAristotleFixture } from './aristotle-fixture';

test('opens the Coresearch sidebar on a narrow screen and lets the user dismiss it', async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await installAristotleFixture(page);
  await page.goto('/#/coresearch');
  const toggle = page.getByRole('button', { name: 'Toggle left sidebar' });
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await toggle.click();
  await expect(page.locator('.application')).toHaveClass(/sidebar-hidden/);
  const input = page.getByRole('textbox', { name: 'Message the agent' });
  await expect(input).toBeVisible();
  await input.click();
  await expect(input).toBeFocused();
  await toggle.click();
  await expect(page.locator('.application')).not.toHaveClass(/sidebar-hidden/);
});

test('keeps workspace navigation reachable in a short viewport', async ({ page }) => {
  await page.setViewportSize({ width: 584, height: 400 });
  await installAristotleFixture(page);
  await page.goto('/#/studies');
  const navigation = page.locator('[aria-label="Workspace navigation"]');
  const links = navigation.locator('nav');
  await expect.poll(() => links.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
  await links.getByRole('link', { name: 'Agents', exact: true }).scrollIntoViewIfNeeded();
  await expect(links.getByRole('link', { name: 'Agents', exact: true })).toBeInViewport();
  await expect(navigation.locator('.workspace-switch')).toBeInViewport();
});

test('returning to a conversation restores whether its experiment pane was open', async ({
  page,
}) => {
  await installAristotleFixture(page, true);
  await page.goto('/#/coresearch');
  await expect(page).toHaveURL(/coresearch\/conversations\/welcome$/);
  await page.getByRole('textbox', { name: 'Message the agent' }).fill('Test pane restoration');
  await page.getByRole('button', { name: 'Send', exact: true }).click();
  await expect(page).toHaveURL(/coresearch\/conversations\/accepted$/);
  await page.getByRole('button', { name: 'Open experiment surfaces' }).click();
  await expect(page.getByRole('heading', { name: 'Open a surface' })).toBeVisible();
  await page.goto('/#/studies');
  await page.goto('/#/coresearch/conversations/accepted');
  await expect(page.getByRole('heading', { name: 'Open a surface' })).toBeVisible();
  await page.getByRole('button', { name: 'Close experiment surfaces' }).click();
  await page.goto('/#/studies');
  await page.goto('/#/coresearch/conversations/accepted');
  await expect(page.getByRole('button', { name: 'Open experiment surfaces' })).toBeVisible();
});

test('Back leaves the restored Coresearch conversation and Forward returns to it', async ({
  page,
}) => {
  await installAristotleFixture(page);
  await page.goto('/#/studies');
  await page.getByRole('link', { name: 'Coresearch', exact: true }).click();
  await expect(page).toHaveURL(/coresearch\/conversations\/welcome$/);
  await page.getByRole('button', { name: 'Go back' }).click();
  await expect(page).toHaveURL(/#\/studies$/);
  await page.getByRole('button', { name: 'Go forward' }).click();
  await expect(page).toHaveURL(/coresearch\/conversations\/welcome$/);
});

for (const [theme, surface, accent] of [
  ['dawn', 'rgb(42, 35, 44)', 'rgb(170, 66, 120)'],
  ['pale', 'rgb(42, 45, 64)', 'rgb(128, 84, 196)'],
] as const) {
  test(`${theme}: Coresearch uses the selected palette`, async ({ page }) => {
    await installAristotleFixture(page);
    await page.addInitScript(
      (theme) => localStorage.setItem('lykeion.preferences', JSON.stringify({ theme })),
      theme,
    );
    await page.goto('/#/coresearch');
    const coresearch = page.locator('.coresearch.aristotle-chat');
    await expect(coresearch).toHaveCSS('background-color', surface);
    await expect(coresearch.locator('.start-link').first()).toHaveCSS('color', accent);
  });
}

test('a new conversation can select an agent and use its starters', async ({ page }) => {
  const fixture = await installAristotleFixture(page, true);
  await page.route(/\/api\/agents(\?|$)/, async (route) => {
    await route.fulfill({
      json: [
        {
          id: 'aristotle',
          name: 'Aristotle',
          owner_id: 'me',
          visibility: 'private',
          built_in_key: 'aristotle',
          archived_at: null,
          harness: 'claude',
          model: '',
          description: '',
          avatar_url: '',
          conversation_starters: [],
        },
        {
          id: 'analyst',
          name: 'Research analyst',
          owner_id: 'me',
          visibility: 'private',
          built_in_key: '',
          archived_at: null,
          harness: 'claude',
          model: '',
          description: 'Analyzes evidence',
          avatar_url: 'emoji:🧪',
          conversation_starters: [
            { label: 'Explore evidence', prompt: 'Examine these sources carefully.' },
          ],
        },
      ],
    });
  });
  await page.goto('/#/coresearch/new');
  await page.getByRole('button', { name: 'Choose agent' }).click();
  await page.getByRole('menuitemradio', { name: 'Research analyst' }).click();
  await expect(page.getByRole('heading', { name: 'Chat with Research analyst' })).toBeVisible();
  await expect(page.getByText('Analyzes evidence')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Customize starters' })).toHaveAttribute(
    'href',
    '#/agents/analyst?tab=settings',
  );
  await page.getByRole('button', { name: 'Explore evidence' }).click();
  await expect
    .poll(
      () => fixture.requests.find((item) => item.path === '/api/coresearch/conversations')?.body,
    )
    .toMatchObject({ agent_id: 'analyst', body: 'Examine these sources carefully.' });
});

for (const theme of ['ash', 'midnight']) {
  test(`${theme}: first welcome, unsaved draft and no-machine blocker`, async ({ page }) => {
    const fixture = await installAristotleFixture(page);
    await page.addInitScript(
      (theme) => localStorage.setItem('lykeion.preferences', JSON.stringify({ theme })),
      theme,
    );
    await page.goto('/#/coresearch');
    await expect(page).toHaveURL(/conversations\/welcome$/);
    await expect(page.getByText("Welcome to Lykeion! I'm Aristotle")).toBeVisible();
    await expect(page.locator('.welcome-actions button')).toHaveCount(4);
    await expect(page.locator('.aristotle-header .aristotle-art svg')).toHaveCount(1);
    await page.getByRole('link', { name: 'New conversation', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Chat with Aristotle' })).toBeVisible();
    await page.getByRole('textbox', { name: 'Message the agent' }).fill('Retain my draft');
    await expect(page.getByRole('button', { name: 'Send', exact: true })).toBeDisabled();
    await expect(page.getByText('No CLI available', { exact: true })).toBeVisible();
    expect(fixture.requests).toEqual([]);
    await expect(page.getByRole('link', { name: 'Customize starters' })).toHaveAttribute(
      'href',
      '#/agents/aristotle?tab=settings',
    );
    await page.screenshot({ path: `/tmp/aristotle-${theme}-desktop.png` });
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(page.getByRole('textbox', { name: 'Message the agent' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Send', exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    );
    await page.screenshot({ path: `/tmp/aristotle-${theme}-narrow-open.png` });
    const input = page.getByRole('textbox', { name: 'Message the agent' });
    await page.getByRole('button', { name: 'Toggle left sidebar', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Chat with Aristotle' })).toBeVisible();
    await expect(
      page.getByRole('button', { name: 'Ground a research question', exact: true }),
    ).toBeVisible();
    await input.click();
    await expect(input).toBeFocused();
    await input.fill('Narrow viewport retained draft');
    await expect(input).toHaveValue('Narrow viewport retained draft');
    for (const target of [input, page.getByRole('button', { name: 'Send', exact: true })]) {
      expect(
        await target.evaluate((element) => {
          const r = element.getBoundingClientRect();
          return element.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2));
        }),
      ).toBe(true);
    }
    await page.screenshot({ path: `/tmp/aristotle-${theme}-narrow-closed.png` });
  });
}

for (const source of ['built_in', 'custom'] as const) {
  test(`conversation starters are visible and editable for ${source} agents`, async ({ page }) => {
    await installAristotleFixture(page);
    let agent = {
      id: 'aristotle',
      workspace_id: 'lab',
      owner_id: 'me',
      built_in_key: '',
      name: source === 'built_in' ? 'Theorist · Hypotheses Team' : 'Custom agent',
      description: 'Research',
      instructions: '',
      harness: 'claude',
      model: '',
      visibility: 'private',
      archived_at: null,
      conversation_starters: [] as { label: string; prompt: string }[],
      source,
    };
    await page.route('**/api/agents/aristotle', async (route) => {
      if (route.request().method() === 'PATCH')
        agent = { ...agent, ...route.request().postDataJSON() };
      await route.fulfill({ json: agent });
    });
    await page.route(/\/api\/agents(\?|$)/, async (route) => {
      await route.fulfill({ json: [agent] });
    });
    await page.goto('/#/agents/aristotle?tab=settings');
    await expect(page.getByRole('heading', { name: 'Conversation starters' })).toBeVisible();
    await page.getByRole('button', { name: 'Add starter', exact: true }).click();
    await page.getByLabel('Starter 1 label').fill('Investigate');
    await page.getByLabel('Starter 1 prompt').fill('Investigate the evidence');
    await page.getByRole('button', { name: 'Save changes' }).click();
    await expect
      .poll(() => agent.conversation_starters)
      .toEqual([{ label: 'Investigate', prompt: 'Investigate the evidence' }]);
  });
}

test('starter settings deep-link saves and reflects in draft; Agents-first bootstrap', async ({
  page,
}) => {
  const fixture = await installAristotleFixture(page);
  await page.goto('/#/agents');
  await expect(
    page
      .getByRole('table', { name: 'Agents' })
      .getByRole('cell', { name: 'Aristotle Research together' }),
  ).toBeVisible();
  await page.goto('/#/agents/aristotle?tab=settings');
  await page.getByRole('button', { name: 'Add starter', exact: true }).click();
  await page.getByRole('textbox', { name: 'Starter 1 label', exact: true }).fill('My evidence');
  await page
    .getByRole('textbox', { name: 'Starter 1 prompt', exact: true })
    .fill('Assess these sources carefully');
  await page.getByRole('button', { name: 'Save changes', exact: true }).click();
  await expect.poll(() => fixture.requests.length).toBe(1);
  expect(fixture.requests[0]!.body.conversation_starters).toEqual([
    { label: 'My evidence', prompt: 'Assess these sources carefully' },
  ]);
  await expect(page.getByText('Agent saved.', { exact: true })).toBeVisible();
  await page.goto('/#/coresearch');
  await expect(page.locator('.welcome-actions button')).toHaveCount(4);
  for (const label of [
    'Ground a research question',
    'Design a reproducible experiment',
    'Review evidence and findings',
  ]) {
    await expect(
      page.locator('.welcome-actions').getByRole('button', { name: label, exact: false }),
    ).toBeVisible();
  }
  await page.goto('/#/coresearch/new');
  await expect(page.getByRole('button', { name: 'My evidence' })).toBeVisible();
});

test('accepted IDs route to current transcript and Stop cancels current run', async ({ page }) => {
  const fixture = await installAristotleFixture(page, true);
  await page.goto('/#/coresearch/new');
  await page.getByRole('button', { name: 'Ground a research question' }).click();
  await expect(page).toHaveURL(/conversations\/accepted$/);
  await expect(page.getByText('Current fixture transcript', { exact: true })).toBeVisible();
  expect(fixture.requests[0]!.body.body).toContain('Help me turn my research question');
  expect(fixture.requests[0]!.body.request_id).toMatch(/^[\da-f-]{36}$/);
  expect(fixture.requests[0]!.workspace).toBe('lab');
  expect(
    await page.evaluate(() =>
      JSON.parse(localStorage.getItem('lykeion.aristotle.accepted:me:lab')!),
    ),
  ).toEqual({
    conversation: 'accepted',
    project: 'private-project',
    chat: 'accepted-chat',
    run: 'accepted-run',
  });
  await page.getByRole('button', { name: 'Stop', exact: true }).click();
  await expect
    .poll(() => fixture.requests.at(-1)?.path)
    .toBe('/api/coresearch/projects/private-project/chats/accepted-chat/turns/current-run/cancel');
  await expect(page.getByRole('button', { name: 'Stop', exact: true })).toHaveCount(0);
  await page.goto('/#/coresearch');
  await expect(page).toHaveURL(/conversations\/accepted$/);
  await page.reload();
  await expect(page.getByText('Current fixture transcript', { exact: true })).toBeVisible();
});

test('transport loss retains draft and retry UUID; edited payload allocates new UUID', async ({
  page,
}) => {
  const fixture = await installAristotleFixture(page, true);
  fixture.failNext(3);
  await page.goto('/#/coresearch/new');
  const input = page.getByRole('textbox', { name: 'Message the agent' }),
    send = page.getByRole('button', { name: 'Send', exact: true });
  await input.fill('Question');
  await send.click();
  await expect(send).toBeEnabled();
  await expect(input).toHaveValue('Question');
  await send.click();
  await expect.poll(() => fixture.requests.length).toBe(2);
  await expect(send).toBeEnabled();
  expect(fixture.requests[1]!.body.request_id).toBe(fixture.requests[0]!.body.request_id);
  await input.fill('Edited question');
  await send.click();
  await expect.poll(() => fixture.requests.length).toBe(3);
  expect(fixture.requests[2]!.body.request_id).not.toBe(fixture.requests[0]!.body.request_id);
});

test('stale and other-scope pointers fall back; rail switches never duplicate rails', async ({
  page,
}) => {
  await installAristotleFixture(page);
  await page.addInitScript(() => {
    localStorage.setItem('lykeion.aristotle.last:me:lab', 'deleted');
    localStorage.setItem('lykeion.aristotle.last:other:lab', 'foreign-member');
    localStorage.setItem('lykeion.aristotle.last:me:second', 'foreign-lab');
  });
  await page.goto('/#/coresearch');
  await expect(page).toHaveURL(/conversations\/welcome$/);
  await expect(page.getByRole('complementary', { name: 'Chat' })).toBeVisible();
  const conversations = page.getByRole('complementary', { name: 'Chat', exact: true });
  const labAppearance = async () =>
    page
      .getByRole('complementary')
      .locator('.workspace-switch')
      .evaluate((element) => {
        const rect = element.getBoundingClientRect();
        const style = getComputedStyle(element);
        const icon = element.querySelector('svg')!.getBoundingClientRect();
        return {
          rect: [rect.x, rect.y, rect.width, rect.height],
          icon: [icon.x, icon.y, icon.width, icon.height],
          font: [style.fontSize, style.fontWeight, style.lineHeight],
          padding: style.padding,
          color: style.color,
          background: style.backgroundColor,
        };
      });
  const chatLab = await labAppearance();
  await expect(conversations.getByRole('link', { name: 'Projects', exact: true })).toHaveCount(0);
  await expect(
    conversations.getByRole('link', { name: 'Manage projects', exact: true }),
  ).toHaveCount(0);
  await page.locator('.sidebar-brand:visible [aria-current=page]').click();
  const navigation = page.getByRole('complementary', { name: 'Workspace navigation' });
  await expect(navigation).toBeVisible();
  expect(await labAppearance()).toEqual(chatLab);
  await expect(navigation.getByRole('link', { name: 'Projects', exact: true })).toHaveAttribute(
    'href',
    '#/projects',
  );
  await expect(page.getByRole('complementary', { name: 'Chat' })).toHaveCount(0);
  await page.reload();
  // A Coresearch conversation page always opens on the conversation rail.
  await expect(page.getByRole('complementary', { name: 'Chat' })).toBeVisible();
  await expect(page.getByRole('complementary', { name: 'Workspace navigation' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Help', exact: true }).click();
  const helpMenu = page.getByRole('menu', { name: 'Help', exact: true });
  await expect(helpMenu).toBeVisible();
  await helpMenu.press('Escape');
  await expect(page.getByRole('button', { name: 'Help', exact: true })).toBeFocused();
  await page.locator('.sidebar-brand:visible [aria-current=page]').click();
  await navigation.getByRole('link', { name: 'Projects', exact: true }).click();
  await expect(page).toHaveURL(/#\/projects$/);
  await page.goto('/#/coresearch/projects');
  await expect(page).toHaveURL(/coresearch\/projects$/);
  await page.goto('/#/coresearch/p/selected');
  await expect(page.getByRole('complementary', { name: 'Project sidebar' })).toHaveCount(0);
  await expect(conversations).toHaveCount(1);
  await page.locator('.sidebar-brand:visible [aria-current=page]').click();
  await expect(navigation).toBeVisible();
  await page.locator('.sidebar-brand:visible [aria-current=page]').click();
  await expect(navigation).toHaveCount(0);
  await expect(conversations).toHaveCount(1);
  await expect(conversations).toBeVisible();
});

test('lost acceptance response replays the same UUID and receipt without a second acceptance', async ({
  page,
}) => {
  const fixture = await installAristotleFixture(page, true);
  fixture.loseNextAcceptedResponse();
  await page.goto('/#/coresearch/new');
  const input = page.getByRole('textbox', { name: 'Message the agent' });
  const send = page.getByRole('button', { name: 'Send', exact: true });
  await input.fill('Already accepted on the server');
  await send.click();
  await expect(send).toBeEnabled();
  await expect(input).toHaveValue('Already accepted on the server');
  expect(fixture.receipts.size).toBe(1);
  await send.click();
  await expect(page).toHaveURL(/conversations\/accepted$/);
  expect(fixture.requests).toHaveLength(2);
  expect(fixture.requests[1]!.body).toEqual(fixture.requests[0]!.body);
  expect(fixture.receipts.size).toBe(1);
});

test('Aristotle portraits keep the full artwork inside every avatar', async ({ page }) => {
  await installAristotleFixture(page);
  const checkPortraits = async (selector: string) => {
    const portraits = page.locator(selector);
    await expect(portraits.first().locator('svg')).toBeVisible();
    for (const portrait of await portraits.all()) {
      await expect
        .poll(() =>
          portrait
            .locator('svg')
            .evaluate((element) => (element as SVGSVGElement).getBBox().height),
        )
        .toBeGreaterThan(0);
      const bounds = await portrait.evaluate((element) => {
        const svg = element.querySelector('svg')!;
        const box = svg.getBBox();
        const matrix = svg.getScreenCTM()!;
        const a = new DOMPoint(box.x, box.y).matrixTransform(matrix);
        const b = new DOMPoint(box.x + box.width, box.y + box.height).matrixTransform(matrix);
        const frame = element.getBoundingClientRect();
        return {
          fits:
            a.x >= frame.left - 0.5 &&
            a.y >= frame.top - 0.5 &&
            b.x <= frame.right + 0.5 &&
            b.y <= frame.bottom + 0.5,
          artwork: [a.x, a.y, b.x, b.y],
          frame: [frame.left, frame.top, frame.right, frame.bottom],
        };
      });
      expect.soft(bounds.fits, `${selector}: ${JSON.stringify(bounds)}`).toBe(true);
    }
  };
  await page.goto('/#/coresearch');
  await expect(page).toHaveURL(/conversations\/welcome$/);
  await checkPortraits('.aristotle-header .aristotle-art');
  const welcomeChat = page
    .getByRole('complementary', { name: 'Chat', exact: true })
    .getByRole('link', { name: /Getting started with Aristotle/ });
  await expect(welcomeChat).toBeVisible();
  await expect(welcomeChat.locator('.chat-agent-avatar')).toHaveCount(0);
  // The rail's toggle marks Coresearch as the open view.
  await expect(
    page.locator('.sidebar-brand:visible').getByRole('link', { name: 'Coresearch', exact: true }),
  ).toHaveAttribute('aria-current', 'page');
  await page.getByRole('link', { name: 'New conversation', exact: true }).click();
  await checkPortraits('.aristotle-start .aristotle-art');
  await page.goto('/#/agents');
  await checkPortraits('.avatar .aristotle-art');
  await page.goto('/#/agents/aristotle');
  await checkPortraits('.agent-avatar .aristotle-art');
});

test('experiment pane floats as a card inset from the right edge', async ({ page }) => {
  await installAristotleFixture(page, true);
  await page.goto('/#/coresearch/new');
  await page.getByRole('textbox', { name: 'Message the agent' }).fill('Open the experiment');
  await page.getByRole('button', { name: 'Send', exact: true }).click();
  await expect(page).toHaveURL(/conversations\/accepted$/);
  await page.getByRole('button', { name: 'Open experiment surfaces' }).click();
  const conversation = await page.locator('.aristotle-header').boundingBox();
  const pane = await page.locator('.surface-pane').boundingBox();
  expect(conversation).not.toBeNull();
  expect(pane).not.toBeNull();
  expect(pane!.y).toBeGreaterThan(conversation!.y);
  expect(pane!.height).toBeLessThanOrEqual(561);
  expect(
    Math.abs(conversation!.x + conversation!.width - (pane!.x + pane!.width) - 8),
  ).toBeLessThanOrEqual(1);
});

test('empty Experiment surfaces align their icons and descriptions', async ({ page }) => {
  await installAristotleFixture(page, true);
  await page.route('**/api/coresearch/projects/private-project', (route) =>
    route.fulfill({
      json: {
        id: 'private-project',
        workspace_id: 'lab',
        name: 'Experiment',
        mode: 'experiment',
        archived_at: null,
      },
    }),
  );
  await page.route('**/api/coresearch/projects/private-project/chats', (route) =>
    route.fulfill({
      json: [
        {
          id: 'accepted-chat',
          project_id: 'private-project',
          workspace_id: 'lab',
          owner_id: 'me',
          cli: 'claude',
        },
      ],
    }),
  );
  await page.route('**/api/coresearch/projects/private-project/files', (route) =>
    route.fulfill({ json: [] }),
  );
  await page.route(
    '**/api/coresearch/projects/private-project/chats/accepted-chat/cells',
    (route) => route.fulfill({ json: [] }),
  );
  await page.route('**/api/coresearch/projects/private-project/compute', (route) =>
    route.fulfill({ json: { kernels: [], machines: [] } }),
  );
  await page.goto('/#/coresearch/new');
  await page.getByRole('textbox', { name: 'Message the agent' }).fill('Check surfaces');
  await page.getByRole('button', { name: 'Send', exact: true }).click();
  await expect(page).toHaveURL(/conversations\/accepted$/);
  await page.getByRole('button', { name: 'Open experiment surfaces' }).click();
  const pane = page.locator('.task-rightpane-card');
  // Files shows a centred empty state; the others keep their text under the header icon.
  await page.getByLabel('Right pane').getByRole('button', { name: 'Files', exact: true }).click();
  const heading = await pane.getByRole('heading', { name: 'No files yet' }).boundingBox();
  const frame = await pane.boundingBox();
  expect(
    Math.abs(heading!.x + heading!.width / 2 - (frame!.x + frame!.width / 2)),
  ).toBeLessThanOrEqual(2);
  await page.getByRole('button', { name: 'Back to surfaces' }).click();
  const positions = [];
  for (const [label, selector] of [
    ['Notebook', '.nbp-empty'],
    ['Compute', '.compute-empty'],
  ]) {
    await page.getByLabel('Right pane').getByRole('button', { name: label!, exact: true }).click();
    const icon = await pane.locator('.art-header .art-title svg').boundingBox();
    const text = await pane.locator(selector!).evaluate((element) => {
      const range = document.createRange();
      range.selectNodeContents(element.firstChild!);
      const rect = range.getBoundingClientRect();
      return { x: rect.x, y: rect.y };
    });
    positions.push({ iconX: icon!.x, x: text.x, y: text.y });
    await page.getByRole('button', { name: 'Back to surfaces' }).click();
  }
  for (const position of positions) {
    expect(Math.abs(position.x - position.iconX)).toBeLessThanOrEqual(1);
    expect(Math.abs(position.y - positions[0]!.y)).toBeLessThanOrEqual(1);
  }
});

test('Coresearch replies use readable and safe Markdown while a turn is active', async ({
  page,
  context,
}) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await installAristotleFixture(page, true);
  const body = [
    '## Findings',
    '',
    'A **clear** result with [a source](https://example.com).',
    '',
    '- First',
    '  - Nested',
    '- Second',
    '',
    '> Important context',
    '',
    '| Metric | Value |',
    '| --- | --- |',
    '| Mean | 3 |',
    '',
    '```python',
    'print(42)',
    '```',
    '',
    '<script>window.badMarkdown = true</script> [unsafe](javascript:alert(1))',
  ].join('\n');
  await page.route(
    '**/api/coresearch/projects/private-project/chats/accepted-chat/messages',
    (route) =>
      route.fulfill({
        json: [
          {
            id: 'turn',
            chat_id: 'accepted-chat',
            kind: 'turn',
            body: 'Question',
            agent_run_id: 'current-run',
            status: 'running',
          },
          {
            id: 'reply',
            chat_id: 'accepted-chat',
            kind: 'reply',
            body,
            agent_run_id: 'current-run',
          },
        ],
      }),
  );
  await page.goto('/#/coresearch/new');
  await page.getByRole('button', { name: 'Ground a research question' }).click();
  const reply = page.locator('.turn-reply .lyk-reading').last();
  await expect(reply.getByRole('heading', { name: 'Findings' })).toBeVisible();
  await expect(reply.locator('strong')).toHaveText('clear');
  await expect(reply.locator('ul ul li')).toHaveText('Nested');
  await expect(reply.locator('ul').first()).toHaveCSS('list-style-type', 'disc');
  await expect(reply.locator('blockquote')).toContainText('Important context');
  await expect(reply.getByRole('table')).toContainText('Mean');
  await expect(reply.locator('pre code')).toContainText('print(42)');
  await reply.locator('.code-block-copy').click();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('print(42)');
  await expect(reply.locator('script,img,a[href^="javascript:"]')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Stop', exact: true })).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await reply.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
});

test('a passage selected in an agent reply can be copied and quoted into the composer', async ({
  page,
}) => {
  await installAristotleFixture(page, true);
  await page.route(
    '**/api/coresearch/projects/private-project/chats/accepted-chat/messages',
    (route) =>
      route.fulfill({
        json: [
          {
            id: 'turn',
            chat_id: 'accepted-chat',
            kind: 'turn',
            body: 'Question',
            agent_run_id: 'current-run',
            status: 'running',
          },
          {
            id: 'reply',
            chat_id: 'accepted-chat',
            kind: 'reply',
            body: 'The effect is large.\n\nIt held in every cohort.',
            agent_run_id: 'current-run',
          },
        ],
      }),
  );
  await page.goto('/#/coresearch/new');
  await page.getByRole('button', { name: 'Ground a research question' }).click();
  const reply = page.locator('.turn-reply .msg--assistant').last();
  await expect(reply).toContainText('every cohort');
  await expect(reply).toHaveCSS('user-select', 'text');
  const input = page.getByRole('textbox', { name: 'Message the agent' });
  await input.fill('First point.');

  await reply.getByText('The effect is large.').click({ clickCount: 3 });
  const bar = page.getByRole('toolbar', { name: 'Quote the passage' });
  await bar.getByRole('button', { name: 'Challenge' }).click();
  const editor = page.getByRole('dialog', { name: 'Challenge' });
  const comment = editor.getByRole('textbox', { name: 'Comment' });
  await expect(comment).toBeFocused();
  await expect(input).toHaveValue('First point.');
  // The run is still going, so the comment can be saved but not sent yet.
  await expect(editor.getByRole('button', { name: /Send/ })).toBeDisabled();
  await comment.fill('Only twelve subjects.');
  await comment.press('Enter');
  await expect(editor).toBeHidden();
  await expect(input).toHaveValue('First point.');
  await expect(page.locator('.composer-quote')).toHaveText(/The effect is large\./);

  await reply.getByText('It held in every cohort.').click({ clickCount: 3 });
  await bar.getByRole('button', { name: 'Ask' }).click();
  await page.getByRole('dialog', { name: 'Ask' }).getByRole('button', { name: 'Cancel' }).click();
  await expect(page.locator('.composer-quote')).toHaveCount(1);

  await reply.getByText('It held in every cohort.').click({ clickCount: 3 });
  await expect(bar).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(bar).toBeHidden();

  await page.getByText('Question', { exact: true }).click({ clickCount: 3 });
  await expect(bar).toBeHidden();

  await page.getByRole('button', { name: /^Remove quote/ }).click();
  await expect(page.locator('.composer-quote')).toHaveCount(0);

  // Near the bottom of a short window the comment box opens above the passage.
  await page.setViewportSize({ width: 900, height: 420 });
  await reply.getByText('It held in every cohort.').scrollIntoViewIfNeeded();
  await reply.getByText('It held in every cohort.').click({ clickCount: 3 });
  await bar.getByRole('button', { name: 'Ask' }).click();
  const ask = page.getByRole('dialog', { name: 'Ask' });
  await expect(ask).toBeInViewport({ ratio: 1 });
  const box = (await ask.boundingBox())!;
  const line = (await reply.getByText('It held in every cohort.').boundingBox())!;
  expect(box.y + box.height <= line.y || box.y >= line.y + line.height).toBe(true);
});

test('quote chips survive a failed send and go out with the retry', async ({ page }) => {
  const fixture = await installAristotleFixture(page, true);
  await page.route(
    '**/api/coresearch/projects/private-project/chats/accepted-chat/messages',
    (route) =>
      route.fulfill({
        json: [
          {
            id: 'turn',
            chat_id: 'accepted-chat',
            kind: 'turn',
            body: 'Question',
            agent_run_id: 'current-run',
            status: 'completed',
          },
          {
            id: 'reply',
            chat_id: 'accepted-chat',
            kind: 'reply',
            body: 'The effect is large.',
            agent_run_id: 'current-run',
          },
        ],
      }),
  );
  await page.goto('/#/coresearch/new');
  await page.getByRole('button', { name: 'Ground a research question' }).click();
  const reply = page.locator('.turn-reply .msg--assistant').last();
  await reply.getByText('The effect is large.').click({ clickCount: 3 });
  await page
    .getByRole('toolbar', { name: 'Quote the passage' })
    .getByRole('button', { name: 'Ask' })
    .click();
  const comment = page
    .getByRole('dialog', { name: 'Ask' })
    .getByRole('textbox', { name: 'Comment' });
  await comment.fill('How many subjects?');
  fixture.failNext(1);
  await comment.press('Meta+Enter');
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.locator('.composer-quote')).toHaveCount(1);
  const input = page.getByRole('textbox', { name: 'Message the agent' });
  await expect(input).toHaveValue('');

  const before = fixture.requests.length;
  await page.getByRole('button', { name: 'Send', exact: true }).click();
  await expect(page.locator('.composer-quote')).toHaveCount(0);
  const turn = fixture.requests.slice(before).find((r) => r.path.endsWith('/turns'));
  expect(turn?.body.body).toBe('> The effect is large.\n\nQuestion: How many subjects?');
});

test('sending a message in a long conversation shows the spinner at once', async ({ page }) => {
  await installAristotleFixture(page, true);
  const conversation = {
    id: 'accepted',
    project_id: 'private-project',
    chat_id: 'accepted-chat',
    agent_id: 'aristotle',
    owner_id: 'me',
    workspace_id: 'lab',
    is_welcome: false,
    title: 'Long conversation',
    preview: '',
    mode: 'experiment',
    snapshot_harness: 'claude',
    snapshot_model: '',
  };
  await page.route('**/api/coresearch/conversations', (r) => r.fulfill({ json: [conversation] }));
  const messages: Record<string, unknown>[] = Array.from({ length: 6 }, (_, i) => [
    { id: `t${i}`, kind: 'turn', body: `Question ${i}` },
    { id: `a${i}`, kind: 'reply', body: `Long answer ${i}. `.repeat(60) },
  ])
    .flat()
    .map((m, i) => ({
      ...m,
      chat_id: 'accepted-chat',
      agent_run_id: `run${Math.floor(i / 2)}`,
      status: 'completed',
      created_at: `2026-10-28T10:${10 + i}:00Z`,
    }));
  await page.route('**/chats/accepted-chat/messages', (r) => r.fulfill({ json: messages }));
  let accept = () => {};
  const accepted = new Promise<void>((resolve) => (accept = resolve));
  await page.route('**/conversations/accepted/turns', async (r) => {
    await accepted;
    messages.push({
      id: 'new',
      chat_id: 'accepted-chat',
      kind: 'turn',
      body: 'Hello agent',
      agent_run_id: 'new-run',
      status: 'running',
      created_at: '2026-10-28T11:00:00Z',
    });
    await r.fulfill({ status: 201, json: { conversation, run: { id: 'new-run' } } });
  });
  await page.goto('/#/coresearch/conversations/accepted');
  const box = page.getByRole('textbox', { name: 'Message the agent' });
  await box.fill('Hello agent');
  await box.press('Enter');
  const status = page.locator('.run-status:has(.run-status-spinner)');
  await expect(status).toHaveText('Sending…');
  await expect(status).toBeInViewport({ ratio: 1 });
  accept();
  await expect(status).toHaveText('Working…');
  await expect(status).toBeInViewport({ ratio: 1 });
});
