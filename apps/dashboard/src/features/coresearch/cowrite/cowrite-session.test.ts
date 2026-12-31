// @vitest-environment happy-dom
import { gzipSync } from 'node:zlib';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { ChangeSet, Text } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import {
  allOf,
  answer,
  button,
  closeLab,
  field,
  fill,
  hasButton,
  key,
  me,
  one,
  openLab,
  page,
  press,
  refuse,
  sent,
  settle,
  type LabRequest,
} from '../../../../../../tests/lab';
import type { Change, Doc, DocStep } from './types';

const at = '2026-12-01T09:00:00Z';
// pdf.js draws on a canvas and in a worker; this stands in for the paper it opens.
const paper = {
  numPages: 3,
  getPage: async (n: number) => ({
    getViewport: ({ scale }: { scale: number }) => ({
      scale,
      width: 600 * scale,
      height: 800 * scale,
      convertToViewportPoint: (x: number, y: number) => [x * scale, (800 - y) * scale],
    }),
    render: () => ({ promise: Promise.resolve(), cancel() {} }),
    getTextContent: async () => ({ items: [] }),
    getAnnotations: async () =>
      n === 1
        ? [
            { subtype: 'Link', rect: [0, 0, 60, 80], url: 'https://doi.test/10' },
            { subtype: 'Link', rect: [0, 0, 60, 80], url: 'javascript:alert(1)' },
            { subtype: 'Link', rect: [0, 0, 60, 80], dest: [1, { name: 'XYZ' }, 0, 700] },
          ]
        : [],
  }),
  getPageIndex: async (n: number) => n,
};
let opened: () => Promise<unknown> = async () => paper;
vi.mock('./lib/pdf-render', async (real) => ({
  ...(await real<typeof import('./lib/pdf-render')>()),
  loadPdfjs: async () => ({
    AnnotationMode: { DISABLE: 0 },
    TextLayer: class {
      async render() {}
      cancel() {}
    },
    getDocument: () => ({ promise: opened(), destroy: async () => {} }),
  }),
}));

const file = (id: string, path: string, over = {}) => ({
  id,
  path,
  has_doc: /\.(tex|bib)$/.test(path),
  head: { n: 1, size: 3, sha256: 'x', created_at: at },
  ...over,
});
const project = (over = {}) => ({
  id: 'p1',
  workspace_id: 'w1',
  name: 'Sleep paper',
  mode: 'cowrite',
  conversation_owner_id: 'u1',
  python_version: null,
  created_by: 'u1',
  created_at: at,
  archived_at: null,
  updated_at: at,
  role: 'owner',
  ...over,
});
const chat = (over = {}) => ({
  id: 'h1',
  workspace_id: 'w1',
  project_id: 'p1',
  owner_id: 'u1',
  mode: 'cowrite',
  cli: 'claude',
  daemon_id: null,
  kernel_request: null,
  kernel_request_seq: 0,
  created_at: at,
  ...over,
});
const change = (over: Partial<Change> = {}): Change => ({
  id: 'x1',
  workspace_id: 'w1',
  proposal_id: 'q1',
  file_id: 'f1',
  from_pos: 0,
  to_pos: 5,
  removed_text: '',
  file_action: '',
  status: 'pending',
  decided_by: null,
  decided_at: null,
  created_at: at,
  ...over,
});
const build = (over = {}) => ({
  id: 'b1',
  project_id: 'p1',
  seq: 4,
  requested_by: 'u1',
  status: 'ok',
  sources: [],
  has_pdf: true,
  has_log: true,
  has_synctex: true,
  pages: 3,
  failure_reason: null,
  created_at: at,
  started_at: at,
  finished_at: at,
  ...over,
});
const source = 'Sleep helps memory.\n\\section{Methods}\nWe slept.\n\\section{Results}\nIt worked.';

