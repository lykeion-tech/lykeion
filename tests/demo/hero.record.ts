import { writeFileSync } from 'node:fs';
import { expect, test, type APIRequestContext, type Page } from '@playwright/test';
import { DEMO_LAB } from '../../playwright.demo.config';

// Plays the hero study through every stage on the real dashboard while
// Playwright records it. The demo lab writes each stage on cue (POST
// /lab/demo/step); everything on screen is the dashboard reacting live.
const EMAIL = 'ana@lab.test';
const STUDY = 'How does tree shade change street temperatures?';

async function signIn(request: APIRequestContext) {
  expect((await request.post('/auth/send-code', { data: { email: EMAIL } })).status()).toBe(204);
  const code = await (await request.get(`${DEMO_LAB}/lab/code?email=${EMAIL}`)).text();
  expect((await request.post('/auth/verify-code', { data: { email: EMAIL, code } })).status()).toBe(200);
  expect((await request.patch('/api/me', { data: { name: 'Maya Chen', onboarded: true } })).status()).toBe(200);
}

async function dismissHighlights(page: Page) {
  const highlights = page.getByRole('dialog', { name: 'What’s new in Lykeion' });
  if (await highlights.isVisible().catch(() => false))
    await highlights.getByRole('button', { name: 'Close release highlights' }).click();
}

test('record the hero study', async ({ browser }) => {
  // Sign in and settle first-run dialogs off camera.
  const setup = await browser.newContext();
  const setupPage = await setup.newPage();
  await signIn(setupPage.request);
  await setupPage.goto('/#/studies');
  await expect(setupPage.getByText(STUDY)).toBeVisible();
  await setupPage.waitForTimeout(1_000);
  await dismissHighlights(setupPage);
  const state = await setup.storageState();
  await setup.close();

  const context = await browser.newContext({
    storageState: state,
    recordVideo: { dir: 'test-results/demo/raw', size: { width: 1440, height: 900 } },
  });
  const page = await context.newPage();
  const opened = Date.now();
  const step = async (beat: number) =>
    expect((await page.request.post(`${DEMO_LAB}/lab/demo/step?beat=${beat}`)).status()).toBe(204);
  const hold = (ms: number) => page.waitForTimeout(ms);
  const column = (name: string) => page.locator('section, div').filter({ has: page.getByText(name, { exact: true }) });

  await page.goto('/#/studies');
  const card = page.getByText(STUDY);
  await expect(card).toBeVisible();
  await dismissHighlights(page);
  const boardShown = (Date.now() - opened) / 1000;
  await hold(1_500);

  // Grounding: the study starts, works, finishes; then it moves on.
  await step(0);
  await expect(page.getByText('Working').first()).toBeVisible();
  await hold(2_000);
  await step(1);
  await hold(800);
  await step(2);
  await expect(column('Hypotheses').getByText(STUDY).first()).toBeVisible();
  await hold(2_000);
  await step(3);
  await hold(800);
  await step(4);
  await expect(column('Experimentation').getByText(STUDY).first()).toBeVisible();
  await hold(1_800);

  // Into the study: earlier stages are already in Activity.
  await card.click();
  await expect(page.getByRole('heading', { name: STUDY })).toBeVisible();
  await expect(page.getByText('Hypotheses', { exact: false }).first()).toBeVisible();
  await hold(1_500);
  const toLatest = () =>
    page.evaluate(() => {
      const scroller = document.querySelector('.transcript-scroll');
      scroller?.scrollTo({ top: scroller.scrollHeight, behavior: 'smooth' });
    });
  await toLatest();
  await hold(1_200);
  await step(5);
  await expect(page.getByText('−2.8 °C').first()).toBeVisible();
  await toLatest();
  await hold(2_800);
  await step(6);
  await toLatest();
  await hold(1_500);
  await step(7);
  await expect(page.getByText('Study completed').first()).toBeAttached();
  await toLatest();
  await hold(3_500);

  const video = page.video();
  await context.close();
  writeFileSync(
    'test-results/demo/raw/take.json',
    JSON.stringify({ video: await video?.path(), start: boardShown }),
  );
});
