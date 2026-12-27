import { expect, it } from 'vitest';
import { getDocument } from 'pdfjs-dist/legacy/build/pdf.mjs';
import type { PDFDocumentProxy } from 'pdfjs-dist';
import { pageLinks } from './pdf-render';

/** Page 1 carries the given link entries; page 2 is 400 × 700 points and holds
 *  the destination named `cite.a`, 100 points below its top. */
async function linksOf(...entries: string[]) {
  const objects = [
    '<< /Type /Catalog /Pages 2 0 R /Names << /Dests << /Names [(cite.a) [4 0 R /XYZ 72 600 0]] >> >> >>',
    '<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>',
    `<< /Type /Page /Parent 2 0 R /MediaBox [0 0 600 800] /Annots [${entries
      .map((entry) => `<< /Type /Annot /Subtype /Link /Rect [60 720 120 760] ${entry} >>`)
      .join(' ')}] >>`,
    '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 700] >>',
  ];
  let pdf = '%PDF-1.4\n';
  const offsets = objects.map((object, i) => {
    const at = pdf.length;
    pdf += `${i + 1} 0 obj\n${object}\nendobj\n`;
    return `${String(at).padStart(10, '0')} 00000 n \n`;
  });
  const xref = pdf.length;
  pdf += `xref\n0 5\n0000000000 65535 f \n${offsets.join('')}trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF`;
  const task = getDocument({ data: new TextEncoder().encode(pdf), verbosity: 0 });
  try {
    const doc = (await task.promise) as unknown as PDFDocumentProxy;
    return await pageLinks(doc, 1, (await doc.getPage(1)).getViewport({ scale: 1 }));
  } finally {
    await task.destroy();
  }
}

it('finds the page and height a named citation points to', async () => {
  const [link] = await linksOf('/A << /S /GoTo /D (cite.a) >>');
  expect(link).toMatchObject({ to: { page: 2, y: 100 }, left: 0.1, top: 0.05 });
  expect(link!.href).toBeUndefined();
});

it('reads a destination written in the link, by page reference or page index', async () => {
  const links = await linksOf('/Dest [4 0 R /FitH 650]', '/Dest [1 /XYZ 0 500 0]');
  expect(links.map((link) => link.to)).toEqual([
    { page: 2, y: 50 },
    { page: 2, y: 200 },
  ]);
});

it('names only the page when the destination gives no height', async () => {
  const links = await linksOf('/Dest [4 0 R /Fit]', '/Dest [4 0 R /XYZ null null null]');
  expect(links.map((link) => link.to)).toEqual([{ page: 2 }, { page: 2 }]);
});

it("keeps a height beyond the page's edge on the page", async () => {
  const [link] = await linksOf('/Dest [4 0 R /XYZ 0 900 0]');
  expect(link!.to).toEqual({ page: 2, y: 0 });
});

it('drops broken destinations and unsafe addresses without losing the other links', async () => {
  const links = await linksOf(
    '/Dest (cite.missing)',
    '/Dest [99 0 R /Fit]',
    '/Dest [7 /Fit]',
    '/A << /S /URI /URI (javascript:alert\\(1\\)) >>',
    '/A << /S /URI /URI (https://example.org/paper) >>',
  );
  expect(links.map((link) => link.href)).toEqual(['https://example.org/paper']);
});
