import { createHash } from 'node:crypto';
import { expect, test } from './test';
import { cowriteFixture } from './cowrite-editor-fixture';
import { installAristotleFixture } from './aristotle-fixture';
const stream = (content: string) =>
  `<< /Length ${content.length} >>\nstream\n${content}\nendstream`;
function pdf(
  objects = [
    '<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Kids [3 0 R] /Count 1 >>',
    '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>',
    '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>',
    stream('BT /F1 18 Tf 50 700 Td (A real Cowrite PDF) Tj ET'),
  ],
) {
  let s = '%PDF-1.4\n';
  const offsets = [0];
  objects.forEach((o, i) => {
    offsets.push(Buffer.byteLength(s));
    s += `${i + 1} 0 obj\n${o}\nendobj\n`;
  });
  const start = Buffer.byteLength(s);
  s += `xref\n0 ${offsets.length}\n0000000000 65535 f \n${offsets
    .slice(1)
    .map((n) => String(n).padStart(10, '0') + ' 00000 n \n')
    .join('')}trailer\n<< /Size ${offsets.length} /Root 1 0 R >>\nstartxref\n${start}\n%%EOF`;
  return Buffer.from(s);
}
test('Cowrite file previews have a rounded panel and a download header without tabs', async ({
  page,
}) => {
  await cowriteFixture(page);
  const svg = '<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>';
  const head = { n: 1, size: svg.length, file_id: 'figure' };
  await page.route('**/api/coresearch/projects/p/files', (route) =>
    route.fulfill({ json: [{ id: 'figure', path: 'figure.svg', head }] }),
  );
  await page.route('**/api/coresearch/projects/p/files/figure/versions', (route) =>
    route.fulfill({ json: [head] }),
  );
  await page.route('**/api/coresearch/projects/p/files/figure/versions/1/content', (route) =>
    route.fulfill({
      contentType: 'image/svg+xml',
      body: svg,
    }),
  );
  await page.goto('/#/coresearch/p/chat?file=figure.svg');
  const preview = page.getByRole('tabpanel', { name: 'Files', exact: true }).filter({
    has: page.getByRole('button', { name: 'Download', exact: true }),
  });
  await expect(preview).toBeVisible();
  await expect(preview.getByRole('tablist')).toHaveCount(0);
  await expect(preview).toHaveCSS('border-top-left-radius', '12px');
  const compiler = page.locator('.ms-pdf-body');
  await expect
    .poll(async () => (await preview.boundingBox())?.y)
    .toBe((await compiler.boundingBox())?.y);
  await page.evaluate(() => {
    const click = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function () {
      if (!this.hasAttribute('download')) return click.call(this);
      document.documentElement.dataset.downloadUrl = this.getAttribute('href') ?? '';
    };
  });
  await preview.locator('header').getByRole('button', { name: 'Download', exact: true }).click();
  await expect(page.locator('html')).toHaveAttribute(
    'data-download-url',
    '/api/coresearch/projects/p/files/figure/versions/1/content?download=1&workspace=lab',
  );
});
test('Cowrite edits, keeps an agent hunk, compiles actual PDF bytes and opens Versions', async ({
  page,
}) => {
  const f = await cowriteFixture(page);
  let built = false;
  let buildSource = '';
  const build = {
    id: 'build-1',
    project_id: 'p',
    seq: 1,
    requested_by: 'me',
    status: 'ok',
    sources: [{ file_id: 'main', path: 'main.tex', n: 1, sha256: 'sha', size: 30 }],
    has_pdf: true,
    has_log: true,
    has_synctex: false,
    pages: 1,
    created_at: '2026-10-28T10:00:00Z',
  };
  await page.route('**/api/coresearch/projects/p/builds', async (r) => {
    if (r.request().method() === 'POST') {
      built = true;
      buildSource = f.docs.get('main')!.text;
      await r.fulfill({ json: build });
    } else await r.fulfill({ json: built ? [build] : [] });
  });
  let pdfReads = 0;
  await page.route('**/api/coresearch/projects/p/builds/1.pdf', (r) => {
    pdfReads++;
    return r.fulfill({ contentType: 'application/pdf', body: pdf() });
  });
  await page.route('**/api/coresearch/projects/p/builds/1.log', (r) =>
    r.fulfill({ body: 'Output written on main.pdf (1 page).' }),
  );
  await page.route('**/api/coresearch/projects/p/versions', (r) =>
    r.fulfill({
      json: built
        ? [
            {
              id: 'v1',
              seq: 1,
              title: 'Build #1',
              by_user_id: 'me',
              build_id: 'build1',
              compiled_by_name: 'Ada Lovelace',
              contributor_names: ['Grace Hopper'],
              created_at: '2026-10-28T10:00:00Z',
              files: [{ file_id: 'main', path: 'main.tex', n: 1 }],
            },
          ]
        : [],
    }),
  );
  await page.goto('/#/coresearch/p/chat');
  const editor = page.locator('.cm-content');
  await expect(editor).toBeVisible();
  await editor.click();
  await page.keyboard.press('ControlOrMeta+End');
  await page.keyboard.insertText('Typed before compile.');
  await page.locator('.cm-settle-keep').click();
  await expect
    .poll(() => f.writes.some((w) => w.path.endsWith('/changes/pending/keep')))
    .toBe(true);
  await page.getByRole('button', { name: 'Compile', exact: true }).click();
  await expect.poll(() => buildSource).toContain('Typed before compile.');
  await expect(page.locator('.pdf-canvas')).toBeVisible();
  await expect(page.locator('.pdf-text-layer')).toContainText('A real Cowrite PDF');
  await expect(page.getByRole('textbox', { name: 'Page, of 1' })).toHaveValue('01');
  await page.getByRole('button', { name: 'Tools', exact: true }).click();
  await page.getByRole('tab', { name: 'Versions', exact: true }).click();
  await expect(page.getByTestId('manuscript-version')).toContainText('v1');
  await expect(page.getByTestId('manuscript-version')).toContainText('Compiled by Ada Lovelace');
  await expect(page.getByTestId('manuscript-version')).toContainText('Contributors: Grace Hopper');
  await expect(page.getByTestId('manuscript-version')).toHaveCount(1);
  const more = page.getByRole('button', { name: 'More for version 1' });
  await more.click();
  await expect(more).toHaveAttribute('aria-expanded', 'true');
  const restore = page.getByRole('menuitem', { name: 'Restore this version' });
  expect(
    await restore.evaluate((item) => {
      const { x, y, width, height } = item.getBoundingClientRect();
      return item.contains(document.elementFromPoint(x + width / 2, y + height - 2));
    }),
  ).toBe(true);
  // The PDF comes back as it was: a lone Tools button never stands in for the page and zoom.
  await page.evaluate(() => {
    const seen = ((window as any).lone = [] as number[]);
    const look = () => {
      if (document.querySelector('.ms-pane-head > .ms-tools')?.checkVisibility()) seen.push(1);
      requestAnimationFrame(look);
    };
    look();
  });
  await page.getByRole('button', { name: 'Close panel' }).click();
  await expect(page.getByRole('textbox', { name: 'Page, of 1' })).toBeVisible();
  await expect(page.locator('.pdf-text-layer')).toContainText('A real Cowrite PDF');
  expect(await page.evaluate(() => (window as any).lone.length)).toBe(0);
  expect(pdfReads).toBe(1);
});
test('A citation in the compiled PDF scrolls to its reference and a web link opens a new tab', async ({
  page,
}) => {
  await cowriteFixture(page);
  const build = {
    id: 'build1',
    seq: 1,
    status: 'ok',
    sources: [{ file_id: 'main', path: 'main.tex', n: 1, sha256: 'sha', size: 30 }],
    has_pdf: true,
    has_log: false,
    has_synctex: false,
    pages: 3,
    created_at: '2026-10-28T10:00:00Z',
  };
  const sheet = '/Type /Page /Parent 2 0 R /MediaBox [0 0 612 792]';
  await page.route('**/api/coresearch/projects/p/builds', (r) => r.fulfill({ json: [build] }));
  await page.route('**/api/coresearch/projects/p/builds/1.pdf', (r) =>
    r.fulfill({
      contentType: 'application/pdf',
      body: pdf([
        '<< /Type /Catalog /Pages 2 0 R /Names << /Dests << /Names [(cite.a) [5 0 R /XYZ 72 392 0]] >> >> >>',
        '<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>',
        `<< ${sheet} /Annots [
          << /Type /Annot /Subtype /Link /Rect [60 700 160 740] /A << /S /GoTo /D (cite.a) >> >>
          << /Type /Annot /Subtype /Link /Rect [60 640 160 680] /A << /S /URI /URI (https://example.org/paper) >> >>
        ] >>`,
        `<< ${sheet} >>`,
        `<< ${sheet} >>`,
      ]),
    }),
  );
  await page.goto('/#/coresearch/p/chat');
  const web = page.locator('a.pdf-link');
  await expect(web).toHaveAttribute('href', 'https://example.org/paper');
  await expect(web).toHaveAttribute('target', '_blank');
  await page.getByRole('button', { name: 'Go to page 3', exact: true }).click();
  await expect(page.getByRole('textbox', { name: 'Page, of 3' })).toHaveValue('03');
  await expect(page.locator('.pdf-page[data-page="3"] .pdf-marker')).toBeInViewport();
  expect(page.context().pages()).toHaveLength(1);
  // Opening and closing the tools leaves the reader on the same page, at the same size.
  const third = page.locator('.pdf-page[data-page="3"]');
  const before = await third.boundingBox();
  await page.getByRole('button', { name: 'Tools', exact: true }).click();
  await expect(third).toBeHidden();
  await page.getByRole('button', { name: 'Close panel' }).click();
  await expect(page.getByRole('textbox', { name: 'Page, of 3' })).toHaveValue('03');
  await expect(third).toBeInViewport();
  expect(await third.boundingBox()).toEqual(before);
});
test('Outline follows the actual cursor and completions read other paper files', async ({
  page,
}) => {
  const f = await cowriteFixture(page);
  f.docs.get('main')!.text = '\\section{First}\nText\n\\section{Second}\nMore text\n';
  f.docs.get('intro')!.text = '\\label{sec:evidence}\nEvidence';
  await page.goto('/#/coresearch/p/chat');
  const editor = page.locator('.cm-content');
  await expect(editor).toBeVisible();
  await editor.click();
  await page.keyboard.press('ControlOrMeta+End');
  await expect(page.getByRole('button', { name: 'Second', exact: true })).toHaveClass(/is-current/);
  await page.keyboard.insertText('\\cite{te');
  await page.keyboard.press('Control+Space');
  await expect(page.locator('.cm-tooltip-autocomplete')).toContainText('test');
});
test('the file outline folds, nests its subsections and resizes by its grip', async ({ page }) => {
  const f = await cowriteFixture(page);
  f.docs.get('main')!.text = Array.from(
    { length: 12 },
    (_, i) =>
      `\\section{Section ${i + 1}}\n\\subsection{Part ${i + 1}}\n\\subsubsection{Detail ${i + 1}}\n`,
  ).join('');
  await page.goto('/#/coresearch/p/chat');
  const outline = page.getByRole('region', { name: 'File outline' });
  const grip = page.getByRole('separator', { name: 'Resize the file outline' });
  const row = (name: string) => outline.getByRole('button', { name, exact: true });
  await expect(row('Detail 1')).toBeVisible();
  const height = async () => (await outline.boundingBox())!.height;
  const before = await height();
  const at = (await grip.boundingBox())!;
  await page.mouse.move(at.x + at.width / 2, at.y + at.height / 2);
  await page.mouse.down();
  await page.mouse.move(at.x + at.width / 2, at.y - 80, { steps: 4 });
  await page.mouse.up();
  expect(await height()).toBeGreaterThan(before + 60);
  const dragged = await height();
  await grip.press('ArrowDown');
  expect(await height()).toBeLessThan(dragged);
  const kept = await height();
  await row('Subsections of Section 2').click();
  await expect(row('Part 2')).toHaveCount(0);
  await expect(row('Part 1')).toBeVisible();
  // The outline scrolls on its own; the files stay put.
  await row('Detail 12').scrollIntoViewIfNeeded();
  await expect(page.getByRole('button', { name: 'main.tex', exact: true })).toBeInViewport();
  await outline.getByRole('button', { name: 'File outline' }).click();
  await expect(row('Section 1')).toHaveCount(0);
  await page.reload();
  await expect(outline).toBeVisible();
  await expect(row('Section 1')).toHaveCount(0);
  await outline.getByRole('button', { name: 'File outline' }).click();
  expect(Math.abs((await height()) - kept)).toBeLessThan(2);
});
test('a folder in the file list folds and opens again', async ({ page }) => {
  await cowriteFixture(page);
  await page.route('**/api/coresearch/projects/p/files', (route) =>
    route.fulfill({
      json: ['main.tex', 'Bibliografia/refs.bib', 'Images/figure.svg'].map((path, i) => ({
        id: ['main', 'bib', 'figure'][i],
        path,
        has_doc: i < 2,
        head: { n: 1, size: 30, file_id: path },
      })),
    }),
  );
  await page.goto('/#/coresearch/p/chat');
  const folder = page.getByRole('button', { name: 'Bibliografia', exact: true });
  const file = page.getByRole('button', { name: 'refs.bib', exact: true });
  await expect(file).toBeVisible();
  await folder.press('Enter');
  await expect(file).toHaveCount(0);
  await expect(folder).toHaveAttribute('aria-expanded', 'false');
  await expect(page.getByRole('button', { name: 'figure.svg', exact: true })).toBeVisible();
  await folder.press('Enter');
  await expect(file).toBeVisible();
});
test('New folder makes a folder that keeps, nests and takes files', async ({ page }) => {
  await cowriteFixture(page);
  const paths = ['main.tex'];
  await page.route('**/api/coresearch/projects/p/files', async (route) => {
    if (route.request().method() === 'POST')
      paths.push(/name="path"\r\n\r\n([^\r]+)/.exec(route.request().postData() ?? '')![1]!);
    await route.fulfill({
      json: paths.map((path) => ({
        id: path === 'main.tex' ? 'main' : path,
        path,
        has_doc: path === 'main.tex',
        head: { n: 1, size: 0, file_id: path },
      })),
    });
  });
  await page.goto('/#/coresearch/p/chat');
  const files = page.locator('.ms-files');
  const folder = (name: string) => files.getByRole('button', { name, exact: true });
  const name = async (value: string) => {
    const input = page.getByRole('textbox', { name: 'New folder', exact: true });
    await expect(input).toBeFocused();
    await input.fill(value);
    await input.press('Enter');
  };
  const choose = async (menu: string, item: string) => {
    await page.getByRole('button', { name: menu, exact: true }).click();
    await page.getByRole('menuitem', { name: item, exact: true }).click();
  };
  await choose('Add a file', 'New folder');
  await name('figures');
  await expect(folder('figures')).toBeVisible();
  await page.reload();
  await expect(folder('figures')).toBeVisible();
  await expect(files).not.toContainText('gitkeep');

  await folder('figures').hover();
  await choose('More — figures', 'New folder');
  await name('raw');
  await expect(folder('raw')).toBeVisible();
  expect((await folder('raw').boundingBox())!.x).toBeGreaterThan(
    (await folder('figures').boundingBox())!.x,
  );

  await folder('raw').hover();
  const chooser = page.waitForEvent('filechooser');
  await choose('More — figures/raw', 'Upload');
  await (
    await chooser
  ).setFiles({ name: 'plot.svg', mimeType: 'image/svg+xml', buffer: Buffer.from('<svg/>') });
  await expect(folder('plot.svg')).toBeVisible();
  expect(paths).toContain('figures/raw/plot.svg');

  await folder('figures').click();
  await expect(folder('raw')).toHaveCount(0);
  await expect(folder('plot.svg')).toHaveCount(0);

  await choose('Add a file', 'New folder');
  await name('main.tex');
  await expect(page.getByText('A file is already named main.tex')).toBeVisible();
});
test('command suggestions use the dark theme and the editor font', async ({ page }) => {
  await cowriteFixture(page);
  await page.addInitScript(() =>
    localStorage.setItem('lykeion.preferences', JSON.stringify({ theme: 'midnight' })),
  );
  await page.goto('/#/coresearch/p/chat');
  const editor = page.locator('.cm-content');
  await expect(editor).toBeVisible();
  await editor.click();
  await page.keyboard.press('ControlOrMeta+End');
  await page.keyboard.type('\\');
  const popup = page.locator('.cm-tooltip-autocomplete');
  await expect(popup).toContainText('\\begin{figure}');
  await expect(popup).toHaveCSS('background-color', 'rgb(15, 15, 15)');
  await expect(popup.locator('li').nth(1)).toHaveCSS('color', 'rgb(211, 99, 105)');
  await expect(popup.locator('li').nth(1)).toHaveCSS('font-family', /JetBrains Mono/);
});
for (const theme of ['midnight', 'dawn', 'pale'])
  test(`selected text in the paper stays readable in ${theme}`, async ({ page }) => {
    await cowriteFixture(page);
    await page.addInitScript(
      (id) => localStorage.setItem('lykeion.preferences', JSON.stringify({ theme: id })),
      theme,
    );
    await page.goto('/#/coresearch/p/chat');
    await page.locator('.cm-content').click();
    await page.keyboard.press('ControlOrMeta+A');
    await expect(page.locator('.cm-focused .cm-selectionBackground').first()).toBeVisible();
    const contrast = await page.evaluate(() => {
      const luminance = (color: string) => {
        const context = document.createElement('canvas').getContext('2d')!;
        context.fillStyle = color;
        context.fillRect(0, 0, 1, 1);
        const [r, g, b] = [...context.getImageData(0, 0, 1, 1).data].map((v) => {
          const c = v / 255;
          return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
        });
        return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
      };
      const ratio = (a: string, b: string) => {
        const [x, y] = [luminance(a), luminance(b)];
        return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
      };
      const style = (selector: string, pseudo?: string) =>
        getComputedStyle(document.querySelector(selector)!, pseudo);
      const selected = style('.cm-selectionBackground').backgroundColor;
      return {
        text: ratio(style('.cm-tex-command', '::selection').color, selected),
        paper: ratio(style('.manuscript-editor .cm-editor').backgroundColor, selected),
      };
    });
    // Readable at AAA, and still told apart from the paper around it.
    expect(contrast.text).toBeGreaterThanOrEqual(7);
    expect(contrast.paper).toBeGreaterThanOrEqual(1.3);
  });
