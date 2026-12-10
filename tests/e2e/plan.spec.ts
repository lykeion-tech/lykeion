import { labWorkspace } from './lab';
import { expect, test, type Page } from './test';

// The lab has plans off, so the plan routes are answered here.
const researcher = {
  on: true,
  plan: 'researcher',
  seats: 1,
  members: 1,
  pending: 0,
  read_only_at: null as string | null,
  read_only: false,
  jev: { available: false, on: false },
};
const lab = {
  ...researcher,
  plan: 'lab',
  seats: 10,
  members: 8,
  status: 'active',
  period: 'month',
  period_end: '2027-01-10T12:00:00Z',
};
async function answerPlan(page: Page, plan: object) {
  const asked: { path: string; body: Record<string, string> }[] = [];
  const ws = await labWorkspace(page.request);
  await page.route(`**/api/workspaces/${ws}/plan**`, async (route) => {
    const request = route.request();
    if (request.method() === 'GET') return route.fulfill({ json: plan });
    asked.push({ path: new URL(request.url()).pathname, body: request.postDataJSON() });
    return route.fulfill({ json: { url: 'https://checkout.stripe.com/c/test' } });
  });
  await page.route('https://checkout.stripe.com/**', (route) =>
    route.fulfill({ contentType: 'text/html', body: '<h1>Stripe</h1>' }),
  );
  return asked;
}
const fits = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth);
async function tabTo(page: Page, name: string) {
  for (let i = 0; i < 80; i++) {
    const at = await page.evaluate(
      () =>
        document.activeElement?.getAttribute('aria-label') || document.activeElement?.textContent,
    );
    if (at?.trim() === name) return;
    await page.keyboard.press('Tab');
  }
  throw new Error(`${name} cannot be reached with the keyboard`);
}

for (const width of [1280, 390]) {
  test(`an owner chooses a plan at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const asked = await answerPlan(page, researcher);
    await page.goto('/#/settings?tab=plan&plan=lab&period=year');
    const getLab = page.getByRole('button', { name: 'Get Lab, billed yearly' });
    await expect(getLab).toBeFocused();
    const plan = page.getByRole('region', { name: 'Plan' });
    await expect(plan).toContainText('$790 a year');
    expect(asked).toEqual([]);
    expect(await fits(page)).toBe(true);
    await page.screenshot({ path: `test-results/plan/researcher-${width}.png` });

    await page.getByRole('radio', { name: /Yearly/ }).press('ArrowLeft');
    await expect(plan).toContainText('$79 a month');
    await tabTo(page, 'Get Group, billed monthly');
    await tabTo(page, 'Get Lab, billed monthly');
    await page.keyboard.press('Enter');
    await expect(page.getByRole('heading', { name: 'Stripe' })).toBeVisible();
    expect(asked).toEqual([
      {
        path: expect.stringMatching(/\/plan\/checkout$/),
        body: { plan: 'lab', period: 'month', request_key: expect.any(String) },
      },
    ]);
  });

  test(`an owner reads their plan at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await answerPlan(page, lab);
    await page.goto('/#/settings?tab=plan');
    await expect(page.getByRole('region', { name: 'Plan' })).toContainText(
      '8 of 10 people · renews 10 January 2027',
    );
    await tabTo(page, 'Manage billing');
    expect(await fits(page)).toBe(true);
    await page.screenshot({ path: `test-results/plan/lab-${width}.png` });
  });

  test(`an owner turns included Jev on at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    const jev = { available: true, on: false };
    await answerPlan(page, { ...lab, jev });
    const ws = await labWorkspace(page.request);
    const sent: object[] = [];
    await page.route(`**/api/workspaces/${ws}/plan/jev`, (route) => {
      sent.push(route.request().postDataJSON());
      return route.fulfill({
        json: { ...lab, jev: { ...jev, on: true, used: 1204, limit: 5000 } },
      });
    });
    await page.goto('/#/settings?tab=plan');
    const jevSwitch = page.getByRole('switch', { name: 'Included Jev' });
    await expect(jevSwitch).not.toBeChecked();
    await tabTo(page, 'Included Jev');
    await page.keyboard.press('Space');
    const ask = page.getByRole('dialog', { name: 'Turn on included Jev?' });
    await expect(ask).toContainText('TypeSafe AI, Inc. in the United States');
    expect(await fits(page)).toBe(true);
    await page.screenshot({ path: `test-results/plan/jev-ask-${width}.png` });
    await page.keyboard.press('Escape');
    await expect(ask).toBeHidden();
    await expect(jevSwitch).toBeFocused();
    expect(sent).toEqual([]);

    await page.keyboard.press('Space');
    await ask.getByRole('button', { name: 'Turn on' }).press('Enter');
    await expect(jevSwitch).toBeChecked();
    await expect(jevSwitch).toBeFocused();
    expect(sent).toEqual([{ on: true }]);
    await expect(page.getByText('1,204 of 5,000 requests used this month')).toBeVisible();
    expect(await fits(page)).toBe(true);
    await page.screenshot({ path: `test-results/plan/jev-on-${width}.png` });
  });

  test(`everyone sees that the workspace is over its plan at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await answerPlan(page, {
      ...lab,
      plan: 'group',
      seats: 5,
      read_only_at: '2026-12-24T12:00:00Z',
    });
    for (const path of ['studies', 'coresearch', 'decisions', 'settings?tab=general']) {
      await page.goto(`/#/${path}`);
      const banner = page.getByText('This workspace has 8 people and its plan allows 5.');
      await expect(banner).toBeVisible();
      await expect(banner).toContainText('It becomes read-only on 24 December.');
      expect(await fits(page)).toBe(true);
      await page.screenshot({
        path: `test-results/plan/banner-${path.split('?')[0]}-${width}.png`,
      });
    }
    await page.getByRole('link', { name: 'See plans' }).press('Enter');
    await expect(page.getByRole('button', { name: 'Manage billing' })).toBeVisible();
  });

  test(`inviting into a full workspace explains why at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await answerPlan(page, { ...lab, plan: 'group', seats: 5, members: 5 });
    await page.route('**/invitations', (route) =>
      route.request().method() === 'POST'
        ? route.fulfill({
            status: 402,
            json: {
              error: 'This workspace has as many people as its plan allows.',
              code: 'plan_full',
            },
          })
        : route.continue(),
    );
    await page.goto('/#/colleagues');
    await page.getByRole('button', { name: 'Invite' }).click();
    const dialog = page.getByRole('dialog', { name: 'Invite a colleague' });
    await dialog.getByRole('textbox', { name: 'Email' }).fill('new@lab.test');
    await dialog.getByRole('button', { name: 'Send invitation' }).click();
    await expect(dialog.getByRole('alert')).toContainText(
      'This workspace has as many people as its plan allows.',
    );
    expect(await fits(page)).toBe(true);
    await page.screenshot({ path: `test-results/plan/invite-${width}.png` });
    await dialog.getByRole('link', { name: 'See plans' }).press('Enter');
    await expect(page).toHaveURL(/settings\?tab=plan$/);
    await expect(dialog).toHaveCount(0);
  });
}
