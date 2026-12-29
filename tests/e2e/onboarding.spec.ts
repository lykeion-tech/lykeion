import { selectPicker } from './select-picker';
import { expect, test, type Page } from '@playwright/test';
import { labSignIn, withBuiltInTeams } from './lab';
import { releaseCards } from './release-cards';
test.use({ storageState: { cookies: [], origins: [] } });
const steps = ['Welcome', 'Research Profile', 'Laboratory', 'Customize', 'Agents', 'Machines'];
const shots = 'test-results/ui2-task16';
async function closeReleaseHighlights(page: Page) {
  if (releaseCards)
    await page.getByRole('button', { name: 'Close release highlights', exact: true }).click();
}
// Finishing onboarding marks the current release as seen.
async function expectNoReleaseHighlights(page: Page) {
  await expect(page.getByRole('complementary', { name: 'Chat', exact: true })).toBeVisible();
  await expect(page.getByRole('dialog', { name: 'What’s new in Lykeion' })).toBeHidden();
}
async function newcomer(page: Page, label: string) {
  await labSignIn(page.request, `onboarding-${label}@lab.test`);
  await page.goto('/#/onboarding');
  await expect(page.locator('.steps li')).toHaveText(steps);
}
test('six steps, Back and skips create a real workspace without a profile save', async ({
  page,
}) => {
  await newcomer(page, 'five');
  await page.getByRole('button', { name: 'Set up your lab' }).click();
  await page.getByRole('button', { name: 'Skip profile' }).click();
  await expect(page.getByRole('textbox', { name: 'Research context' })).toHaveCount(0);
  await expect(page.getByRole('combobox', { name: 'Your career stage' })).toHaveCount(0);
  await page.getByRole('textbox', { name: 'Workspace name' }).fill('Zebrafish lab');
  await expect(page.getByRole('textbox', { name: 'URL' })).toHaveValue('zebrafish-lab');
  await page.getByRole('textbox', { name: 'Card prefix' }).fill('ZFISH');
  await page.getByRole('button', { name: 'Create workspace' }).click();
  await expect(page.getByRole('heading', { name: 'Customize', exact: true })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Skills', exact: true })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Connectors', exact: true })).toBeVisible();
  await expect(page.getByRole('switch')).toHaveCount(0);
  await page.getByRole('button', { name: 'Back', exact: true }).click();
  await expect(page.locator('[aria-current=step]')).toHaveText('Laboratory');
  await page.getByRole('button', { name: 'Continue', exact: true }).click();
  await page.getByRole('button', { name: 'Skip', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Built-in agents', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Continue', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Machines' })).toBeVisible();
  await expect(page.getByText('lyk daemon start')).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Your lab is ready' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Enter workspace' }).click();
  await expect(page).toHaveURL(/#\/coresearch(?:\/|$)/);
  const me = await (await page.request.get('/api/me')).json();
  expect(me.onboarded_at).not.toBeNull();
  expect(me.career_stage).toBe('');
  const [ws] = await (await page.request.get('/api/workspaces')).json();
  expect(ws).toMatchObject({ display_prefix: 'ZFISH', research_context: '' });
});
test('failed workspace creation stays on Laboratory and retries once', async ({ page }) => {
  await newcomer(page, 'retry');
  await page.getByRole('button', { name: 'Set up your lab' }).click();
  await page.getByRole('button', { name: 'Skip profile' }).click();
  await page.getByRole('textbox', { name: 'Workspace name' }).fill('Retry lab');
  let failed = false;
  await page.route('**/api/workspaces', async (route) => {
    if (route.request().method() === 'POST' && !failed) {
      failed = true;
      await route.abort('failed');
    } else await route.continue();
  });
  await page.getByRole('button', { name: 'Create workspace' }).click();
  await expect(page.getByRole('alert')).toBeVisible();
  await expect(page.locator('[aria-current=step]')).toHaveText('Laboratory');
  expect(await (await page.request.get('/api/workspaces')).json()).toEqual([]);
  await page.getByRole('button', { name: 'Create workspace' }).click();
  await expect(page.locator('[aria-current=step]')).toHaveText('Customize');
  expect(await (await page.request.get('/api/workspaces')).json()).toHaveLength(1);
});

