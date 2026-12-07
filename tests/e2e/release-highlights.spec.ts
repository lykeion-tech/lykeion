import { expect, test } from '@playwright/test';
import { releaseCards as titles, version } from './release-cards';

for (const { renderer, previous } of [
  { renderer: 'web', previous: null },
  { renderer: 'web', previous: '0.0.0' },
  { renderer: 'desktop', previous: null },
]) {
  test(`opens centered release highlights on ${renderer} with ${previous ? 'an older version' : 'no release history'}`, async ({
    page,
  }) => {
    if (renderer === 'desktop')
      await page.addInitScript(() =>
        Object.defineProperty(window, 'lykeionDesktop', { value: {} }),
      );
    await page.goto('/#/studies');
    const { id } = await (await page.request.get('/api/me')).json();
    const key = `lykeion.releaseHighlights:${id}`;
    await page.evaluate(
      ({ key, previous }) => {
        if (previous === null) localStorage.removeItem(key);
        else localStorage.setItem(key, previous);
      },
      { key, previous },
    );
    await page.reload();

    const dialog = page.getByRole('dialog', { name: 'What’s new in Lykeion' });
    if (!titles) {
      // A bugfix release ships without cards: nothing opens.
      await expect(page.getByRole('heading', { name: 'Studies', exact: true })).toBeVisible();
      await expect(dialog).toBeHidden();
      return;
    }
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText(`Version ${version}`, { exact: true })).toBeVisible();
    const bounds = (await dialog.boundingBox())!;
    const viewport = page.viewportSize()!;
    expect(bounds.x + bounds.width / 2).toBeCloseTo(viewport.width / 2, 0);
    expect(bounds.y + bounds.height / 2).toBeCloseTo(viewport.height / 2, 0);

    for (const [index, title] of titles.entries()) {
      await expect(dialog.getByRole('heading', { name: title })).toBeVisible();
      if (index < titles.length - 1) await dialog.getByRole('button', { name: 'Next' }).click();
    }
    await dialog.getByRole('button', { name: 'Done' }).click();
    await expect(dialog).toBeHidden();
    expect(await page.evaluate((key) => localStorage.getItem(key), key)).toBe(version);
    await page.reload();
    await expect(page.getByRole('heading', { name: 'Studies', exact: true })).toBeVisible();
    await expect(dialog).toBeHidden();
  });
}