/** The document as the server journals it: every step applies to the version before it. */
class Journal {
  steps: DocStep[] = [];
  constructor(public text: string) {}
  get doc(): Doc {
    return { version: this.steps.length, text: this.text };
  }
  write(client_id: string, changes: ChangeSet) {
    this.text = changes.apply(Text.of(this.text.split('\n'))).toString();
    this.steps.push({ version: this.steps.length + 1, changes: changes.toJSON(), client_id });
  }
  push = ({ body }: LabRequest) => {
    if (body.base !== this.steps.length) return refuse(409, 'conflict');
    for (const step of body.steps) this.write(body.client_id, ChangeSet.fromJSON(step));
    return { version: this.steps.length };
  };
  since = ({ query }: LabRequest) => this.steps.slice(Number(query.get('after')));
}
let journal: Journal;
const P = '/api/coresearch/projects/p1';
const open = async (more = {}, path = '/coresearch/p1/h1') => {
  const lab = await openLab(path, {
    [`GET ${P}`]: project(),
    [`GET ${P}/chats`]: [chat()],
    [`GET ${P}/members`]: [
      { user_id: 'u1', role: 'owner' },
      { user_id: 'u2', role: 'member' },
    ],
    [`GET ${P}/files`]: [
      file('f1', 'main.tex'),
      file('f2', 'refs.bib'),
      file('f3', 'figures/plot.png'),
      file('f4', 'notes/.gitkeep-1'),
    ],
    [`GET ${P}/chats/h1/messages`]: [],
    [`GET ${P}/builds`]: [build({ status: 'running', has_pdf: false, has_log: false })],
    [`GET ${P}/versions`]: [],
    [`GET ${P}/docs/f1`]: () => journal.doc,
    [`GET ${P}/docs/f2`]: { version: 0, text: '@article{walker2017, title={Why we sleep}}' },
    [`GET ${P}/docs/f1/steps`]: (r: LabRequest) => journal.since(r),
    [`POST ${P}/docs/f1/steps`]: (r: LabRequest) => journal.push(r),
    [`GET ${P}/docs/*/steps`]: [],
    [`GET ${P}/docs/*/changes`]: [],
    [`GET ${P}/docs/*/comments`]: [],
    [`GET ${P}/docs/*/presence`]: [],
    [`POST ${P}/docs/*/cursor`]: undefined,
    [`POST ${P}/chats/h1/turns`]: undefined,
    ...more,
  });
  await settle(30);
  return lab;
};
const editor = () => EditorView.findFromDOM(document.querySelector<HTMLElement>('.cm-editor')!)!;
const type = async (from: number, to: number, insert: string) => {
  editor().dispatch({ changes: { from, to, insert } });
  await settle();
};
const select = async (quote: string) => {
  const from = editor().state.doc.toString().indexOf(quote);
  editor().dispatch({ selection: { anchor: from, head: from + quote.length } });
  editor().contentDOM.dispatchEvent(new MouseEvent('mouseup', { bubbles: true }));
  await settle();
};
const menu = (name: string) => press(one('[role="menuitem"]', name));

beforeEach(() => {
  journal = new Journal(source);
  opened = async () => paper;
});
afterEach(closeLab);

it('saves what is typed to the shared document', async () => {
  await open();
  expect(editor().state.doc.toString()).toBe(source);
  await type(0, 5, 'Rest');
  await expect.poll(() => journal.text, { timeout: 4000 }).toBe(source.replace('Sleep', 'Rest'));
  expect(sent('POST', `${P}/docs/f1/steps`)[0]!.body.base).toBe(0);
});

it('merges what someone else wrote meanwhile instead of overwriting it', async () => {
  await open();
  journal.write(
    'someone',
    ChangeSet.of({ from: source.length, insert: '\nThe end.' }, source.length),
  );
  await type(0, 5, 'Rest');
  await expect
    .poll(() => journal.text, { timeout: 6000 })
    .toBe(`${source.replace('Sleep', 'Rest')}\nThe end.`);
  await expect.poll(() => editor().state.doc.toString()).toBe(journal.text);
});

