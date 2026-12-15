import { expect, test } from './test';
import { LAB, labCode, newStudy, openAgentTranscript } from './lab';

test('an owner shares a study, a reader outside the lab signs in to read it, and Stop sharing ends the link', async ({
  page,
  context,
  browser,
}) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  const study = await newStudy(page.request, `Shared reading ${Date.now()}?`);
  await page.goto(`/#/studies/${study.id}`);
  // The lab's scripted agent writes this before the study is shared.
  const said = 'Read the card; the lab script stops here.';
  const log = await openAgentTranscript(page);
  await expect(log.getByText(said, { exact: true }).first()).toBeVisible({ timeout: 30_000 });
  await log.getByRole('button', { name: 'Close full log' }).click();

  await page.getByRole('button', { name: 'Share', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Copy link' }).click();
  await expect(page.getByRole('status').filter({ hasText: 'Link copied' })).toBeVisible();
  const url = await page.evaluate(() => navigator.clipboard.readText());
  const token = /\/app\/#\/shared\/(lyks_[\w-]+)$/.exec(url)?.[1];
  expect(token).toBeTruthy();

  // A person who belongs to no workspace and never onboarded opens the link signed out.
  const email = `reader-${Date.now()}@lab.test`;
  const outsider = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  try {
    const reader = await outsider.newPage();
    const requests: string[] = [];
    reader.on('request', (r) => {
      if (new URL(r.url()).pathname.startsWith('/api/')) requests.push(new URL(r.url()).pathname);
    });
    await reader.goto(`/#/shared/${token}`);
    await expect(reader).toHaveURL(/#\/signin$/);
    expect((await page.request.post(`${LAB}/lab/auth-ip/reset`)).status()).toBe(204);
    await reader.getByRole('textbox', { name: 'Email' }).fill(email);
    await reader.getByRole('button', { name: 'Continue with email' }).click();
    await reader.getByRole('textbox', { name: 'Digit 1' }).click();
    await reader.keyboard.type(await labCode(outsider.request, email));
    await expect(reader).toHaveURL(new RegExp(`#/shared/${token}$`));
    expect(await reader.evaluate(() => sessionStorage.getItem('lykeion.invite'))).not.toBe(token);

    const title = study.title.replace(/\s+\[[a-z][0-9a-f]{12}\]$/i, '');
    await expect(reader.getByRole('heading', { level: 1 })).toHaveText(title);
    await expect(reader.getByText('Shared by Ana Ruiz from Beta-cell lab ·')).toBeVisible();
    await expect(reader.getByText(said, { exact: true }).first()).toBeVisible();
    await expect(
      reader.getByText('Inspect the study record', { exact: true }).first(),
    ).toBeVisible();
    // Step titles are plain lines; only Markdown's own code-copy buttons act.
    await expect(reader.locator('.shared-steps button, .shared-steps details')).toHaveCount(0);
    await expect(reader.locator('main button:not(.lyk-reading button)')).toHaveCount(0);
    expect(await reader.evaluate(() => 'transcriptUnsafe' in window)).toBe(false);
    await reader.waitForTimeout(500);
    await expect(reader).toHaveURL(new RegExp(`#/shared/${token}$`));
    expect(requests.filter((p) => p.startsWith('/api/shared/'))).toContain(`/api/shared/${token}`);
    expect(requests.some((p) => /^\/api\/(cards|records|projects)/.test(p))).toBe(false);
    await reader.screenshot({ path: 'test-results/ui-lab/shared-chat-reader.png', fullPage: true });

    page.once('dialog', (d) => d.accept());
    await page.getByRole('button', { name: 'Share', exact: true }).click();
    await page.getByRole('menuitem', { name: 'Share link…' }).click();
    await page.getByRole('button', { name: 'Stop sharing' }).click();
    await expect(page.getByRole('button', { name: 'Stop sharing' })).toHaveCount(0);

    await reader.reload();
    await expect(reader.getByText('This link is no longer shared.', { exact: true })).toBeVisible();
  } finally {
    await outsider.close();
  }
});
