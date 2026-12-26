// A proof from New proof to Proved over the real server, daemon and sandbox. The
// agent and Lean are stand-ins (server/internal/e2e/ui_proof_test.go), so these
// tests say nothing of what a real Lean accepts.
import { execFileSync } from 'node:child_process';
import { cpSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { SHIPPED, labMember, labSignIn, labUnship } from './lab';
import { expect, test } from './test';

const session = 'test-results/ui-lab/proofs-session.json';
const shots = 'test-results/ui-lab';
const asked = 'There are infinitely many primes.';
let workspace = '';

test.use({ storageState: session });
test.setTimeout(150_000);

// The lab's machine with a Lean belongs to Noor alone.
test.beforeAll(async ({ browser }) => {
  const context = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  await labSignIn(context.request, 'noor@lab.test');
  const me = await context.request.patch('/api/me', { data: { name: 'Noor', onboarded: true } });
  expect(me.status()).toBe(200);
  // The workspace gets the Proof Team that Lykeion ships.
  cpSync('server/internal/pack/shipped/Proof Team', join(SHIPPED, 'Proof Team'), {
    recursive: true,
  });
  try {
    const slug = `proof-lab-${Date.now()}`;
    const made = await context.request.post('/api/workspaces', {
      data: { name: 'Proof lab', slug },
    });
    expect(made.status()).toBe(201);
    workspace = (await made.json()).id;
  } finally {
    labUnship('Proof Team');
  }
  await context.storageState({ path: session });
  await context.close();
});

test.beforeEach(({ page }) =>
  page.addInitScript((id) => localStorage.setItem('lykeion.workspace', id), workspace),
);

// Lets the agents write the statement of a new proof, and opens it.
async function awaitingApproval(page: Page): Promise<string> {
  const headers = { 'X-Workspace-ID': workspace };
  const made = await page.request.post('/api/proofs', {
    headers,
    data: { asked, asked_in: 'words' },
  });
  expect(made.status(), await made.text()).toBe(201);
  const { id } = (await made.json()) as { id: string };
  await expect
    .poll(async () => (await proofOf(page.request, id)).status, { timeout: 90_000 })
    .toBe('approval');
  await page.goto(`/#/proofs/${id}`);
  await expect(status(page, 'Needs your approval')).toBeVisible();
  return id;
}

const proofOf = async (request: APIRequestContext, id: string) =>
  (
    await request.get(`/api/proofs/${id}`, { headers: { 'X-Workspace-ID': workspace } })
  ).json();
const status = (page: Page, label: string) =>
  page.locator('.proof-progress').getByText(label, { exact: true });
const pair = (page: Page, words: string | RegExp) =>
  page.locator('.pair').filter({ hasText: words });

async function download(page: Page, button: Locator): Promise<string> {
  const [file] = await Promise.all([page.waitForEvent('download'), button.click()]);
  return file.path();
}

test('a question becomes an approved statement, then a proof that anyone can download', async ({
  page,
}) => {
  await page.goto('/#/proofs');
  await expect(page.getByText('Prove a theorem and have Lean check it.')).toBeVisible();
  await page.getByRole('button', { name: 'New proof' }).click();
  const composer = page.getByRole('dialog', { name: 'New proof' });
  await composer.getByRole('textbox', { name: 'What do you want to prove?' }).fill(asked);
  await composer.getByRole('button', { name: 'Lean version: Lean 4.37.1' }).click();
  await expect(composer.getByText('Default. Ready')).toBeVisible();
  await page.keyboard.press('Escape');
  await composer.getByRole('button', { name: /^Create proof/ }).click();
  await expect(composer).toBeHidden();

  // The agents name it when they hand in the statement.
  const row = page.getByRole('table', { name: 'Proofs' }).getByRole('row').nth(1);
  await expect(row).toContainText('Proof Team');
  await expect(row).toContainText('Needs your approval', { timeout: 90_000 });
  await row.getByRole('link', { name: 'Infinitely many primes' }).click();

  await expect(pair(page, 'there is a prime that is at least n')).toContainText('n ≤ p');
  await expect(pair(page, 'A prime is a number above 1')).toContainText('def IsPrime');
  await expect(pair(page, '9 is not prime')).toContainText('theorem nine_not_prime');
  await expect(pair(page, 'Nat.exists_infinite_primes')).toContainText('Nat.Prime p');
  await expect(page.getByText('The agents say this statement has no assumptions.')).toBeVisible();

  await page.getByRole('button', { name: 'Ask for changes' }).click();
  const note = page.getByRole('dialog', { name: 'Ask for changes' });
  await note
    .getByRole('textbox', { name: 'What should change?' })
    .fill('Say that the prime is larger than n, not at least n.');
  await note.getByRole('button', { name: 'Ask for changes' }).click();
  await expect(note).toBeHidden();
  const changed = pair(page, 'there is a prime larger than n');
  await expect(changed).toContainText('n < p', { timeout: 90_000 });
  await expect(pair(page, 'at least n')).toHaveCount(0);

  await page.getByRole('button', { name: 'Approve statement' }).click();
  await expect(changed).toContainText('You approved this statement');
  await expect(status(page, 'Proved')).toBeVisible({ timeout: 90_000 });
  const result = page.getByRole('region', { name: 'Result' });
  await expect(result).toContainText('Lean checked a proof of the approved statement.');
  await expect(result).toContainText('Same statement and definitions you approved');
  await expect(result).toContainText('Lean 4.37.1, Mathlib 4.37.1');
  await expect(pair(page, 'What Mathlib calls a prime')).toContainText('Checked by Lean');
  await expect(page.getByRole('list', { name: 'Stages' })).toContainText('Proof, 2 of 2 steps');

  const zip = await download(page, page.getByRole('button', { name: 'Download Lean files' }));
  const file = (name: string) => execFileSync('unzip', ['-p', zip, name], { encoding: 'utf8' });
  expect(file('Statement.lean')).toContain('∃ p, n < p ∧ IsPrime p');
  expect(file('Solution.lean')).toContain('theorem Lykeion.result : Statement');
  expect(file('Solution.lean')).not.toContain('sorry');
  expect(file('Challenge.lean')).toContain('sorry');
  expect(file('lean-toolchain')).toBe('leanprover/lean4:v4.37.1\n');
  expect(file('README.md')).toContain('lake comparator --paranoid');
  const summary = await download(page, page.getByRole('button', { name: 'Download summary' }));
  expect(readFileSync(summary, 'utf8')).toMatch(/^# Proof #\d+: Proved\n/);

  await page.getByRole('link', { name: 'Back to proofs' }).click();
  await expect(row).toContainText('Proved');
});

test('the owner reads and approves with the keyboard alone', async ({ page }) => {
  await awaitingApproval(page);
  const approve = page.getByRole('button', { name: 'Approve statement' });
  const focused = () => approve.evaluate((el) => el === document.activeElement);
  for (let i = 0; i < 80 && !(await focused()); i++) await page.keyboard.press('Tab');
  await expect(approve).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(pair(page, 'at least n')).toContainText('You approved this statement');
  await expect(status(page, 'Proved')).toBeVisible({ timeout: 90_000 });
});

test('a colleague reads the statement but can’t answer for its owner', async ({
  page,
  browser,
}) => {
  const id = await awaitingApproval(page);
  const { open_decision: decision } = await proofOf(page.request, id);
  // An admin, whom a study’s Decision would accept.
  const colleague = await labMember(browser, page.request, workspace, 'admin');
  try {
    await colleague.page.goto(`/#/proofs/${id}`);
    await expect(status(colleague.page, 'Waiting for Noor')).toBeVisible();
    await expect(pair(colleague.page, 'at least n')).toContainText('n ≤ p');
    for (const name of ['Approve statement', 'Ask for changes', 'Change the statement'])
      await expect(colleague.page.getByRole('button', { name })).toHaveCount(0);
    const refused = await colleague.context.request.post(`/api/decisions/${decision.id}/decide`, {
      headers: { 'X-Workspace-ID': workspace },
      data: { option: 'approve' },
    });
    expect(refused.status(), await refused.text()).toBe(403);
    expect((await proofOf(page.request, id)).status).toBe('approval');
  } finally {
    await colleague.context.close();
  }
});

test('approval and result fit a 390 px screen', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('lykeion.sidebar-collapsed', 'true'));
  await page.setViewportSize({ width: 390, height: 844 });
  await awaitingApproval(page);
  const fits = async (name: string) => {
    for (const box of ['html', '.proof-scroll'])
      expect(
        await page.locator(box).evaluate((el) => el.scrollWidth - el.clientWidth),
        `${name}: ${box}`,
      ).toBeLessThanOrEqual(0);
    await page.screenshot({ path: `${shots}/proof-${name}-390.png` });
  };
  const statement = pair(page, 'at least n');
  const words = (await statement.locator('.pair-words').boundingBox())!;
  const lean = (await statement.locator('.pair-lean').boundingBox())!;
  expect(lean.y).toBeGreaterThanOrEqual(words.y + words.height);
  const approve = page.getByRole('button', { name: 'Approve statement' });
  await expect(approve).toBeInViewport({ ratio: 1 });
  await fits('approval');
  await approve.click();
  await expect(status(page, 'Proved')).toBeVisible({ timeout: 90_000 });
  await expect(page.getByRole('button', { name: 'Download Lean files' })).toBeInViewport({
    ratio: 1,
  });
  await fits('result');
});