it('says when a save fails, keeps the text and saves it on the next try', async () => {
  await open({ [`POST ${P}/docs/f1/steps`]: refuse(500, 'The server is away') });
  await type(0, 5, 'Rest');
  await expect.poll(page, { timeout: 4000 }).toContain('The server is away');
  answer({ [`POST ${P}/docs/f1/steps`]: (r: LabRequest) => journal.push(r) });
  await expect.poll(() => journal.text, { timeout: 6000 }).toContain('Rest helps');
  await expect.poll(page).not.toContain('The server is away');
});

it('shows where other people are in the document, not oneself', async () => {
  await open({
    [`GET ${P}/docs/f1/presence`]: [
      { user_id: 'u2', name: 'Ben', anchor: 0, head: 5 },
      { user_id: 'u1', name: 'Ada', anchor: 2, head: 9999 },
    ],
  });
  await expect.poll(() => allOf('.cm-ySelectionInfo').map((el) => el.textContent)).toEqual(['Ben']);
  expect(one('.cm-ySelection').textContent).toBe('Sleep');
});

it('lets each suggested edit be kept or undone in the text', async () => {
  let rows = [
    change({ removed_text: 'Rest' }),
    change({ id: 'x2', from_pos: 20, to_pos: 37, removed_text: 'old\nlines' }),
  ];
  await open({
    [`GET ${P}/docs/f1/changes`]: () => rows,
    [`POST ${P}/changes/*/*`]: () => {
      rows = rows.slice(1);
    },
  });
  await expect.poll(() => allOf('.cm-settle')).toHaveLength(2);
  expect(one('.cm-ins').textContent).toBe('Sleep');
  expect(one('.cm-del').textContent).toBe('Rest');
  expect(one('.cm-del-line').textContent).toBe('old\nlines');
  await press(one('.cm-settle-keep'));
  await expect.poll(() => sent('POST', `${P}/changes/x1/keep`)).toHaveLength(1);
  await expect.poll(() => allOf('.cm-settle')).toHaveLength(1);
  // Typing inside an edit makes it stale: undoing would erase the new words.
  await type(25, 25, 'x');
  expect(one('.cm-settle').textContent).toBe('the text changed under this edit');
  await expect.poll(() => journal.steps, { timeout: 4000 }).toHaveLength(1);
});

it('settles every change of a file from the review, one after the other', async () => {
  let rows = [change(), change({ id: 'x2', from_pos: 20, to_pos: 37, removed_text: 'old' })];
  await open({
    [`GET ${P}/docs/f1/changes`]: () => rows,
    [`POST ${P}/changes/*/*`]: (r: LabRequest) => {
      rows = rows.filter((c) => !r.path.includes(`/${c.id}/`));
    },
  });
  expect(one('.merge-changes-head').textContent).toContain('1 file edited');
  expect(one('[data-testid="merge-changes-file-main.tex"]').textContent).toContain('2 pending');
  await press('Review');
  await press('Undo all in main.tex');
  await expect.poll(() => document.querySelector('.merge-modal')).toBeNull();
  expect(sent('POST', `${P}/changes/x1/undo`)).toHaveLength(1);
  expect(sent('POST', `${P}/changes/x2/undo`)).toHaveLength(1);
});

it('sends saved notes with the message, pinned to the passage', async () => {
  await open();
  await select('We slept.');
  await press('Edit with AI');
  const save = () => one<HTMLButtonElement>('.reply-quote-btn', /^Save/);
  expect(save().disabled).toBe(true);
  await fill('Comment', 'Say for how long');
  await press(save());
  expect(one('.composer-quote').textContent).toContain('We slept.');
  await fill('Message the agent', 'Thanks');
  await key(field('Message the agent'), 'Enter');
  const { body } = sent('POST', `${P}/chats/h1/turns`)[0]!;
  expect(body.body).toBe(
    '1 note on the paper.\n\n1. main.tex:3 — on "We slept." — edit: Say for how long\n\nThanks',
  );
  expect(body).toMatchObject({
    queue: true,
    selection: { file_id: 'f1', version: 0, from: 38, to: 47 },
  });
  expect(document.querySelector('.composer-quote')).toBeNull();
  expect(field('Message the agent').value).toBe('');
});