test('a cursor saved before the paper got shorter does not raise an error while typing', async ({
  page,
}) => {
  const f = await cowriteFixture(page);
  await page.goto('/#/coresearch/p/chat');
  const editor = page.locator('.cm-content');
  await expect(editor).toBeVisible();
  await editor.click();
  await page.keyboard.press('ControlOrMeta+End');
  const past = f.docs.get('main')!.text.length + 3;
  let answered = 0;
  await page.route('**/docs/main/presence', async (route) => {
    // Typing while the answer is on its way leaves unsent text to map the cursor through.
    if (!answered) await page.keyboard.insertText('x');
    await route.fulfill({
      json: [{ user_id: 'other', name: 'Grace', anchor: past, head: past }],
    });
    answered++;
  });
  await expect.poll(() => answered).toBeGreaterThan(1);
  await expect(page.locator('.cm-ySelectionInfo')).toHaveText('Grace');
  await expect(page.locator('.tab-strip-error')).toHaveCount(0);
});
test('a backslash suggests the wider LaTeX vocabulary, and typing narrows it', async ({ page }) => {
  await cowriteFixture(page);
  await page.goto('/#/coresearch/p/chat');
  const editor = page.locator('.cm-content');
  await editor.click();
  await page.keyboard.press('ControlOrMeta+End');
  await page.keyboard.type('\\');
  const options = page.locator('.cm-tooltip-autocomplete li');
  await expect.poll(() => options.count()).toBeGreaterThan(500);
  await expect(options.first()).toContainText('\\begin{align}');
  await page.keyboard.type('alp');
  await expect(options.first()).toContainText('\\alpha');
  await expect(options.first()).toContainText('α');
  // A click, since CodeMirror ignores Enter for a moment after the list changes.
  await options.first().click();
  await expect(editor).toContainText('\\alpha');
  await page.keyboard.type(' \\begin{enum');
  await expect(options.first()).toContainText('\\begin{enumerate}');
  await options.first().click();
  await expect(editor).toContainText('\\end{enumerate}');
});
test('the error banner stays while saving fails and clears once it recovers', async ({ page }) => {
  const f = await cowriteFixture(page);
  await page.goto('/#/coresearch/p/chat');
  const editor = page.locator('.cm-content');
  await expect(editor).toBeVisible();
  f.setOffline(true);
  await editor.click();
  await page.keyboard.insertText('x');
  const banner = page.locator('.tab-strip-error');
  await expect(banner).toHaveText('offline');
  // Polling still works, and must not hide a save that has not gone through.
  let polls = 0;
  page.on('response', (r) => {
    if (r.url().endsWith('/docs/main/presence')) polls++;
  });
  await expect.poll(() => polls).toBeGreaterThan(2);
  await expect(banner).toHaveText('offline');
  f.setOffline(false);
  await expect(banner).toHaveCount(0);
});
test('the error banner clears when a save goes through, without waiting for a poll', async ({
  page,
}) => {
  const f = await cowriteFixture(page);
  await page.goto('/#/coresearch/p/chat');
  const editor = page.locator('.cm-content');
  await expect(editor).toBeVisible();
  // Without polling, only the save itself can clear the banner.
  await page.route('**/docs/main/presence', () => {});
  await page.waitForRequest('**/docs/main/presence');
  f.setOffline(true);
  await editor.click();
  await page.keyboard.insertText('x');
  const banner = page.locator('.tab-strip-error');
  await expect(banner).toHaveText('offline');
  f.setOffline(false);
  await page.keyboard.insertText('y');
  await expect(banner).toHaveCount(0);
});
test('the error banner clears once polling recovers', async ({ page }) => {
  await cowriteFixture(page);
  let down = true;
  await page.route('**/docs/main/presence', (route) =>
    down ? route.fulfill({ status: 503, json: { error: 'unreachable' } }) : route.fallback(),
  );
  await page.goto('/#/coresearch/p/chat');
  const banner = page.locator('.tab-strip-error');
  await expect(banner).toHaveText('unreachable');
  down = false;
  await expect(banner).toHaveCount(0);
});
test('Compile with no machine of the person online shows the no-machine state', async ({
  page,
}) => {
  await cowriteFixture(page);
  await page.route('**/api/coresearch/projects/p/builds', (r) =>
    r.request().method() === 'POST'
      ? r.fulfill({ status: 409, json: { error: 'no machine online', code: 'no_machine' } })
      : r.fulfill({ json: [] }),
  );
  await page.goto('/#/coresearch/p/chat');
  await page.getByRole('button', { name: 'Compile', exact: true }).click();
  await expect(page.getByText(/no machine online/)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Compile', exact: true })).toBeEnabled();
});
test('the selection toolbar opens for every new selection made by double-click', async ({
  page,
}) => {
  await cowriteFixture(page);
  await page.goto('/#/coresearch/p/chat');
  const editor = page.locator('.cm-content');
  await expect(editor).toContainText('paragraph');
  for (const word of ['Introduction', 'shared', 'paragraph']) {
    const box = await editor.evaluate((root, word) => {
      const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      for (let node = walker.nextNode(); node; node = walker.nextNode()) {
        const at = node.textContent!.indexOf(word);
        if (at < 0) continue;
        const range = document.createRange();
        range.setStart(node, at);
        range.setEnd(node, at + word.length);
        const r = range.getBoundingClientRect();
        return { x: r.left + r.width / 2, y: r.top + r.height / 2 };
      }
      throw new Error(`no ${word}`);
    }, word);
    await page.mouse.dblclick(box.x, box.y);
    await expect.poll(() => page.evaluate(() => window.getSelection()?.toString())).toBe(word);
    const bar = page.getByRole('toolbar', { name: 'Ask about the passage' });
    for (const name of ['Proofread', 'Comment', 'Edit with AI'])
      await expect(bar.getByRole('button', { name, exact: true })).toBeVisible();
  }
});
test('the selection toolbar stays whole beside a window edge', async ({ page }) => {
  const f = await cowriteFixture(page);
  // More lines than the editor shows, each with a word at the text's left edge.
  f.docs.get('main')!.text = 'homes for creativity\n'.repeat(60);
  await page.goto('/#/coresearch/p/chat');
  const editor = page.locator('.cm-content');
  await expect(editor).toContainText('homes');
  await page.getByRole('button', { name: 'Toggle left sidebar' }).click();
  await page.getByRole('button', { name: 'Collapse the conversation' }).click();
  const word = page.locator('.cm-line', { hasText: 'homes' }).nth(2);
  const bar = page.getByTestId('ms-sel');
  const inside = async () => {
    const at = (await bar.boundingBox({ timeout: 1000 }))!;
    const { width, height } = page.viewportSize()!;
    expect(at.x).toBeGreaterThanOrEqual(0);
    expect(at.y).toBeGreaterThanOrEqual(0);
    expect(at.x + at.width).toBeLessThanOrEqual(width);
    expect(at.y + at.height).toBeLessThanOrEqual(height);
  };
  const selectionTop = () =>
    page.evaluate(() => window.getSelection()!.getRangeAt(0).getBoundingClientRect().top);
  // Scrolling or resizing closes the bar, and the layout may still be settling.
  await expect(async () => {
    await word.dblclick({ position: { x: 20, y: 8 } });
    await inside();
  }).toPass();
  await bar.getByRole('button', { name: 'Edit with AI', exact: true }).click();
  await inside();
  // A passage that starts above what is scrolled into view.
  await word.click();
  await expect(bar).toHaveCount(0);
  await page.keyboard.press('ControlOrMeta+End');
  await expect(word).not.toBeInViewport();
  await page.keyboard.press('ControlOrMeta+A');
  await expect.poll(selectionTop).toBeLessThan(0);
  await expect(async () => {
    await editor.dispatchEvent('mouseup');
    await inside();
  }).toPass();
});
test('the session pill names the model by the label its runtime reported', async ({ page }) => {
  await cowriteFixture(page);
  let models = [{ value: 'sonnet', label: 'Sonnet 5.5' }];
  await page.route('**/api/runtimes', (r) =>
    r.fulfill({
      json: [{ id: 'own', owner_id: 'me', harness: 'claude', status: 'online', models }],
    }),
  );
  await page.route('**/api/coresearch/conversations', (r) =>
    r.fulfill({
      json: [
        {
          id: 'paper',
          owner_id: 'me',
          workspace_id: 'lab',
          project_id: 'p',
          chat_id: 'chat',
          title: 'Attention paper',
          snapshot_harness: 'claude',
          snapshot_model: 'sonnet',
        },
      ],
    }),
  );
  await page.goto('/#/coresearch/p/chat');
  await expect(page.getByRole('button', { name: 'Model: Sonnet 5.5', exact: true })).toBeVisible();
  models = [];
  await page.reload();
  await expect(page.getByRole('button', { name: 'Model: sonnet', exact: true })).toBeVisible();
});
test('the Cowrite session shows its runner default when there is no named model', async ({
  page,
}) => {
  await cowriteFixture(page);
  await page.route('**/api/runtimes', (route) => route.fulfill({ json: [] }));
  await page.goto('/#/coresearch/p/chat');
  await expect(
    page.getByRole('button', { name: 'CLI and model: Claude Code · Default (recommended)' }),
  ).toBeDisabled();
  await expect(page.getByText('No CLI available', { exact: true })).toHaveCount(0);
});
test('the model menu stays inside a 900 px viewport', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await installAristotleFixture(page, true);
  const models = Array.from({ length: 13 }, (_, i) => ({
    value: `m${i}`,
    label: i ? `Model ${i}` : 'Default (recommended)',
    description: 'A model the CLI reported',
  }));
  await page.route('**/api/runtimes', (r) =>
    r.fulfill({
      json: [{ id: 'own', owner_id: 'me', harness: 'claude', status: 'online', models }],
    }),
  );
  await page.goto('/#/coresearch/new');
  await page
    .getByRole('button', {
      name: 'CLI and model: Claude Code · Default (recommended)',
      exact: true,
    })
    .click();
  const menu = page.getByRole('dialog', { name: 'CLI and model', exact: true });
  await expect(menu).toBeVisible();
  const box = (await menu.boundingBox())!;
  expect(box.y).toBeGreaterThanOrEqual(0);
  expect(box.y + box.height).toBeLessThanOrEqual(900);
});
test('the drawer card summarises the pending proposal and reviews its hunks', async ({ page }) => {
  const f = await cowriteFixture(page);
  await page.goto('/#/coresearch/p/chat');
  const card = page.getByTestId('merge-changes');
  await expect(card).toContainText('1 file edited');
  await expect(page.getByTestId('merge-changes-file-main.tex')).toHaveText(
    'main.tex+2−21 pending · 1 superseded',
  );
  await card.getByRole('button', { name: 'Review', exact: true }).click();
  const dialog = page.getByRole('dialog', { name: 'Review changes' });
  await expect(dialog.getByTestId('merge-hunk-pending').getByTestId('merge-hunk-old')).toHaveText(
    'An',
  );
  await expect(dialog.getByTestId('merge-hunk-stale')).toContainText('Superseded');
  await dialog.getByTestId('merge-hunk-pending').getByRole('button', { name: 'Keep' }).click();
  await expect
    .poll(() => f.writes.some((w) => w.path.endsWith('/changes/pending/keep')))
    .toBe(true);
  await expect(dialog).toBeHidden();
  await expect(card).toBeHidden();
});
test('sending a message shows the spinner at once, below the edited files', async ({ page }) => {
  await cowriteFixture(page);
  const messages: Record<string, unknown>[] = Array.from({ length: 6 }, (_, i) => [
    { id: `t${i}`, kind: 'turn', body: `Question ${i}` },
    { id: `a${i}`, kind: 'reply', body: `Long answer ${i}. `.repeat(60) },
  ])
    .flat()
    .map((m, i) => ({
      ...m,
      chat_id: 'chat',
      agent_run_id: `run${Math.floor(i / 2)}`,
      status: 'completed',
      created_at: `2026-10-28T10:${10 + i}:00Z`,
    }));
  await page.route('**/chats/chat/messages', (r) => r.fulfill({ json: messages }));
  let accept = () => {};
  const accepted = new Promise<void>((resolve) => (accept = resolve));
  await page.route('**/chats/chat/turns', async (r) => {
    await accepted;
    messages.push({
      id: 'new',
      chat_id: 'chat',
      kind: 'turn',
      body: 'Hello agent',
      agent_run_id: 'new-run',
      status: 'running',
      created_at: '2026-10-28T11:00:00Z',
    });
    await r.fulfill({ status: 201, json: { id: 'new-run' } });
  });
  await page.goto('/#/coresearch/p/chat');
  const box = page.getByRole('textbox', { name: 'Message the agent' });
  await box.fill('Hello agent');
  await box.press('Enter');
  const status = page.locator('.run-status:has(.run-status-spinner)');
  await expect(status).toHaveText('Sending…');
  await expect(status).toBeInViewport({ ratio: 1 });
  accept();
  await expect(status).toHaveText('Working…');
  await expect(status).toBeInViewport({ ratio: 1 });
  await expect(page.getByTestId('merge-changes')).toBeAttached();
});
for (const [name, verdict] of [
  ['Undo all', 'undo'],
  ['Keep all', 'keep'],
] as const)
  test(`${name} settles every pending hunk of its file and no other`, async ({ page }) => {
    const f = await cowriteFixture(page);
    const [first] = f.changes;
    f.changes.push(
      { ...first, id: 'second', from_pos: 34, to_pos: 36 },
      { ...first, id: 'elsewhere', file_id: 'intro', from_pos: 0, to_pos: 4 },
    );
    await page.goto('/#/coresearch/p/chat');
    await page.getByTestId('merge-changes').getByRole('button', { name: 'Review' }).click();
    const dialog = page.getByRole('dialog', { name: 'Review changes' });
    await dialog.getByRole('button', { name: `${name} in main.tex` }).click();
    await expect(dialog.getByRole('button', { name: `${name} in main.tex` })).toBeHidden();
    await expect(dialog.getByRole('button', { name: `${name} in intro.tex` })).toBeEnabled();
    expect(f.writes.map((w) => w.path).filter((p) => p.includes('/changes/'))).toEqual(
      ['pending', 'second'].map((id) => `/api/coresearch/projects/p/changes/${id}/${verdict}`),
    );
  });
