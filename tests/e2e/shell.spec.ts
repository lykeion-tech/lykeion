import { expect, test } from './test';
import { labCode, labSignIn } from './lab';

test('the dashboard opens Coresearch with its conversation sidebar expanded', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.addInitScript(() => localStorage.setItem('lykeion.sidebar-collapsed', 'true'));
  await page.goto('/');
  await expect(page).toHaveURL(/#\/coresearch(?:\/|$)/);
  await expect(page.getByRole('complementary', { name: 'Chat', exact: true })).toBeVisible();
  const toggle = page.getByRole('button', { name: 'Toggle left sidebar' });
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-expanded', 'false');
});

test('the sidebar shows the implemented workspace destinations only', async ({ page }) => {
  await page.goto('/#/studies');
  const nav = page.getByRole('complementary', { name: 'Workspace navigation' });
  await expect(nav.locator('.workspace-switch')).toHaveAccessibleDescription('Beta-cell lab');
  for (const name of [
    'New',
    'Studies',
    'My Studies',
    'Teams',
    'Machines',
    'Projects',
    'Proofs',
    'Autoresearch',
    'Agents',
    'Coresearch',
    'Colleagues',
  ])
    await expect(
      nav
        .getByRole('link', { name, exact: true })
        .or(nav.getByRole('button', { name, exact: true })),
    ).toBeVisible();
  await expect(nav.getByRole('link', { name: 'Decisions', exact: true })).toBeVisible();
  // Lykeion and Settings live in the Lab menu at the bottom.
  for (const name of ['Lykeion', 'Settings'])
    await expect(nav.getByRole('link', { name, exact: true })).toHaveCount(0);
  for (const name of ['Inbox', 'Skills', 'Connectors', 'Search...'])
    await expect(nav.getByText(name, { exact: true })).toHaveCount(0);
  // Updates sits just above the account menu, and old Settings links land on it.
  const updates = nav
    .locator('.sidebar-bottom')
    .getByRole('link', { name: 'Updates', exact: true });
  await updates.click();
  await expect(page).toHaveURL(/#\/updates$/);
  await expect(updates).toHaveAttribute('aria-current', 'page');
  await expect(page.getByRole('region', { name: 'Updates' })).toBeVisible();
  // The account avatar lines up with the Updates icon, and the name with its label.
  const icon = (await updates.locator('svg').boundingBox())!;
  const avatar = (await nav.locator('.workspace-switch .workspace-avatar').boundingBox())!;
  expect(Math.abs(avatar.x + avatar.width / 2 - (icon.x + icon.width / 2))).toBeLessThanOrEqual(
    0.5,
  );
  const labelX = (locator: import('@playwright/test').Locator) =>
    locator.evaluate((element) => {
      const range = document.createRange();
      range.selectNodeContents(element);
      return range.getBoundingClientRect().x;
    });
  expect(
    Math.abs(
      (await labelX(nav.locator('.workspace-switch-name'))) -
        (await updates.evaluate((element) => {
          const range = document.createRange();
          range.selectNodeContents(element.lastChild!);
          return range.getBoundingClientRect().x;
        })),
    ),
  ).toBeLessThanOrEqual(0.5);
  await page.goto('/#/settings?tab=updates');
  await expect(page).toHaveURL(/#\/updates$/);
  const groups = nav.locator('.nav-group:not(.pinned-study-group)');
  await expect(groups.nth(0).getByRole('link')).toHaveText([
    'Proofs',
    'Autoresearch',
    'My Studies',
  ]);
  await expect(groups.nth(1).getByRole('link')).toHaveText(['Studies', 'Projects', 'Colleagues']);
  await expect(groups.nth(2).getByRole('link')).toHaveText(['Teams', 'Machines', 'Agents']);
  await expect(page.getByRole('button', { name: 'Open Aristotle' })).toHaveCount(0);
  await page.screenshot({ path: 'test-results/ui-lab/task11-shell.png', fullPage: true });
});

test('the Studies header has no sidebar toggle when the sidebar is collapsed', async ({ page }) => {
  await page.goto('/#/studies');
  const header = page.locator('.page-header');
  await expect(header.getByRole('heading', { name: 'Studies' })).toBeVisible();
  await page.getByRole('button', { name: 'Toggle left sidebar', exact: true }).first().click();
  await expect(page.locator('.sidebar')).toBeHidden();
  await expect(header.getByRole('button', { name: 'Toggle left sidebar' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Toggle left sidebar', exact: true }).first().click();
  await expect(page.locator('.sidebar')).toBeVisible();
});

test('the approved Projects and Agents directory routes are reachable', async ({ page }) => {
  for (const [path, heading] of [
    ['projects', 'Projects'],
    ['agents', 'Agents'],
  ]) {
    await page.goto(`/#/${path}`);
    await expect(page).toHaveURL(new RegExp(`#/${path}$`));
    await expect(page.getByRole('heading', { name: heading, exact: true })).toBeVisible();
    await expect(
      page.locator('.page-header').getByRole('button', {
        name: heading === 'Agents' ? 'New agent' : 'New Project',
        exact: true,
      }),
    ).toBeVisible();
  }
});

test("a later slice's route and an unknown route land on Coresearch", async ({ page }) => {
  for (const path of ['/#/skills', '/#/no-such-page']) {
    await page.goto(path);
    await expect(page).toHaveURL(/#\/coresearch(?:\/|$)/);
  }
});

test('an invitation link asks a signed-out person to sign in first', async ({ browser }) => {
  const context = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  const page = await context.newPage();
  await page.goto('/#/invite/inv_test');
  await expect(page).toHaveURL(/#\/signin$/);
  expect(await page.evaluate(() => sessionStorage.getItem('lykeion.invite'))).toBe('inv_test');
  await context.close();
});

test('signing in and switching accounts refreshes the shell without a reload', async ({
  browser,
}) => {
  const people = [
    {
      email: 'shell-return@lab.test',
      name: 'Rae Return',
      workspace: 'Return lab',
      slug: 'return-lab',
    },
    { email: 'shell-other@lab.test', name: 'Oli Other', workspace: 'Other lab', slug: 'other-lab' },
  ];
  const workspaceIds: string[] = [];
  for (const person of people) {
    const fixture = await browser.newContext({ storageState: { cookies: [], origins: [] } });
    await labSignIn(fixture.request, person.email);
    const created = await fixture.request.post('/api/workspaces', {
      data: { name: person.workspace, slug: person.slug },
    });
    expect(created.status()).toBe(201);
    workspaceIds.push((await created.json()).id);
    expect(
      (
        await fixture.request.patch('/api/me', { data: { name: person.name, onboarded: true } })
      ).status(),
    ).toBe(200);
    await fixture.close();
  }
  const context = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  const page = await context.newPage();
  await page.goto('/#/studies');
  for (const [index, person] of people.entries()) {
    await expect(page).toHaveURL(/#\/signin$/);
    await page.getByRole('textbox', { name: 'Email' }).fill(person.email);
    await page.getByRole('button', { name: 'Continue with email' }).click();
    await expect(page.getByRole('heading', { name: 'Check your email' })).toBeVisible();
    await page.getByRole('textbox', { name: 'Digit 1' }).click();
    await page.keyboard.type(await labCode(page.request, person.email));
    // /coresearch is a landing route: once conversations load it replaces itself with
    // the welcome conversation, and any route change closes the workspace menu. Wait
    // for that redirect so it cannot close the menu this test is about to open.
    await expect(page).toHaveURL(/#\/coresearch\/conversations\/[^/]+$/);
    const footer = page.locator('.workspace-switch:visible');
    await expect(footer).toHaveAccessibleDescription(person.workspace);
    await footer.click();
    const menu = page.getByRole('menu', { name: 'Workspace' });
    await expect(menu.getByText(person.email, { exact: true })).toBeVisible();
    await expect(menu.getByRole('menuitem', { name: new RegExp(person.workspace) })).toBeVisible();
    expect(await page.evaluate(() => localStorage.getItem('lykeion.workspace'))).toBe(
      workspaceIds[index],
    );
    if (index === 1) {
      await expect(
        menu.getByRole('menuitem', { name: /Return lab|shell-return@lab\.test/ }),
      ).toHaveCount(0);
      await page.screenshot({
        path: 'test-results/ui-lab/task11-account-switch.png',
        fullPage: true,
      });
    }
    await menu.getByRole('menuitem', { name: 'Log out' }).click();
    await expect(page).toHaveURL(/#\/signin$/);
    expect((await page.request.get('/api/me')).status()).toBe(401);
    expect(await page.evaluate(() => localStorage.getItem('lykeion.workspace'))).toBe('');
  }
  await context.close();
});

for (const failedRead of [
  { name: 'identity', pattern: /\/api\/me$/ },
  { name: 'workspace list', pattern: /\/api\/workspaces$/ },
  { name: 'selected workspace', pattern: /\/api\/workspaces\/[^/?]+$/ },
]) {
  test(`an unavailable initial ${failedRead.name} read shows recovery and retries the real server`, async ({
    page,
  }) => {
    let readURL = '';
    let finishRetry!: () => void;
    const retryGate = new Promise<void>((resolve) => {
      finishRetry = resolve;
    });
    // Keep one handler through background refreshes and the actual user retry.
    await page.route(failedRead.pattern, async (route) => {
      readURL = route.request().url();
      const retryClicked = await page.evaluate(
        () => document.documentElement.dataset.shellRetryClicked === 'true',
      );
      const response = await route.fetch();
      expect(response.status()).toBe(200);
      if (retryClicked) {
        await retryGate;
        await route.fulfill({ response });
      } else {
        await route.fulfill({
          status: 503,
          contentType: 'application/json',
          body: JSON.stringify({ error: `${failedRead.name} temporarily unavailable` }),
        });
      }
    });
    try {
      await page.goto('/#/studies');
      const alert = page.getByRole('alert');
      await expect(alert).toContainText(
        failedRead.name === 'identity'
          ? 'Could not verify your account. Try again.'
          : `${failedRead.name} temporarily unavailable`,
      );
      await expect(page.getByRole('button', { name: 'Board', exact: true })).toHaveCount(0);
      await page.screenshot({
        path: `test-results/ui-lab/task11-recovery-${failedRead.name.replaceAll(' ', '-')}.png`,
        fullPage: true,
      });
      // Capture the browser click before Vue starts its request; merely installing
      // a route or reading in the background must not enter the success phase.
      await page.evaluate(() => {
        document.addEventListener(
          'click',
          (event) => {
            const button = (event.target as HTMLElement).closest('button');
            if (button?.textContent?.trim() === 'Try again')
              document.documentElement.dataset.shellRetryClicked = 'true';
          },
          { capture: true },
        );
      });
      // A background read before the user retries must still see the injected fault.
      await page.evaluate((url) => {
        void fetch(url).then((response) => {
          document.documentElement.dataset.shellBackgroundStatus = String(response.status);
        });
      }, readURL);
      await expect
        .poll(() => page.evaluate(() => document.documentElement.dataset.shellBackgroundStatus))
        .toBe('503');
      const retryRequest = page.waitForRequest(failedRead.pattern);
      await page.getByRole('button', { name: 'Try again' }).click();
      await retryRequest;
      await expect(page.getByRole('status')).toContainText(
        failedRead.name === 'identity' ? 'Verifying your account' : 'Loading workspace',
      );
      await expect(page.getByRole('button', { name: 'Try again', disabled: false })).toHaveCount(0);
      await expect(page.getByRole('button', { name: 'Board', exact: true })).toHaveCount(0);
      finishRetry();
      await expect(alert).toHaveCount(0);
      await expect(page.locator('.workspace-switch:visible')).toHaveAccessibleDescription(
        'Beta-cell lab',
      );
      await expect(page.getByRole('button', { name: 'Board', exact: true })).toBeVisible();
    } finally {
      finishRetry();
      await page.unrouteAll({ behavior: 'wait' });
    }
  });
}

test('a real invitation returns through email sign-in and joins the invited workspace', async ({
  browser,
  request,
}) => {
  const created = await request.post('/api/workspaces', {
    data: { name: 'Invitation lab', slug: 'invitation-lab' },
  });
  expect(created.status()).toBe(201);
  const workspace = await created.json();
  const email = 'shell-invite@lab.test';
  const invited = await request.post(`/api/workspaces/${workspace.id}/invitations`, {
    headers: { 'X-Workspace-ID': workspace.id },
    data: { email, role: 'member' },
  });
  expect(invited.status()).toBe(201);
  const invitation = await invited.json();
  const context = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  const page = await context.newPage();
  await page.goto('/#/invite/' + invitation.token);
  await expect(page).toHaveURL(/#\/signin$/);
  expect(await page.evaluate(() => sessionStorage.getItem('lykeion.invite'))).toBe(
    invitation.token,
  );
  await page.getByRole('textbox', { name: 'Email' }).fill(email);
  await page.getByRole('button', { name: 'Continue with email' }).click();
  await expect(page.getByRole('heading', { name: 'Check your email' })).toBeVisible();
  await page.getByRole('textbox', { name: 'Digit 1' }).click();
  await page.keyboard.type(await labCode(page.request, email));
  await expect(page).toHaveURL(/#\/onboarding$/);
  await page.getByRole('button', { name: "I've done this before" }).click();
  await page.getByRole('button', { name: 'Skip profile' }).click();
  await expect(page).toHaveURL(/#\/coresearch(?:\/|$)/);
  await expect(page.locator('.workspace-switch:visible')).toHaveAccessibleDescription(
    'Invitation lab',
  );
  expect(await page.evaluate(() => sessionStorage.getItem('lykeion.invite'))).toBe('');
  expect(await page.evaluate(() => localStorage.getItem('lykeion.workspace'))).toBe(workspace.id);
  const memberships = await page.request.get('/api/workspaces');
  expect(memberships.status()).toBe(200);
  expect(await memberships.json()).toEqual(
    expect.arrayContaining([expect.objectContaining({ id: workspace.id, role: 'member' })]),
  );
  await page.screenshot({
    path: 'test-results/ui-lab/task11-invitation-accepted.png',
    fullPage: true,
  });
  await context.close();
});

test('Google sign-in targets the shipped backend route', async ({ browser }) => {
  const context = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  const page = await context.newPage();
  await page.goto('/#/signin');
  const response = page.waitForResponse(
    (response) => new URL(response.url()).pathname === '/auth/google',
  );
  await page.getByRole('button', { name: 'Continue with Google' }).click();
  const backend = await response;
  expect(backend.status()).toBe(404);
  expect(await backend.json()).toEqual({ error: 'google sign-in is not configured' });
  await expect(page).toHaveURL(/\/auth\/google$/);
  await context.close();
});

test('the workspace menu names the workspace and logs out', async ({ page }) => {
  await page.goto('/#/studies');
  await expect(page.locator('.workspace-switch:visible')).toHaveAccessibleDescription(
    'Beta-cell lab',
  );
  await page.locator('.workspace-switch:visible').click();
  const menu = page.getByRole('menu', { name: 'Workspace' });
  const me = (await (await page.request.get('/api/me')).json()) as { email: string };
  // The email heads the menu as text; it is not a menu item.
  await expect(menu.getByText(me.email, { exact: true })).toBeVisible();
  await expect(menu.getByRole('menuitem', { name: me.email })).toHaveCount(0);
  await expect(menu.getByRole('menuitem', { name: /Beta-cell lab/ })).toBeVisible();
  await page.screenshot({ path: 'test-results/ui-lab/task11-workspace-menu.png', fullPage: true });
  const signedOutRead = page.waitForResponse(
    (response) => new URL(response.url()).pathname === '/api/me' && response.status() === 401,
  );
  await menu.getByRole('menuitem', { name: 'Log out' }).click();
  await expect(page).toHaveURL(/#\/signin$/);
  await signedOutRead;
  expect((await page.request.get('/api/me')).status()).toBe(401);
  for (const destination of ['/studies', '/decisions', '/settings']) {
    await page.evaluate((destination) => {
      location.hash = destination;
    }, destination);
    await expect(page).toHaveURL(/#\/signin$/);
    await expect(page.getByRole('complementary', { name: 'Workspace navigation' })).toHaveCount(0);
  }
});

for (const destination of ['inbox', 'settings']) {
  test(`shared reconnect status stays visible on ${destination}`, async ({ page }) => {
    let disconnect!: () => void;
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    let first = true;
    // Disconnect only once the page has opened and subscribed; a socket closed
    // before it opens is a failed connect, which retries without the banner.
    let subscribed = false;
    page.on('websocket', (socket) =>
      socket.on('framesent', ({ payload }) => {
        if (JSON.parse(String(payload)).type === 'subscribe') subscribed = true;
      }),
    );
    await page.routeWebSocket('**/ws', async (route) => {
      if (!first) await gate;
      first = false;
      const server = route.connectToServer();
      disconnect = () => {
        route.close();
        server.close();
      };
    });
    try {
      await page.goto(`/#/${destination}`);
      await expect.poll(() => subscribed).toBe(true);
      disconnect();
      await expect(page.getByText('Reconnecting…', { exact: true })).toBeVisible();
      await page.screenshot({
        path: `.superpowers/sdd/2026-10-15-ui1-frontend-wiring/final-fix-artifacts/reconnecting-${destination}.png`,
        fullPage: true,
      });
    } finally {
      release();
    }
  });
}

test('Colleagues navigation has no extraneous global create listener warning', async ({ page }) => {
  const warnings: string[] = [];
  page.on('console', (message) => {
    if (
      message.type() === 'warning' &&
      message.text().includes('Extraneous non-emits event listeners (create)')
    )
      warnings.push(message.text());
  });
  await page.goto('/#/colleagues');
  await expect(page.getByRole('heading', { name: 'Colleagues', exact: true })).toBeVisible();
  await page.evaluate(() => new Promise(requestAnimationFrame));
  expect(warnings).toEqual([]);
});

test('every new workspace tab is named Studies, including when Studies is already open', async ({
  page,
}) => {
  await page.goto('/#/studies');
  const tabs = page.getByRole('tablist', { name: 'Workspace tabs' });
  for (const path of ['studies', 'teams', 'studies']) {
    await page.goto(`/#/${path}`);
    const before = await tabs.getByRole('tab').count();
    await page.getByRole('button', { name: 'New tab', exact: true }).click();
    await expect(page).toHaveURL(/#\/studies$/);
    await expect(tabs.getByRole('tab')).toHaveCount(before + 1);
    await expect(tabs.getByRole('tab', { selected: true })).toHaveAccessibleName('Studies');
    const title = tabs.getByRole('tab', { selected: true }).locator('span');
    await expect.poll(() => title.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await expect(tabs.getByRole('tab', { name: 'Tasks', exact: true })).toHaveCount(0);
  }
});

test('short workspace tab titles remain readable', async ({ page }) => {
  const tabs = page.getByRole('tablist', { name: 'Workspace tabs' });
  await page.goto('/#/studies');
  await page.getByRole('button', { name: 'New tab', exact: true }).click();
  for (const [path, name] of [
    ['studies', 'Studies'],
    ['coresearch', 'Coresearch'],
    ['machines', 'Machines'],
  ]) {
    await page.goto(`/#/${path}`);
    const tab = tabs.getByRole('tab', { selected: true });
    await expect(tab).toHaveAccessibleName(name);
    const title = tab.locator('span');
    await expect.poll(() => title.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    const container = tab.locator('..');
    await container.hover();
    const close = container.getByRole('button', { name: 'Close tab' });
    await expect(close).toBeVisible();
    await expect
      .poll(async () => {
        const labelRect = await title.boundingBox(),
          closeRect = await close.boundingBox();
        return !!labelRect && !!closeRect && labelRect.x + labelRect.width <= closeRect.x;
      })
      .toBe(true);
    await expect.poll(() => title.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  }
});