it('keeps the message and the notes when sending fails, and retries the same request', async () => {
  await open({ [`POST ${P}/chats/h1/turns`]: refuse(503, 'Try again') });
  await select('We slept.');
  await press('Proofread');
  await press(one('.reply-quote-btn', /^Save/));
  await fill('Message the agent', 'Thanks');
  await key(field('Message the agent'), 'Enter');
  expect(page()).toContain('Try again');
  expect(field('Message the agent').value).toBe('Thanks');
  expect(allOf('.composer-quote')).toHaveLength(1);
  answer({ [`POST ${P}/chats/h1/turns`]: undefined });
  await key(field('Message the agent'), 'Enter');
  const [first, second] = sent('POST', `${P}/chats/h1/turns`);
  expect(second!.body.request_id).toBe(first!.body.request_id);
});

it('sends a note at once, without the draft', async () => {
  await open();
  await fill('Message the agent', 'Still writing');
  await select('It worked.');
  await press('Proofread');
  await press(one('.reply-quote-btn', /^Send/));
  expect(sent('POST', `${P}/chats/h1/turns`)[0]!.body.body).not.toContain('Still writing');
  expect(field('Message the agent').value).toBe('Still writing');
});

it('comments on a passage and mentions a colleague', async () => {
  await open({ [`POST ${P}/docs/f1/comments`]: undefined });
  await select('We slept.');
  await key(one('.ms-sel'), 'c');
  const box = field('Comment on the passage');
  await press('needs a citation');
  expect(box.value).toContain('needs a citation');
  box.value = 'Look @be';
  box.setSelectionRange(8, 8);
  await fill(box, 'Look @be');
  await key(box, 'Enter');
  expect(box.value).toBe('Look @Ben ');
  await key(box, 'Enter');
  expect(sent('POST', `${P}/docs/f1/comments`)[0]!.body).toMatchObject({
    body: 'Look @Ben',
    mentions: ['u2'],
    quote: 'We slept.',
    line: 3,
    base: 0,
  });
  expect(document.querySelector('.ms-sel')).toBeNull();
});

it('closes the selection box on Escape, but never loses typed words to a press elsewhere', async () => {
  await open();
  await select('We slept.');
  await press('Comment');
  await fill('Comment on the passage', 'Half a');
  document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }));
  await settle();
  expect(field('Comment on the passage').value).toBe('Half a');
  await key(document.body, 'Escape');
  expect(hasButton('Proofread')).toBe(true);
  await key(document.body, 'Escape');
  expect(document.querySelector('.ms-sel')).toBeNull();
});

it('adds, renames and removes files, and asks before removing', async () => {
  await open({
    [`POST ${P}/files`]: undefined,
    [`PATCH ${P}/files/f2`]: undefined,
    [`DELETE ${P}/files/f2`]: refuse(409, 'In use'),
    [`DELETE ${P}/files/f4`]: undefined,
  });
  await press('Add a file');
  await menu('New file');
  await fill('New file', 'intro.tex');
  await key(field('New file'), 'Enter');
  const form = sent('POST', `${P}/files`)[0]!.body as FormData;
  expect([form.get('path'), form.get('base')]).toEqual(['intro.tex', '0']);
  await press('More — refs.bib');
  await menu('Rename');
  await fill('Rename refs.bib', 'library.bib');
  await key(field('Rename refs.bib'), 'Enter');
  expect(sent('PATCH', `${P}/files/f2`)[0]!.body).toEqual({ path: 'library.bib' });
  await press('More — refs.bib');
  await menu('Delete');
  await press(one('dialog button, [role="dialog"] button', 'Remove'));
  expect(page()).toContain('In use');
  await press(one('dialog button, [role="dialog"] button', 'Cancel'));
  // Only an empty folder can be removed, along with its hidden mark.
  await press('More — figures');
  expect(allOf('[role="menuitem"]', 'Delete')).toHaveLength(0);
  await key(one('[role="menu"]'), 'Escape');
  await press('More — notes');
  await menu('Delete');
  await press(one('dialog button, [role="dialog"] button', 'Remove'));
  expect(sent('DELETE', `${P}/files/f4`)).toHaveLength(1);
});

