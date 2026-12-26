import { beforeEach, describe, expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import { all, textOf } from '../../../../../tests/daemon-tree';
import { mount, type Page, proving, recheck } from '../../../../../tests/proof-page';
import { workspaceId } from '../../api/session';
import { notice } from '../../state/notice';

beforeEach(() => (notice.value = ''));

vi.mock('../runs/HighlightedSource.vue', () => ({
  default: { props: ['code'], render: (c: { code: string }) => h('pre', c.code) },
}));

const studies = [
  { id: 'c1', number: 7, title: 'Primes in arithmetic progressions', state: 'working' },
  { id: 'c2', number: 9, title: 'Sleep and memory', state: 'done' },
];
const link = 'POST /api/cards/c1/attachments';
const refused = (status: number, error: string) => () => Response.json({ error }, { status });

const result = (status = 'proved', replies: Record<string, () => unknown> = {}, extra = {}) => {
  let uploads = 0;
  return mount(
    { ...proving, stage: 'done', status, recheck, ...extra },
    {
      replies: {
        'GET /api/cards': () => studies,
        'GET /api/proofs/p1/lean.zip': () => new Response('zip'),
        'GET /api/proofs/p1/summary.md': () => new Response('# Proof'),
        'POST /api/attachments': () => Response.json({ id: `f${++uploads}` }, { status: 201 }),
        ...replies,
      },
    },
  );
};
const label = /^Use in a study$/;
const radios = (t: Page) =>
  all(t.root).filter((n) => n.tag === 'input' && n.props.type === 'radio');
async function choose(t: Page, at = 0) {
  await t.click(label);
  await vi.waitFor(() => expect(radios(t)).toHaveLength(2));
  (radios(t)[at]!.props['onUpdate:modelValue'] as (v: unknown) => void)(studies[at]!.id);
  await nextTick();
}
const attach = async (t: Page) => {
  const form = all(t.root).find((n) => n.tag === 'form')!;
  await (form.props.onSubmit as (e: unknown) => unknown)({ preventDefault() {} });
  await nextTick();
};
const sent = (t: Page) => t.calls.map((c) => `${c.method} ${c.path}`);
const open = (t: Page) => t.find('dialog').length > 0;

describe('Use in a study', () => {
  it('is offered for a result that Lean checked, and nothing else', async () => {
    for (const status of ['proved', 'disproved'])
      expect((await result(status)).button(label)).toBeDefined();
    for (const status of ['not_settled', 'stopped', 'proving', 'parked'])
      expect((await result(status)).button(label)).toBeUndefined();
    expect((await result('proved', {}, { recheck: null })).button(label)).toBeUndefined();
  });

  it('uploads both files, then attaches them in one request and links the study', async () => {
    const t = await result();
    await choose(t);
    await attach(t);
    expect(sent(t)).toEqual(['POST /api/attachments', 'POST /api/attachments', link]);
    const files = t.calls.slice(0, 2).map((c) => (c.body as FormData).get('file') as File);
    expect(files.map((f) => f.name)).toEqual(['proof-4.zip', 'proof-4-summary.md']);
    expect(await Promise.all(files.map((f) => f.text()))).toEqual(['zip', '# Proof']);
    expect(t.calls[2]!.body).toEqual({ attachment_ids: ['f1', 'f2'] });
    expect(open(t)).toBe(false);
    expect(t.text()).toContain('Attached to SMI-7 Primes in arithmetic progressions.');
    expect(t.links()).toContain('/studies/c1');
  });

  it('attaches once on a double click', async () => {
    const t = await result();
    await choose(t);
    await Promise.all([attach(t), attach(t)]);
    expect(sent(t).filter((c) => c === link)).toHaveLength(1);
  });

  it.each(['GET /api/proofs/p1/summary.md', 'POST /api/attachments'])(
    'links nothing when %s fails',
    async (step) => {
      const t = await result('proved', { [step]: refused(503, 'database unavailable') });
      await choose(t);
      await attach(t);
      expect(sent(t)).not.toContain(link);
      expect(t.text()).toContain('The files weren’t attached: database unavailable');
      expect(open(t)).toBe(true);
      expect(t.text()).not.toContain('Attached to');
    },
  );

  it('says why the study refused the files, and can try again', async () => {
    let full = true;
    const t = await result('proved', {
      [link]: () =>
        full ? refused(400, 'A study can have at most 100 files')() : Response.json({}),
    });
    await choose(t);
    await attach(t);
    expect(t.text()).toContain('weren’t attached: A study can have at most 100 files');
    full = false;
    await attach(t);
    expect(t.text()).toContain('Attached to SMI-7');
  });

  it('claims nothing when the answer to the last request is lost', async () => {
    const t = await result('proved', {
      [link]: () => {
        throw new TypeError('Failed to fetch');
      },
    });
    await choose(t);
    await attach(t);
    expect(t.text()).toContain(
      'Couldn’t tell whether the files were attached. Check the files of SMI-7 before you try again.',
    );
    expect(t.text()).not.toContain('weren’t attached');
  });

  it('asks for another study when the chosen one is gone', async () => {
    let gone = false;
    const t = await result('proved', {
      [link]: () => ((gone = true), refused(404, 'not found')()),
      'GET /api/cards': () => (gone ? studies.slice(1) : studies),
    });
    await choose(t);
    await attach(t);
    expect(t.text()).toContain('This study is no longer available. Choose another.');
    await vi.waitFor(() => expect(radios(t)).toHaveLength(1));
    expect(t.button(/^Attach files$/)!.props.disabled).toBe(true);
  });

  it('finds a study by its number or title', async () => {
    const t = await result();
    await t.click(label);
    await vi.waitFor(() => expect(radios(t)).toHaveLength(2));
    const search = all(t.root).find((n) => n.props['aria-label'] === 'Search studies')!;
    const type = async (text: string) => {
      (search.props['onUpdate:modelValue'] as (v: string) => void)(text);
      await nextTick();
    };
    await type('smi-9');
    expect(radios(t)).toHaveLength(1);
    expect(t.text()).toContain('Sleep and memory');
    await type('zebra');
    expect(t.text()).toContain('No matching studies.');
  });

  it('leaves with its workspace, attaching nothing', async () => {
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    const t = await result('proved', {
      'POST /api/attachments': () => held.then(() => Response.json({ id: 'f' })),
    });
    await choose(t);
    const pending = attach(t);
    await vi.waitFor(() => expect(sent(t)).toContain('POST /api/attachments'));
    workspaceId.value = 'other';
    release();
    await pending;
    expect(sent(t)).not.toContain(link);
  });
});

describe('a window that is gone', () => {
  // The page shows another proof, so nothing of this one is on it.
  async function leaveDuring(step: string, reply: () => unknown = () => Response.json({ id: 'f' })) {
    let release!: () => void;
    const held = new Promise<void>((r) => (release = r));
    const t = await result('proved', {
      [step]: () => held.then(reply),
      'GET /api/proofs/p2': refused(404, 'not found'),
    });
    await choose(t);
    const pending = attach(t);
    await vi.waitFor(() => expect(sent(t)).toContain(step));
    t.id.value = 'p2';
    await vi.waitFor(() => expect(open(t)).toBe(false));
    release();
    await pending;
    return t;
  }

  it('links nothing after the uploads', async () => {
    const t = await leaveDuring('POST /api/attachments');
    expect(sent(t)).not.toContain(link);
    expect(notice.value).toBe('');
  });

  it.each([
    ['attached', () => Response.json({}), 'Attached to SMI-7 Primes in arithmetic progressions.'],
    ['refused', refused(400, 'Too many files'), 'The files weren’t attached: Too many files'],
    ['unknown', refused(503, 'x'), 'Couldn’t tell whether the files were attached. Check the files of SMI-7 before you try again.'],
    ['gone', refused(404, 'x'), 'The files weren’t attached: SMI-7 is no longer available.'],
  ])('says how a request already sent ended: %s', async (_, reply, says) => {
    await leaveDuring(link, reply);
    expect(notice.value).toBe(says);
  });
});

it('says when there is no study, or the list fails', async () => {
  const none = await result('proved', { 'GET /api/cards': () => [] });
  await none.click(label);
  await vi.waitFor(() => expect(none.text()).toContain('No studies yet.'));
  const failed = await result('proved', { 'GET /api/cards': refused(500, 'x') });
  await failed.click(label);
  await vi.waitFor(() => expect(failed.text()).toContain('Couldn’t load studies.'));
  expect(textOf(failed.root)).toContain('Retry');
});
