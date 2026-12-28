// @vitest-environment happy-dom
import { expect, it } from 'vitest';
import { officeText } from './office-text';
import { workbookSample, workbookSheets } from './xlsx-text';

// happy-dom looks names up by prefix; browsers use the namespace, as these files need.
const inNamespace = (root: Element | Document, namespace: string, name: string) =>
  [...root.getElementsByTagName('*')].filter(
    (e) => e.namespaceURI === namespace && e.localName === name,
  );
for (const node of [
  Element.prototype,
  Object.getPrototypeOf(new DOMParser().parseFromString('<x/>', 'application/xml')),
])
  node.getElementsByTagNameNS = function (
    this: Element | Document,
    namespace: string,
    name: string,
  ) {
    return inNamespace(this, namespace, name) as never;
  } as never;
Element.prototype.getAttributeNS = function (namespace, name) {
  for (const { name: declared, value } of this.ownerDocument.documentElement.attributes)
    if (declared.startsWith('xmlns:') && value === namespace)
      return this.getAttribute(`${declared.slice(6)}:${name}`);
  return null;
};

const MAIN = 'http://schemas.openxmlformats.org/spreadsheetml/2006/main';
const REL = 'http://schemas.openxmlformats.org/officeDocument/2006/relationships';
const PACKAGE = 'http://schemas.openxmlformats.org/package/2006/relationships';
const relation = (id: string, target: string, more = `Type="${REL}/worksheet"`) =>
  `<Relationship Id="${id}" Target="${target}" ${more}/>`;
const book = (sheets: string, relations: string, rows = '', strings?: string) => ({
  workbook: `<workbook xmlns="${MAIN}" xmlns:r="${REL}"><sheets>${sheets}</sheets></workbook>`,
  relationships: `<Relationships xmlns="${PACKAGE}">${relations}</Relationships>`,
  sheets: {
    'xl/worksheets/sheet1.xml': `<worksheet xmlns="${MAIN}"><sheetData>${rows}</sheetData></worksheet>`,
    'xl/worksheets/sheet2.xml': `<worksheet xmlns="${MAIN}"/>`,
  },
  ...(strings === undefined ? {} : { sharedStrings: `<sst xmlns="${MAIN}">${strings}</sst>` }),
});
const one = '<sheet name="Doses" sheetId="1" r:id="r1"/>';
const first = relation('r1', 'worksheets/sheet1.xml');
const cells = (rows: string, strings?: string) => {
  const parts = book(one, first, rows, strings);
  return workbookSample(parts as never, workbookSheets(parts as never)![0]!);
};

it('lists a workbook’s sheets in order, with the hidden ones marked', () => {
  const parts = book(
    `<sheet name="Later" sheetId="2" r:id="r2" state="hidden"/>${one}`,
    first + relation('r2', '/xl/worksheets/sheet2.xml'),
  );
  expect(workbookSheets(parts as never)).toEqual([
    { name: 'Later', path: 'xl/worksheets/sheet2.xml', hidden: true },
    { name: 'Doses', path: 'xl/worksheets/sheet1.xml', hidden: false },
  ]);
});

it.each([
  [
    'points outside the file',
    one,
    relation('r1', 'https://evil.test/x.xml', `Type="${REL}/worksheet" TargetMode="External"`),
  ],
  ['has two sheets on one file', `${one}<sheet name="Copy" sheetId="2" r:id="r1"/>`, first],
  ['names a sheet it does not hold', one, relation('r1', 'worksheets/sheet9.xml')],
  ['repeats a relationship', one, first + first],
  ['has a sheet without a name', '<sheet name="" sheetId="1" r:id="r1"/>', first],
])('does not preview a workbook that %s', (_, sheets, relations) => {
  expect(workbookSheets(book(sheets, relations) as never)).toBeUndefined();
});