it('puts a new folder on the server and refuses one named after a file', async () => {
  await open({ [`POST ${P}/files`]: undefined });
  await press('Add a file');
  await menu('New folder');
  await fill('New folder', 'data');
  await key(field('New folder'), 'Enter');
  expect((sent('POST', `${P}/files`)[0]!.body as FormData).get('path')).toMatch(
    /^data\/\.gitkeep-\w+$/,
  );
  await press('Add a file');
  await menu('New folder');
  await fill('New folder', 'refs.bib');
  await key(field('New folder'), 'Enter');
  expect(page()).toContain('A file is already named refs.bib');
});

it('uploads a file over the version it replaces', async () => {
  await open({ [`POST ${P}/files`]: undefined });
  const input = one<HTMLInputElement>('[aria-label="Upload manuscript files"]');
  Object.defineProperty(input, 'files', {
    value: [new File(['abc'], 'refs.bib')],
    configurable: true,
  });
  input.dispatchEvent(new Event('change', { bubbles: true }));
  await settle(30);
  const form = sent('POST', `${P}/files`)[0]!.body as FormData;
  expect([form.get('path'), form.get('base')]).toEqual(['refs.bib', '1']);
});

it('opens another file and another chat in the same session', async () => {
  const { router } = await open({
    [`GET ${P}/chats`]: [chat(), chat({ id: 'h2' })],
    [`GET ${P}/chats/h2/messages`]: [],
    [`POST ${P}/chats`]: chat({ id: 'h2' }),
  });
  await press(one('.tsb-file-open', 'refs.bib'));
  await settle(20);
  expect(router.currentRoute.value.query.file).toBe('refs.bib');
  expect(editor().state.doc.toString()).toContain('walker2017');
  await key(one('[role="tablist"][aria-label="Sidebar"]'), 'ArrowRight');
  await press('New chat');
  expect(router.currentRoute.value.path).toBe('/coresearch/p1/h2');
  expect(router.currentRoute.value.query.file).toBe('refs.bib');
});

it('jumps to a section from the outline', async () => {
  await open();
  await press(one('[data-testid="context-rail"] button', /Results/));
  expect(editor().state.doc.lineAt(editor().state.selection.main.head).number).toBe(4);
});

it('compiles on opening, and says when no machine can', async () => {
  await open({
    [`GET ${P}/builds`]: [build({ status: 'failed', has_pdf: false })],
    [`GET ${P}/builds/4.log`]: new Response('! Undefined control sequence.\nl.3 \\foo'),
    [`POST ${P}/builds`]: refuse(409, 'No machine', { code: 'no_machine' }),
  });
  expect(sent('POST', `${P}/builds`)).toHaveLength(1);
  expect(one('[data-testid="pdf-head"]').textContent).toContain('no machine online');
  answer({
    [`GET ${P}/builds`]: [
      build({ id: 'b2', seq: 5, status: 'aborted', has_pdf: false, has_log: false }),
    ],
    [`POST ${P}/builds`]: undefined,
  });
  await press('Compile');
  expect(one('[data-testid="pdf-head"]').textContent).toContain('Aborted #5');
});