test('the session rail carries the rail buttons and the session title tab, and the navigation the workspace switcher', async ({
  page,
}) => {
  await cowriteFixture(page);
  await page.goto('/#/coresearch/p/chat');
  const rail = page.getByRole('complementary', { name: 'Project sidebar' });
  await expect(rail).toBeVisible();
  await expect(page.getByRole('tablist', { name: 'Workspace tabs' }).getByRole('tab')).toHaveText([
    'Paper',
  ]);
  await page.locator('.sidebar-brand:visible [aria-current=page]').click();
  const navigation = page.getByRole('complementary', { name: 'Workspace navigation' });
  await expect(navigation).toBeVisible();
  await expect(rail).toBeHidden();
  await expect(navigation.locator('.workspace-switch')).toHaveAccessibleDescription('Fixture lab');
  await navigation.locator('.workspace-switch').click();
  await expect(page.getByRole('menu', { name: 'Workspace' })).toBeVisible();
  await page.keyboard.press('Escape');
  await page.locator('.sidebar-brand:visible [aria-current=page]').click();
  await expect(rail.getByRole('tab', { name: 'Files' })).toBeVisible();
});
test('a manuscript upload whose connection drops can be retried without saving it twice', async ({
  page,
}) => {
  await cowriteFixture(page);
  const bytes = Buffer.from('%PDF-1.4 dropped');
  const files: unknown[] = [];
  let posts = 0;
  await page.route('**/api/coresearch/projects/p/files', async (route) => {
    if (route.request().method() === 'GET') return route.fulfill({ json: files });
    posts++;
    if (posts === 2)
      files.push({
        id: 'paper',
        path: 'paper.pdf',
        head: {
          n: 1,
          size: bytes.length,
          sha256: createHash('sha256').update(bytes).digest('hex'),
          created_at: '2026-01-01T00:00:00Z',
        },
      });
    return route.abort('connectionreset');
  });
  await page.goto('/#/coresearch/p/chat');
  await page
    .getByLabel('Upload manuscript files')
    .setInputFiles({ name: 'paper.pdf', mimeType: 'application/pdf', buffer: bytes });
  const uploads = page.getByRole('list', { name: 'File uploads' });
  await expect(uploads.getByRole('alert')).toHaveText(
    'paper.pdf — Connection lost while uploading',
  );
  const retry = uploads.getByRole('button', { name: 'Retry uploading paper.pdf' });
  await retry.click();
  await expect.poll(() => posts).toBe(2);
  await expect(retry).toBeVisible();
  // The second try was saved before its reply was lost: Retry finds it and sends nothing.
  await retry.click();
  await expect(uploads).toHaveCount(0);
  expect(posts).toBe(2);
});
test('a retry that cannot compare bytes says the newer version may be this upload', async ({
  page,
}) => {
  await cowriteFixture(page);
  await page.addInitScript(() => Object.defineProperty(crypto, 'subtle', { value: undefined }));
  const bytes = Buffer.from('%PDF-1.4 saved');
  const files: unknown[] = [];
  let posts = 0;
  await page.route('**/api/coresearch/projects/p/files', async (route) => {
    if (route.request().method() === 'GET') return route.fulfill({ json: files });
    posts++;
    files.push({ id: 'paper', path: 'paper.pdf', head: { n: 1, size: bytes.length, sha256: 'x' } });
    return route.abort('connectionreset');
  });
  await page.goto('/#/coresearch/p/chat');
  await page
    .getByLabel('Upload manuscript files')
    .setInputFiles({ name: 'paper.pdf', mimeType: 'application/pdf', buffer: bytes });
  const uploads = page.getByRole('list', { name: 'File uploads' });
  await uploads.getByRole('button', { name: 'Retry uploading paper.pdf' }).click();
  await expect(uploads.getByRole('alert')).toContainText('may be this upload');
  await expect(uploads.getByRole('button', { name: 'Retry uploading paper.pdf' })).toHaveCount(0);
  expect(posts).toBe(1);
});
