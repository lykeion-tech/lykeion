import { mkdirSync, writeFileSync } from 'node:fs';
import { expect, test, type APIRequestContext, type Locator, type Page } from '@playwright/test';
import { DEMO_LAB } from '../../playwright.demo.config';

// Plays the demo lab's studies on the real dashboard while capturing it at 2x.
// The lab writes each beat on cue (POST /lab/demo/step); everything on screen
// is the dashboard reacting live. The recorder logs only the pointer's path
// and the camera marks; scripts/hero-camera.mjs draws and follows them.
const EMAIL = 'ana@lab.test';
const HERO = 'How does tree shade change street temperatures?';
const OUT = 'test-results/demo';
const VIEW = { width: 1440, height: 900 };

type Box = { x: number; y: number; width: number; height: number };
type Shot = { t: number; box: Box; ease: number };
type Move = { t0: number; t1: number; x0: number; y0: number; x1: number; y1: number };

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
  await expect(setupPage.getByText(HERO)).toBeVisible();
  await setupPage.waitForTimeout(800);
  await dismissHighlights(setupPage);
  const state = await setup.storageState();
  await setup.close();

  const context = await browser.newContext({ storageState: state, viewport: VIEW, deviceScaleFactor: 2 });
  const page = await context.newPage();
  await page.goto('/#/studies');
  await expect(page.getByText(HERO)).toBeVisible();
  await dismissHighlights(page);
  // Open on the stages: the board scrolls so Grounding is the first column.
  await page.getByRole('region', { name: 'Grounding', exact: true }).evaluate((grounding) => {
    let el = grounding.parentElement;
    while (el && el.scrollWidth <= el.clientWidth) el = el.parentElement;
    if (el) el.scrollLeft = (grounding as HTMLElement).offsetLeft - 12;
  });
  await page.mouse.move(1180, 700);
  await page.waitForTimeout(400);

  // Capture continuously at device resolution; a CDP screencast or screenshot
  // would send CSS-size frames.
  mkdirSync(`${OUT}/frames`, { recursive: true });
  const frames: { file: string; t: number }[] = [];
  let capturing = true;
  const capture = (async () => {
    while (capturing) {
      const t = Date.now() / 1000;
      const file = `${OUT}/frames/${String(frames.length).padStart(5, '0')}.jpg`;
      await page.screenshot({ path: file, type: 'jpeg', quality: 92 });
      frames.push({ file, t });
    }
  })();
  const shots: Shot[] = [];
  const full: Box = { x: 0, y: 0, ...VIEW };
  const shot = (box: Box, ease = 0.9) => shots.push({ t: Date.now() / 1000, box, ease });
  const moves: Move[] = [];
  const clicks: number[] = [];
  let pointer = { x: 1180, y: 700 };
  const glide = async (x: number, y: number, ms: number) => {
    const t0 = Date.now() / 1000;
    await page.mouse.move(x, y, { steps: Math.max(1, Math.round(ms / 25)) });
    await page.waitForTimeout(Math.max(0, ms - (Date.now() / 1000 - t0) * 1000));
    moves.push({ t0, t1: Date.now() / 1000, x0: pointer.x, y0: pointer.y, x1: x, y1: y });
    pointer = { x, y };
  };
  const around = async (locators: Locator[], pad = 40): Promise<Box> => {
    const boxes = (await Promise.all(locators.map((l) => l.boundingBox()))).filter((b): b is Box => !!b);
    const x = Math.min(...boxes.map((b) => b.x)) - pad, y = Math.min(...boxes.map((b) => b.y)) - pad;
    const right = Math.max(...boxes.map((b) => b.x + b.width)) + pad;
    const bottom = Math.max(...boxes.map((b) => b.y + b.height)) + pad;
    return { x, y, width: right - x, height: bottom - y };
  };
  const step = async (beat: number) =>
    expect((await page.request.post(`${DEMO_LAB}/lab/demo/step?beat=${beat}`)).status()).toBe(204);
  const beat = async (n: number, ms: number) => {
    await step(n);
    await page.waitForTimeout(ms);
  };
  const column = (name: string) => page.getByRole('region', { name, exact: true });

  // The whole board, everyone working.
  shot(full, 0);
  await page.waitForTimeout(1_200);

  // Close in on the early stages while studies start, finish and move.
  shot(await around([column('Grounding'), column('Hypotheses')], 16));
  await page.waitForTimeout(700);
  await beat(0, 900); // hero starts
  await beat(1, 500);
  await beat(2, 700); // paving moves to Experimentation
  await beat(3, 600); // replication done
  await beat(4, 500);
  await beat(5, 900); // hero moves to Hypotheses
  await beat(6, 400);
  await beat(7, 800); // air quality follows to Hypotheses

  // Pan to the later stages as work lands there.
  shot(await around([column('Hypotheses'), column('Experimentation'), column('Validation')], 16));
  await page.waitForTimeout(600);
  await beat(8, 400);
  await beat(9, 800); // erosion moves to Validation
  await beat(10, 400);
  await beat(11, 900); // hero moves to Experimentation

  // Pull back, then the pointer opens the hero study.
  shot(full);
  await page.waitForTimeout(700);
  const card = column('Experimentation').getByText(HERO);
  const target = (await card.boundingBox())!;
  await glide(target.x + target.width * 0.4, target.y + target.height / 2, 1_100);
  await page.waitForTimeout(250);
  clicks.push(Date.now() / 1000);
  await card.click();
  await expect(page.getByRole('heading', { name: HERO })).toBeVisible();
  await glide(1300, 760, 700);
  await page.waitForTimeout(700);

  // Inside the study: results land in Activity and the camera leans in.
  const scroller = page.locator('.transcript-scroll');
  const toLatest = () =>
    scroller.evaluate((el) => el.scrollTo({ top: el.scrollHeight, behavior: 'smooth' }));
  await toLatest();
  await page.waitForTimeout(600);
  await beat(12, 300);
  await expect(page.getByText('−2.8 °C').first()).toBeVisible();
  await toLatest();
  await page.waitForTimeout(500);
  shot(await around([page.getByRole('table').last()], 60));
  await page.waitForTimeout(2_200);
  shot(full);
  await beat(13, 300);
  await toLatest();
  await page.waitForTimeout(1_200);
  await beat(14, 300);
  await expect(page.getByText('Verdict.').first()).toBeVisible();
  await toLatest();
  await page.waitForTimeout(500);
  shot(await around([page.getByRole('article').filter({ hasText: 'Verdict.' })], 40));
  await page.waitForTimeout(2_400);
  shot(full);
  await page.waitForTimeout(1_400);

  const end = Date.now() / 1000;
  capturing = false;
  await capture;
  await context.close();
  writeFileSync(`${OUT}/take.json`, JSON.stringify({ view: VIEW, scale: 2, frames, shots, end, pointer: { start: { x: 1180, y: 700 }, moves, clicks } }, null, 1));
});