it('shows the log, the versions and the comments in the tools', async () => {
  const log = '(./main.tex\n! Undefined control sequence.\nl.3 We \\slept\n';
  const version = (seq: number, files: object[], over = {}) => ({
    id: `v${seq}`,
    workspace_id: 'w1',
    project_id: 'p1',
    seq,
    title: '',
    by_user_id: 'u2',
    build_id: 'b1',
    files,
    created_at: at,
    ...over,
  });
  await open({
    [`GET ${P}/builds`]: [build({ status: 'failed', has_pdf: false })],
    [`GET ${P}/builds/4.log`]: new Response(log),
    [`POST ${P}/builds`]: undefined,
    [`GET ${P}/versions`]: [
      version(1, [
        { file_id: 'f1', path: 'main.tex', n: 1 },
        { file_id: 'f2', path: 'refs.bib', n: 1 },
      ]),
      version(2, [{ file_id: 'f1', path: 'main.tex', n: 2 }], {
        contributor_names: ['Ada', 'Ben'],
      }),
    ],
    [`GET ${P}/files/f1/versions/1/content`]: new Response('a\nb\n'),
    [`GET ${P}/files/f1/versions/2/content`]: new Response('a\nc\nd\n'),
    [`GET ${P}/files/f2/versions/1/content`]: new Response('ref\n'),
    [`POST ${P}/versions/1/restore`]: undefined,
    [`DELETE ${P}/comments/m1`]: undefined,
    [`GET ${P}/docs/f1/comments`]: [
      {
        id: 'm1',
        workspace_id: 'w1',
        file_id: 'f1',
        from_pos: source.indexOf('It worked.'),
        to_pos: source.indexOf('It worked.') + 10,
        quote: 'It worked.',
        line: 5,
        author_user_id: 'u1',
        body: 'Really?',
        mentions: [],
        resolved_by: null,
        resolved_at: null,
        created_at: at,
      },
      {
        id: 'm2',
        workspace_id: 'w1',
        file_id: 'f1',
        from_pos: 0,
        to_pos: 5,
        quote: 'We slept.',
        line: 3,
        author_user_id: 'u2',
        body: 'Fine now',
        mentions: [],
        resolved_by: 'u2',
        resolved_at: at,
        created_at: at,
      },
    ],
  });
  await press('Tools');
  await press(/^Versions/);
  await expect
    .poll(() => allOf('.ms-version-lines').map((el) => el.getAttribute('aria-label')))
    .toEqual(['2 lines added, 2 removed', '3 lines added, 0 removed']);
  expect(page()).toContain('Contributors: Ada, Ben');
  await press('More for version 1');
  await menu('Restore this version');
  expect(sent('POST', `${P}/versions/1/restore`)).toHaveLength(1);
  await press(/^Comments/);
  expect(allOf('[data-testid="manuscript-comment"]')).toHaveLength(2);
  await press(/^Comments view/);
  await press(one('[role="menuitemradio"]', 'Only Resolved'));
  expect(allOf('[data-testid="manuscript-comment"]').map((el) => el.textContent)).toEqual([
    expect.stringContaining('Fine now'),
  ]);
  await press(/^Comments view/);
  await press(one('[role="menuitemradio"]', 'All Comments'));
  await press(one('.ms-comment-where', /It worked/));
  expect(editor().state.doc.lineAt(editor().state.selection.main.head).number).toBe(5);
  await press('Delete comment');
  expect(sent('DELETE', `${P}/comments/m1`)).toHaveLength(1);
  await press(/^Logs/);
  await press(one('.ms-log-where', /line 3/));
  expect(editor().state.doc.lineAt(editor().state.selection.main.head).number).toBe(3);
});