it('reads every kind of cell where it stands', () => {
  expect(
    cells(
      '<row><c r="A1" t="s"><v>1</v></c><c r="C1"><v>2.5</v></c></row><row><c r="A2" t="b"><v>1</v></c><c r="B2"><f>A1*2</f><v>5</v></c><c r="C2"><f>NOW()</f></c></row><row><c r="A3" t="inlineStr"><is><t>note</t></is></c></row>',
      '<si><t>unused</t></si><si><r><t>Do</t></r><r><t>se</t></r></si>',
    ),
  ).toEqual({
    truncated: false,
    rows: [
      [
        { text: 'Dose', formula: false, missing: false },
        null,
        { text: '2.5', formula: false, missing: false },
      ],
      [
        { text: 'TRUE', formula: false, missing: false },
        { text: '5', formula: true, missing: false },
        { text: '', formula: true, missing: true },
      ],
      [{ text: 'note', formula: false, missing: false }, null, null],
    ],
  });
});

it('says when it shows only part of a sheet', () => {
  const far = cells('<row><c r="A1"><v>1</v></c></row><row><c r="A51"><v>2</v></c></row>')!;
  expect([far.rows.length, far.truncated]).toEqual([1, true]);
  const long = cells(`<row><c r="A1" t="str"><v>${'a'.repeat(2500)}</v></c></row>`)!;
  expect([long.rows[0]![0]!.text.length, long.truncated]).toEqual([2001, true]);
});

it.each([
  ['the same cell twice', '<row><c r="A1"><v>1</v></c><c r="A1"><v>2</v></c></row>'],
  ['a cell with no place', '<row><c r="nowhere"><v>1</v></c></row>'],
  ['a shared text that does not exist', '<row><c r="A1" t="s"><v>7</v></c></row>'],
  ['a truth value that is neither', '<row><c r="A1" t="b"><v>2</v></c></row>'],
])('shows nothing rather than a wrong table for %s', (_, rows) => {
  expect(cells(rows, '<si><t>x</t></si>')).toBeUndefined();
});

const WORD = 'http://schemas.openxmlformats.org/wordprocessingml/2006/main';
const DRAWING = 'http://schemas.openxmlformats.org/drawingml/2006/main';
const PRESENTATION = 'http://schemas.openxmlformats.org/presentationml/2006/main';
it('reads a document’s paragraphs with their tabs and line breaks', () => {
  const document = `<w:document xmlns:w="${WORD}"><w:body><w:p><w:r><w:t>Dose</w:t><w:tab/><w:t>5 mg</w:t><w:br/><w:t>daily</w:t></w:r></w:p><w:p/><w:p><w:r><w:t>End</w:t></w:r></w:p></w:body></w:document>`;
  expect(officeText({ document } as never, 'docx')).toEqual([['Dose\t5 mg\ndaily', 'End']]);
  expect(
    officeText({ document: document.replaceAll(WORD, 'urn:other') } as never, 'docx'),
  ).toBeUndefined();
  expect(officeText({} as never, 'docx')).toBeUndefined();
});

it('reads slides in the order they are shown', () => {
  const slide = (text: string) =>
    `<p:sld xmlns:p="${PRESENTATION}" xmlns:a="${DRAWING}"><a:p><a:r><a:t>${text}</a:t></a:r></a:p></p:sld>`;
  const parts = {
    presentation: `<p:presentation xmlns:p="${PRESENTATION}" xmlns:r="${REL}"><p:sldIdLst><p:sldId r:id="b"/><p:sldId r:id="a"/></p:sldIdLst></p:presentation>`,
    relationships: `<Relationships xmlns="${PACKAGE}">${relation('a', 'slides/slide1.xml', '')}${relation('b', 'slides/slide2.xml', '')}</Relationships>`,
    slides: { 'ppt/slides/slide1.xml': slide('Methods'), 'ppt/slides/slide2.xml': slide('Title') },
  };
  expect(officeText(parts as never, 'pptx')).toEqual([['Title'], ['Methods']]);
  expect(officeText({ ...parts, slides: {} } as never, 'pptx')).toBeUndefined();
});