test('publishes the profile only after workspace confirmation and retries on the same workspace', async ({
  browser,
  page,
}) => {
  await newcomer(page, 'profile');
  await page.getByRole('button', { name: 'Set up your lab' }).click();
  await expect(page.locator('[aria-current=step]')).toHaveText('Research Profile');
  await expect(page.locator('textarea')).toHaveCount(1);
  await page
    .getByRole('textbox', { name: 'Professional background' })
    .fill('Longitudinal study design');
  await page.getByRole('button', { name: 'Add link' }).click();
  await page.getByRole('textbox', { name: 'Link 1' }).fill('https://example.org/research');
  await page.getByRole('button', { name: 'Save profile and continue' }).click();
  await page.getByRole('textbox', { name: 'Workspace name' }).fill('Research profile lab');
  await page.getByRole('button', { name: 'Create workspace' }).click();
  const publicationHeading = page.getByRole('heading', { name: 'Publish your research profile' });
  await expect(publicationHeading).toHaveCSS('font-size', '34px');
  await expect(publicationHeading).toHaveCSS('text-align', 'center');
  await expect(page.getByRole('heading', { name: 'Links to work' })).toHaveCSS(
    'text-align',
    'center',
  );
  await expect(page.getByText('Research profile lab', { exact: true })).toBeVisible();
  await expect(page.getByText('Longitudinal study design', { exact: true })).toBeVisible();

  const [workspace] = await (await page.request.get('/api/workspaces')).json();
  const me = await (await page.request.get('/api/me')).json();
  const path = `/api/workspaces/${workspace.id}/members/${me.id}/research-profile`;
  const headers = { 'X-Workspace-ID': workspace.id };
  expect(await (await page.request.get(path, { headers })).json()).toEqual({ profile: null });

  await page.route(`**/api/workspaces/${workspace.id}/research-profile`, (route) => route.abort(), {
    times: 1,
  });
  const publish = page.getByRole('button', { name: 'Publish profile and continue' });
  await publish.click();
  await expect(page.getByRole('alert')).toBeVisible();
  await publish.click();
  await expect(page.locator('[aria-current=step]')).toHaveText('Customize');
  expect(await (await page.request.get('/api/workspaces')).json()).toHaveLength(1);
  expect(await (await page.request.get(path, { headers })).json()).toMatchObject({
    profile: { identity: 'Longitudinal study design' },
  });
  await page.getByRole('button', { name: 'Skip', exact: true }).click();
  await page.getByRole('button', { name: 'Continue', exact: true }).click();
  await page.getByRole('button', { name: 'Enter workspace' }).click();
  await expect(page).toHaveURL(/#\/coresearch(?:\/|$)/);
  await expectNoReleaseHighlights(page);
  const peer = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  try {
    const email = 'onboarding-profile-viewer@lab.test';
    const invite = await page.request.post(`/api/workspaces/${workspace.id}/invitations`, {
      headers,
      data: { email, role: 'member' },
    });
    expect(invite.status()).toBe(201);
    const view = await peer.newPage();
    await labSignIn(view.request, email);
    expect(
      (await view.request.post(`/api/invitations/${(await invite.json()).token}/accept`)).status(),
    ).toBe(200);
    expect((await view.request.patch('/api/me', { data: { onboarded: true } })).status()).toBe(200);
    await view.goto(`/#/colleagues/${me.id}`);
    await closeReleaseHighlights(view);
    await expect(view.getByText('Longitudinal study design', { exact: true })).toBeVisible();

    await page.goto('/#/settings?tab=profile');
    await page
      .getByRole('textbox', { name: 'Professional background' })
      .fill('Updated longitudinal expertise.\n\nI can help design diary studies.');
    await page.getByRole('button', { name: 'Save profile', exact: true }).click();
    await expect(page.getByText('Profile updated in shared workspaces.')).toBeVisible();
    await expect
      .poll(() => view.locator('.profile-identity').innerText())
      .toBe('Updated longitudinal expertise.\n\nI can help design diary studies.');
  } finally {
    await peer.close();
  }
});

test('existing-member resume preserves saved career and context and Settings still edits career', async ({
  browser,
  page,
}) => {
  const owner = await browser.newContext({ storageState: 'test-results/ui-lab/session.json' });
  let workspace: { id: string; name: string } | undefined;
  try {
    const response = await owner.request.post('/api/workspaces', {
      data: { name: 'Member lab', slug: 'member-lab' },
    });
    expect(response.status()).toBe(201);
    workspace = await response.json();
    const ws = workspace!;
    expect(
      (
        await owner.request.patch(`/api/workspaces/${ws.id}`, {
          data: { research_context: 'Saved research context' },
        })
      ).status(),
    ).toBe(200);
    const email = 'onboarding-member@lab.test';
    const invitation = await owner.request.post(`/api/workspaces/${ws.id}/invitations`, {
      headers: { 'X-Workspace-ID': ws.id },
      data: { email, role: 'member' },
    });
    expect(invitation.status()).toBe(201);
    await labSignIn(page.request, email);
    expect(
      (
        await page.request.post(`/api/invitations/${(await invitation.json()).token}/accept`)
      ).status(),
    ).toBe(200);
    expect(
      (await page.request.patch('/api/me', { data: { career_stage: 'postdoc' } })).status(),
    ).toBe(200);
    await page.goto('/#/onboarding?step=workspace');
    await expect(page.locator('[aria-current=step]')).toHaveText('Laboratory');
    const writes: string[] = [];
    page.on('request', (r) => {
      if (r.method() === 'PATCH') writes.push(r.url());
    });
    await page.getByRole('radio', { name: ws.name, exact: true }).check();
    await page.getByRole('button', { name: 'Continue', exact: true }).click();
    // A member can't choose the built-in Teams, so there is no such step.
    await expect(page.locator('.steps li')).toHaveText(steps.filter((s) => s !== 'Agents'));
    await page.getByRole('button', { name: 'Skip', exact: true }).click();
    await expect(page.locator('[aria-current=step]')).toHaveText('Machines');
    expect(writes).toEqual([]);
    expect((await (await page.request.get('/api/me')).json()).career_stage).toBe('postdoc');
    expect(
      (await (await owner.request.get(`/api/workspaces/${ws.id}`)).json()).research_context,
    ).toBe('Saved research context');
    await page.getByRole('button', { name: 'Enter workspace' }).click();
    await expect(page).toHaveURL(/#\/coresearch(?:\/|$)/);
    await expectNoReleaseHighlights(page);
    await page.goto('/#/settings?tab=profile');
    await selectPicker(page.getByRole('combobox', { name: 'Your career stage' }), 'phd');
    await expect
      .poll(async () => (await (await page.request.get('/api/me')).json()).career_stage)
      .toBe('phd');
  } finally {
    if (workspace) await owner.request.delete(`/api/workspaces/${workspace.id}`);
    await owner.close();
  }
});
test('bypass without a workspace resumes at the new Laboratory step', async ({ page }) => {
  await newcomer(page, 'bypass');
  await page.getByRole('button', { name: "I've done this before" }).click();
  await expect(page.locator('[aria-current=step]')).toHaveText('Research Profile');
  await page.getByRole('button', { name: 'Skip profile' }).click();
  await expect(page).toHaveURL(/#\/onboarding\?step=workspace$/);
  await expect(page.locator('[aria-current=step]')).toHaveText('Laboratory');
});
test('library pages read real shared data with four palettes and reachable responsive actions', async ({
  page,
}) => {
  await labSignIn(page.request, 'onboarding-library@lab.test');
  const response = await page.request.post('/api/workspaces', {
    data: { name: 'Library lab', slug: 'library-lab' },
  });
  expect(response.status()).toBe(201);
  const ws = await response.json();
  const headers = { 'X-Workspace-ID': ws.id };
  expect(
    (
      await page.request.post('/api/skills', {
        headers,
        data: { name: 'library-introduction', description: 'A real workspace skill.' },
      })
    ).status(),
  ).toBe(201);
  const connectors = await (await page.request.get('/api/connectors', { headers })).json();
  expect((await page.request.patch('/api/me', { data: { onboarded: true } })).status()).toBe(200);
  await page.goto('/#/settings/preferences');
  await closeReleaseHighlights(page);
  const canvases: string[] = [];
  for (const palette of ['ash', 'midnight', 'dawn', 'pale']) {
    await page.goto('/#/settings/preferences');
    await page
      .getByRole('button', { name: palette[0]!.toUpperCase() + palette.slice(1), exact: true })
      .click();
    await expect(page.locator('html')).toHaveAttribute('data-palette', palette);
    await page.goto('/#/onboarding?step=workspace');
    await page.getByRole('radio', { name: ws.name, exact: true }).check();
    await page.getByRole('button', { name: 'Continue', exact: true }).click();
    await expect(page.getByText('library-introduction', { exact: true })).toBeVisible();
    await expect(page.getByText('A real workspace skill.', { exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Add skill' })).toHaveCount(0);
    canvases.push(
      await page.locator('.wizard .rail').evaluate((el) => getComputedStyle(el).backgroundColor),
    );
    await page.screenshot({ path: `${shots}/${palette}-wizard-skills.png` });
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    );
    await page.screenshot({ path: `${shots}/${palette}-wizard-skills-narrow.png` });
    await expect(page.getByRole('heading', { name: 'Connectors', exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(
      true,
    );
    await page.getByRole('button', { name: 'Continue', exact: true }).focus();
    await expect(page.getByRole('button', { name: 'Continue', exact: true })).toBeFocused();
    await page.screenshot({ path: `${shots}/${palette}-wizard-connectors-narrow.png` });
    await page.getByRole('button', { name: 'Back', exact: true }).click();
    await page.setViewportSize({ width: 1512, height: 982 });
  }
  expect(new Set(canvases).size).toBe(4);
  await page.getByRole('button', { name: 'Continue', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Connectors', exact: true })).toBeVisible();
  for (const connector of connectors) {
    const row = page
      .locator('.onboarding-card')
      .filter({ has: page.getByText(connector.name, { exact: true }) });
    await expect(row).toContainText(connector.purpose);
    if (connector.enabled) await expect(row).not.toContainText('Available');
    else await expect(row).toContainText(connector.reason);
  }
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await expect(page.locator('[aria-current=step]')).toHaveText('Customize');
  const next = page.getByRole('button', { name: 'Continue', exact: true });
  await next.focus();
  await expect(next).toBeFocused();
  await expect(next).toBeInViewport();
  await page.screenshot({ path: `${shots}/mobile-wizard-connectors.png` });
  await next.click();
  await expect(page.locator('[aria-current=step]')).toHaveText('Agents');
  await next.click();
  await expect(page.locator('[aria-current=step]')).toHaveText('Machines');
});

test('a failed prefix save retries the created workspace without creating a duplicate', async ({
  page,
}) => {
  await newcomer(page, 'prefix-retry');
  await page.getByRole('button', { name: 'Set up your lab' }).click();
  await page.getByRole('button', { name: 'Skip profile' }).click();
  await page.getByRole('textbox', { name: 'Workspace name' }).fill('Prefix retry lab');
  await page.getByRole('textbox', { name: 'Card prefix' }).fill('PREFIX');
  let fail = true;
  await page.route('**/api/workspaces/*', async (route) => {
    if (route.request().method() === 'PATCH' && fail) {
      fail = false;
      await route.abort('failed');
    } else await route.continue();
  });
  await page.getByRole('button', { name: 'Create workspace' }).click();
  await expect(page.getByRole('alert')).toBeVisible();
  await page.getByRole('button', { name: 'Continue', exact: true }).click();
  await expect(page.locator('[aria-current=step]')).toHaveText('Customize');
  const saved = await (await page.request.get('/api/workspaces')).json();
  expect(saved).toHaveLength(1);
  expect(saved[0].display_prefix).toBe('PREFIX');
});

test('a built-in Team turned off during setup is gone from Teams and can be turned back on', async ({
  page,
}) => {
  await newcomer(page, 'agents');
  await page.getByRole('button', { name: 'Set up your lab' }).click();
  await page.getByRole('button', { name: 'Skip profile' }).click();
  await page.getByRole('textbox', { name: 'Workspace name' }).fill('Own agents lab');
  await withBuiltInTeams(async () => {
    await page.getByRole('button', { name: 'Create workspace' }).click();
    await expect(page.locator('[aria-current=step]')).toHaveText('Customize');
  });
  await page.getByRole('button', { name: 'Continue', exact: true }).click();
  const grounding = page.getByRole('switch', { name: 'Grounding Team', exact: true });
  await expect(grounding).toBeChecked();
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await grounding.press('Space');
  await expect(grounding).not.toBeChecked();
  await expect(grounding).toContainText('You’ll choose your own agent or Team for Grounding.');
  await page.setViewportSize({ width: 1512, height: 982 });
  await page.getByRole('button', { name: 'Continue', exact: true }).click();
  await page.getByRole('button', { name: 'Enter workspace' }).click();
  await expect(page).toHaveURL(/#\/coresearch(?:\/|$)/);

  const listed = page.locator('main').getByText('Grounding Team', { exact: true });
  await page.goto('/#/teams');
  await expect(page.getByRole('heading', { name: 'Teams', exact: true })).toBeVisible();
  await expect(page.locator('main').getByText('Hypotheses Team', { exact: true })).toBeVisible();
  await expect(listed).toHaveCount(0);
  await page.goto('/#/settings/built-in-agents');
  await expect(grounding).not.toBeChecked();
  await grounding.click();
  await expect(grounding).toBeChecked();
  await page.goto('/#/teams');
  await expect(listed).toBeVisible();
});

for (const phase of ['create', 'list'] as const) {
  test(`a delayed real ${phase} response cannot retarget a later workspace visit`, async ({
    browser,
  }) => {
    const owner = await browser.newContext({ storageState: 'test-results/ui-lab/session.json' });
    const controlled = await owner.newPage();
    const created: string[] = [];
    let release!: () => void;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    let received!: () => void;
    const held = new Promise<void>((resolve) => {
      received = resolve;
    });
    try {
      const make = async (name: string) => {
        const response = await owner.request.post('/api/workspaces', {
          data: { name, slug: `${phase}-${Date.now()}-${Math.random().toString(36).slice(2, 7)}` },
        });
        expect(response.status()).toBe(201);
        const workspace = await response.json();
        created.push(workspace.id);
        return workspace;
      };
      const a = await make(`Onboarding A ${phase}`),
        b = await make(`Onboarding B ${phase}`);
      await controlled.addInitScript((ws) => localStorage.setItem('lykeion.workspace', ws), a.id);
      await controlled.goto('/#/onboarding?step=workspace');
      // The hold below must catch a refetch, not the list's first load: the
      // switcher can only offer B once the list has arrived.
      await expect(controlled.getByRole('radio', { name: b.name, exact: true })).toBeVisible();
      await controlled.getByRole('radio', { name: 'Create a new workspace' }).check();
      await controlled
        .getByRole('textbox', { name: 'Workspace name' })
        .fill(`Late workspace ${phase}`);
      let pending = true;
      await controlled.route('**/api/workspaces', async (route) => {
        const target = phase === 'create' ? 'POST' : 'GET';
        if (route.request().method() === 'POST') {
          const response = await route.fetch();
          const record = await response.json();
          created.push(record.id);
          if (phase === 'create' && pending) {
            pending = false;
            received();
            await gate;
          }
          await route.fulfill({ response });
        } else if (route.request().method() === target && pending) {
          pending = false;
          const response = await route.fetch();
          received();
          await gate;
          await route.fulfill({ response });
        } else await route.continue();
      });
      await controlled.getByRole('button', { name: 'Create workspace' }).click();
      await held;
      await controlled.goto('/#/studies');
      await controlled.locator('.workspace-switch').click();
      await controlled.getByRole('menuitem', { name: b.name, exact: false }).last().click();
      await expect(controlled.locator('.workspace-switch')).toHaveAccessibleDescription(b.name);
      release();
      await controlled.unrouteAll({ behavior: 'wait' });
      await controlled.evaluate(
        () => new Promise<void>((resolve) => requestAnimationFrame(() => resolve())),
      );
      await expect(controlled).toHaveURL(/#\/studies$/);
      await expect(controlled.locator('.workspace-switch')).toHaveAccessibleDescription(b.name);
      await expect(controlled.getByRole('heading', { name: 'Skills', exact: true })).toHaveCount(0);
    } finally {
      release();
      await controlled.unrouteAll({ behavior: 'wait' });
      for (const id of created) await owner.request.delete(`/api/workspaces/${id}`);
      await owner.close();
    }
  });
}

test('every step is wide and keeps Aristotle centred over the content', async ({ page }) => {
  const desktop = { width: 1440, height: 900 };
  const narrow = { width: 375, height: 800 };
  await page.setViewportSize(desktop);
  await newcomer(page, 'centred');
  const heading = page.locator('.content > h2');
  const checkHeading = async () => {
    await expect(heading).toHaveCSS('font-size', '34px');
    await expect(heading).toHaveCSS('text-align', 'center');
    await page.setViewportSize(narrow);
    await expect(heading).toHaveCSS('font-size', '21.75px');
    await expect(heading).toHaveCSS('text-align', 'center');
    expect(await heading.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
    await page.setViewportSize(desktop);
  };
  const check = async () => {
    const art = (await page.locator('.guide .aristotle-art').boundingBox())!;
    const name = (await page.locator('.guide > div').boundingBox())!;
    const content = (await page.locator('.content').boundingBox())!;
    expect(content.width).toBe(760);
    const centre = content.x + content.width / 2;
    expect(Math.abs((art.x + name.x + name.width) / 2 - centre)).toBeLessThan(2);
    expect(Math.abs(centre - 720)).toBeGreaterThan(50);
  };
  await check();
  const oneLine = async () => {
    const hero = page.getByRole('heading', { name: 'A lab for your next discovery.' });
    const box = (await hero.boundingBox())!;
    expect(box.height).toBeLessThan(50);
    expect(await hero.evaluate((h) => h.scrollWidth <= h.clientWidth)).toBe(true);
  };
  await oneLine();
  await page.setViewportSize(narrow);
  await oneLine();
  await page.setViewportSize(desktop);
  await checkHeading();
  await page.getByRole('button', { name: 'Set up your lab' }).click();
  await checkHeading();
  await page.getByRole('button', { name: 'Skip profile' }).click();
  await check();
  await checkHeading();
  await page.getByRole('textbox', { name: 'Workspace name' }).fill('Centred lab');
  await page.getByRole('textbox', { name: 'Card prefix' }).fill('CTR');
  await page.getByRole('button', { name: 'Create workspace' }).click();
  for (const title of ['Customize', 'Built-in agents', 'Machines']) {
    await expect(page.getByRole('heading', { name: title, exact: true })).toBeVisible();
    await check();
    await checkHeading();
    if (title === 'Customize') {
      for (const name of ['Skills', 'Connectors']) {
        await expect(page.getByRole('heading', { name, exact: true })).toHaveCSS(
          'text-align',
          'center',
        );
      }
      await expect(page.locator('.onboarding-card').first()).toBeVisible();
      await expect(page.locator('.onboarding-card .availability')).toHaveCount(0);
    }
    if (title !== 'Machines')
      await page.getByRole('button', { name: 'Continue', exact: true }).click();
  }
});