const synctex = gzipSync(
  'SyncTeX Version:1\nInput:1:/work/./main.tex\nOutput:pdf\nMagnification:1000\nUnit:1\nX Offset:0\nY Offset:0\nContent:\n{2\n[1,3:4736286,4736286:30000000,30000000,0\nh1,3:4736286,9472573:100,100,0\n]\n}2\nPostamble:\n',
);
it('turns pages, zooms, and follows the cursor to its place in the PDF', async () => {
  await open({
    [`GET ${P}/builds`]: [build()],
    [`POST ${P}/builds`]: undefined,
    [`GET ${P}/builds/4.pdf`]: new Response('%PDF'),
    [`GET ${P}/builds/4.synctex.gz`]: () => new Response(synctex),
    [`GET ${P}/builds/4.log`]: new Response(''),
  });
  await expect.poll(() => allOf('.pdf-page')).toHaveLength(3);
  await expect.poll(() => allOf('.pdf-link')).toHaveLength(2);
  expect(one('a.pdf-link').getAttribute('href')).toBe('https://doi.test/10');
  await press(one('button.pdf-link'));
  expect(field('Page, of 3').value).toBe('02');
  await fill('Page, of 3', '9');
  field('Page, of 3').dispatchEvent(new Event('blur'));
  await settle();
  expect(field('Page, of 3').value).toBe('03');
  await press(/^Zoom:/);
  await press(one('[role="menuitemradio"]', '150%'));
  expect(button(/^Zoom:/).getAttribute('aria-label')).toBe('Zoom: 150%');
  const zoomed = await key(one('[data-testid="pdf-pane"]'), '0', { metaKey: true });
  expect(zoomed.defaultPrevented).toBe(true);
  expect(button(/^Zoom:/).getAttribute('aria-label')).toBe('Zoom: Zoom to fit');
  editor().dispatch({ selection: { anchor: 40 } });
  await settle();
  await press('Go to PDF');
  await expect.poll(() => field('Page, of 3').value).toBe('02');
  editor().dispatch({ selection: { anchor: source.length } });
  expect(one<HTMLAnchorElement>('[aria-label="Download the PDF"]').getAttribute('download')).toBe(
    'Sleep paper.pdf',
  );
});

it('says why a PDF cannot be shown', async () => {
  opened = async () => {
    throw Object.assign(new Error('x'), { name: 'PasswordException' });
  };
  await open({
    [`GET ${P}/builds`]: [build()],
    [`POST ${P}/builds`]: undefined,
    [`GET ${P}/builds/4.pdf`]: new Response('%PDF'),
    [`GET ${P}/builds/4.log`]: new Response(''),
  });
  await expect.poll(page).toContain('This PDF is password-protected.');
});

it('gives other members the paper but not the owner’s chat, and nobody an archived one', async () => {
  await open({ [`GET ${P}/chats`]: [chat({ owner_id: 'u2' })] });
  await select('We slept.');
  expect(allOf('.ms-sel-tool').map((el) => el.textContent!.trim())).toEqual(['Comment']);
  closeLab();
  await open({ [`GET ${P}`]: project({ archived_at: at }) });
  expect(editor().state.readOnly).toBe(true);
  expect(page()).toContain('Project is archived');
  expect(sent('POST', `${P}/builds`)).toHaveLength(0);
});

it('resizes the conversation from the keyboard and remembers its size', async () => {
  await open();
  const seam = one('.home-chat-seam');
  await key(seam, 'ArrowUp');
  expect(seam.getAttribute('aria-valuenow')).toBe('37');
  await key(seam, 'End');
  expect(localStorage.getItem('lykeion:home-chat:p1')).toBe('70');
  await press('Collapse the conversation');
  expect(document.querySelector('.home-chat-seam')).toBeNull();
  field('Message the agent').dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
  await settle();
  expect(document.querySelector('.home-chat-seam')).not.toBeNull();
});

it('stops the run that is going', async () => {
  const turn = {
    id: 'g1',
    workspace_id: 'w1',
    chat_id: 'h1',
    kind: 'turn',
    author_user_id: me.id,
    agent_run_id: 'r9',
    body: 'Go',
    created_at: at,
    status: 'running',
    failure_reason: null,
  };
  await open({
    [`GET ${P}/chats/h1/messages`]: [turn],
    [`GET ${P}/chats/h1/turns/r9/steps`]: [],
    [`POST ${P}/chats/h1/turns/r9/cancel`]: undefined,
  });
  await press('Stop');
  expect(sent('POST', `${P}/chats/h1/turns/r9/cancel`)).toHaveLength(1);
});

it('resolves a Cowrite comment and jumps to where its passage is now (BUG-017)', async () => {
  const comment = {
    workspace_id: 'w1',
    file_id: 'f1',
    author_user_id: 'u2',
    mentions: ['u1'],
    resolved_by: null,
    resolved_at: null,
    created_at: at,
  };
  await open({
    [`GET ${P}/docs/f1/comments`]: [
      {
        ...comment,
        id: 'c1',
        // Made on line 5, before two lines were added above it; the stored line is stale.
        from_pos: source.indexOf('It worked.'),
        to_pos: source.indexOf('It worked.') + 10,
        quote: 'It worked.',
        line: 1,
        body: 'Please check',
      },
    ],
    [`POST ${P}/comments/c1/resolve`]: { id: 'c1' },
  });
  await press('Tools');
  await press(/^Comments/);
  const item = one('[data-testid="manuscript-comment"]');
  expect(item.textContent).toContain('main.tex:5');
  item.click();
  await settle();
  expect(editor().state.doc.lineAt(editor().state.selection.main.head).number).toBe(5);
  await press('Resolve comment');
  expect(sent('POST', `${P}/comments/c1/resolve`).map((r) => r.body)).toEqual([{ resolved: true }]);
});
it('a link or a text selection in a Cowrite comment does not jump to its passage', async () => {
  await open({
    [`GET ${P}/docs/f1/comments`]: [
      {
        id: 'c1',
        workspace_id: 'w1',
        file_id: 'f1',
        from_pos: source.indexOf('It worked.'),
        to_pos: source.indexOf('It worked.') + 10,
        quote: 'It worked.',
        line: 5,
        author_user_id: 'u2',
        body: 'See [**the paper**](https://example.test/paper) for this.',
        mentions: [],
        resolved_by: null,
        resolved_at: null,
        created_at: at,
      },
    ],
  });
  await press('Tools');
  await press(/^Comments/);
  const line = () => editor().state.doc.lineAt(editor().state.selection.main.head).number;
  editor().dispatch({ selection: { anchor: 0 } });
  const link = one('.ms-comment-text a');
  link.addEventListener('click', (e) => e.preventDefault());
  one<HTMLElement>('.ms-comment-text a strong').click();
  await settle();
  expect(line()).toBe(1);

  const body = one('.ms-comment-text');
  const range = document.createRange();
  range.selectNodeContents(body);
  window.getSelection()!.removeAllRanges();
  window.getSelection()!.addRange(range);
  expect(window.getSelection()!.toString()).toContain('for this');
  body.click();
  await settle();
  expect(line()).toBe(1);

  window.getSelection()!.removeAllRanges();
  body.click();
  await settle();
  expect(line()).toBe(5);
});

it('replies to a Cowrite comment from the Comments pane', async () => {
  const comment = {
    workspace_id: 'w1',
    file_id: 'f1',
    author_user_id: 'u2',
    mentions: [],
    resolved_by: null,
    resolved_at: null,
    created_at: at,
    from_pos: source.indexOf('It worked.'),
    to_pos: source.indexOf('It worked.') + 10,
    quote: 'It worked.',
    line: 5,
  };
  await open({
    [`GET ${P}/docs/f1/comments`]: [
      { ...comment, id: 'c1', body: 'Please check', parent_id: null },
      { ...comment, id: 'r1', body: 'Looks fine', parent_id: 'c1', author_user_id: 'u1' },
    ],
    [`POST ${P}/docs/f1/comments`]: { id: 'r2' },
  });
  await press('Tools');
  await press(/^Comments/);
  expect(allOf('[data-testid="manuscript-comment"]')).toHaveLength(1);
  expect(one('[data-testid="manuscript-reply"]').textContent).toContain('Looks fine');
  await press('Reply to comment');
  await fill(one<HTMLInputElement>('input[aria-label^="Reply to"]'), 'Agreed, thanks');
  const form = one<HTMLFormElement>('.ms-comment-reply-box');
  form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
  await settle();
  expect(sent('POST', `${P}/docs/f1/comments`).map((r) => r.body)).toEqual([
    { parent_id: 'c1', body: 'Agreed, thanks', mentions: [] },
  ]);
});
