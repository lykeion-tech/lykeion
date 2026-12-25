import { describe, expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import { all, textOf } from '../../../../../tests/daemon-tree';
import { approval, asks, check, decision, mount, type Page } from '../../../../../tests/proof-page';
import { keys } from '../../api/keys';
import type { ProofDetail } from '../../api/types';

vi.mock('../runs/HighlightedSource.vue', () => ({
  default: { props: ['code'], render: (c: { code: string }) => h('pre', c.code) },
}));

const decide = '/api/decisions/d1/decide';
const refuse = (status: number, error: string) => () => Response.json({ error }, { status });
const dismissed = {
  'GET /api/decisions?view=history': () => [{ ...asks().open_decision, status: 'dismissed' }],
};
const example = { kind: 'theorem', name: 'two', words: '2 is prime.', lean: 'theorem two' };
const line = {
  none: 'The agents say this statement has no assumptions.',
  shown:
    'The agents say this example shows that the assumptions can all hold at once. Lean checked the example, not that claim.',
  not_shown: 'Nobody showed that the assumptions can all hold at once.',
};
const type = async (t: Page, value: string) => {
  (t.find('textarea')[0]!.props['onUpdate:modelValue'] as (v: string) => void)(value);
  await nextTick();
};
const submit = (t: Page) =>
  (t.find('form')[0]!.props.onSubmit as (e: unknown) => unknown)({ preventDefault() {} });

describe('what a person approves', () => {
  it('shows every entry in the file’s order, then examples and close theorems', async () => {
    const entries = [
      { kind: 'open', name: '', words: '', lean: 'open Nat' },
      { kind: 'def', name: 'IsPrime', words: 'Prime means…', lean: 'def IsPrime' },
      { kind: 'variable', name: '', words: '', lean: 'variable (n : ℕ)' },
      { kind: 'def', name: 'Statement', words: 'Primes go on.', lean: 'def Statement' },
    ];
    const close = [{ name: 'Nat.exists_infinite_primes', statement: '∀ n, ∃ p' }];
    const t = await mount({ ...asks(), check: { ...check!, entries, examples: [example], close } });
    const pairs = all(t.root).filter((n) =>
      String(n.props.class ?? '')
        .split(' ')
        .includes('pair'),
    );
    expect(
      pairs.map((n) =>
        textOf(n)
          .replace(/Scroll.*/, '')
          .trim(),
      ),
    ).toEqual([
      'Applies to what followsopen Nat',
      'Prime means…def IsPrime',
      'Applies to what followsvariable (n : ℕ)',
      'Primes go on.def Statement',
      '2 is prime.theorem two',
      'Nat.exists_infinite_primes∀ n, ∃ p',
    ]);
    expect(t.text()).toContain('An agent wrote these words.');
    expect(t.text()).toContain('don’t prove the statement');
    expect(t.text()).toContain('Does the Lean say what you meant?');
    expect(t.text()).not.toContain('Checked by Lean');
  });

  it.each([
    ['none', '', 'none'],
    ['shown', 'two', 'shown'],
    ['not_shown', '', 'not_shown'],
    // What says nothing sure gets the weakest line.
    ['shown', 'gone', 'not_shown'],
    ['', '', 'not_shown'],
    ['later', '', 'not_shown'],
    [undefined, undefined, 'not_shown'],
  ] as const)('says of assumptions %s by "%s": %s', async (assumptions, by, want) => {
    const t = await mount({
      ...asks(),
      check: { ...check!, examples: [example], assumptions, assumptions_example: by } as never,
    });
    for (const [key, text] of Object.entries(line))
      expect(t.text().includes(text), key).toBe(key === want);
  });

  it('shows a colleague the same page and who it waits for', async () => {
    const t = await mount({ ...asks({ can_answer: false }), may_approve: false }, { me: 'ben' });
    expect(t.text()).toContain('Waiting for Ana');
    expect(t.text()).toContain('Prime means…');
    expect(t.text()).toContain(line.not_shown);
    expect(t.button(/^Approve statement$/)).toBeUndefined();
    expect(t.button(/^Ask for changes$/)).toBeUndefined();
  });
});

describe('answering', () => {
  it('approves once, however often it is clicked', async () => {
    const t = await mount(asks());
    const press = t.button(/^Approve statement$/)!.props.onClick as () => Promise<void>;
    t.state.proof = { ...t.state.proof, status: 'proving', stage: 'experimentation' };
    await Promise.all([press(), press()]);
    expect(t.calls).toEqual([{ method: 'POST', path: decide, body: { option: 'approve' } }]);
    await vi.waitFor(() => expect(t.button(/^Approve statement$/)).toBeUndefined());
  });

  it('shows the new statement when it changed, and approves nothing', async () => {
    const t = await mount(asks(), {
      replies: { [`POST ${decide}`]: refuse(409, 'this decision is no longer open'), ...dismissed },
    });
    t.state.proof = {
      ...t.state.proof,
      ...asks({ id: 'd2', statement_check: 'check:2', statement_sha256: 'h2' }),
      check: {
        ...check!,
        key: 'check:2',
        statement_sha256: 'h2',
        entries: [{ kind: 'def', name: 'Statement', words: 'A new one.', lean: 'def new' }],
      },
    };
    await t.click(/^Approve statement$/);
    await vi.waitFor(() =>
      expect(t.text()).toContain('The statement changed, so your approval wasn’t used.'),
    );
    expect(t.text()).toContain('A new one.');
    expect(t.calls).toHaveLength(1);
    await t.click(/^Approve statement$/);
    expect(t.calls[1]!.path).toBe('/api/decisions/d2/decide');
  });

  it('doesn’t call it a change when the statement is the same', async () => {
    const t = await mount(asks(), {
      replies: { [`POST ${decide}`]: refuse(409, 'this decision is no longer open'), ...dismissed },
    });
    t.state.proof = { ...t.state.proof, status: 'statement', open_decision: null };
    await t.click(/^Approve statement$/);
    await vi.waitFor(() => expect(t.text()).toContain('no longer waits for an answer'));
    expect(t.text()).not.toContain('statement changed');
    const again = await mount(asks(), {
      replies: { [`POST ${decide}`]: refuse(409, 'this decision is no longer open'), ...dismissed },
    });
    again.state.proof = { ...again.state.proof, ...asks({ id: 'd2' }) };
    await again.click(/^Approve statement$/);
    await vi.waitFor(() => expect(again.text()).toContain('asked again about the same statement'));
  });

  it('offers no approval of a statement other than the one asked about', async () => {
    for (const other of [{ statement_check: 'check:0' }, { statement_sha256: 'x' }]) {
      const t = await mount(asks(other));
      expect(t.button(/^Approve statement$/)).toBeUndefined();
      expect(t.button(/^Ask for changes$/)).toBeDefined();
      expect(t.text()).toContain('checked again');
      expect(t.text()).not.toContain('waits for your approval');
    }
  });

  it('shows why an approval failed, and leaves it to try again', async () => {
    const t = await mount(asks(), {
      replies: { [`POST ${decide}`]: refuse(503, 'database unavailable') },
    });
    await t.click(/^Approve statement$/);
    await vi.waitFor(() => expect(t.text()).toContain('database unavailable'));
    expect(t.button(/^Approve statement$/)!.props.disabled).toBe(false);
  });

  it('needs a note to ask for changes, and keeps it through a refresh and a failure', async () => {
    let fails = true;
    const t = await mount(asks(), {
      replies: {
        [`POST ${decide}`]: () =>
          fails ? refuse(503, 'database unavailable')() : Response.json({}),
      },
    });
    await t.click(/^Ask for changes$/);
    await submit(t);
    expect(t.calls).toEqual([]);
    await type(t, ' Use ℕ ');
    await t.client.invalidateQueries({ queryKey: keys.proof('w', 'p1') });
    await submit(t);
    await vi.waitFor(() => expect(t.text()).toContain('database unavailable'));
    fails = false;
    await submit(t);
    expect(t.calls.at(-1)).toEqual({
      method: 'POST',
      path: decide,
      body: { option: 'redo', guidance: 'Use ℕ' },
    });
    await vi.waitFor(() => expect(t.find('dialog')).toEqual([]));
  });

  it('sends no note to a statement that came while it was written', async () => {
    const t = await mount(asks(), {
      replies: { [`POST ${decide}`]: refuse(409, 'this decision is no longer open'), ...dismissed },
    });
    await t.click(/^Ask for changes$/);
    await type(t, 'Use ℕ');
    t.state.proof = {
      ...t.state.proof,
      ...asks({ id: 'd2', statement_check: 'check:2', statement_sha256: 'h2' }),
      check: { ...check!, key: 'check:2', statement_sha256: 'h2' },
    };
    await t.client.invalidateQueries({ queryKey: keys.proof('w', 'p1') });
    await submit(t);
    await vi.waitFor(() =>
      expect(t.text()).toContain('The statement changed, so your note wasn’t used.'),
    );
    expect(t.calls[0]!.path).toBe(decide);
    await submit(t);
    expect(t.calls[1]).toMatchObject({
      path: '/api/decisions/d2/decide',
      body: { guidance: 'Use ℕ' },
    });
  });

  const history = 'GET /api/decisions?view=history';
  const decided = (extra: object) => [
    { ...asks().open_decision, status: 'decided', decided_by: 'ana', ...extra },
  ];
  const lost = () => refuse(504, 'gateway timeout')();
  // The server took the answer, though its response never came.
  const taken = (t: Page, extra: Partial<ProofDetail>) =>
    (t.state.proof = { ...t.state.proof, open_decision: null, ...extra });

  it('knows an approval whose response was lost', async () => {
    const t = await mount(asks(), { replies: { [`POST ${decide}`]: lost } });
    taken(t, { status: 'proving', stage: 'experimentation', approval });
    await t.click(/^Approve statement$/);
    await vi.waitFor(() => expect(t.text()).toContain('You already approved this statement.'));
    expect(t.text()).not.toMatch(/wasn’t used|gateway timeout/);
  });

  it('knows it on a retry too', async () => {
    let first = true;
    const t = await mount(asks(), {
      replies: {
        [`POST ${decide}`]: () => {
          if (!first) return refuse(409, 'this decision is no longer open')();
          first = false;
          return lost();
        },
      },
    });
    await t.click(/^Approve statement$/);
    await vi.waitFor(() => expect(t.text()).toContain('gateway timeout'));
    taken(t, { status: 'proving', stage: 'experimentation', approval });
    await t.click(/^Approve statement$/);
    await vi.waitFor(() => expect(t.text()).toContain('You already approved this statement.'));
  });

  it.each([
    ['this person’s own note, which was used', { chosen_option: 'redo', guidance: 'Use ℕ' }, ''],
    ['a note of another tab', { chosen_option: 'redo', guidance: 'Use ℤ' }, 'already answered'],
    ['another person’s answer', { chosen_option: 'park', decided_by: 'z' }, 'already answered'],
  ])('knows what a lost note met: %s', async (_, answer, says) => {
    const t = await mount(asks(), {
      replies: { [`POST ${decide}`]: lost, [history]: () => decided(answer) },
    });
    await t.click(/^Ask for changes$/);
    await type(t, 'Use ℕ');
    taken(t, { status: 'statement' });
    await submit(t);
    if (says) expect(t.text()).toContain(`This question was ${says}.`);
    else expect(t.find('dialog')).toEqual([]);
    expect(t.text()).not.toMatch(/wasn’t used|gateway timeout/);
  });

  it('claims nothing about an answer it can’t look up', async () => {
    const t = await mount(asks(), {
      replies: { [`POST ${decide}`]: lost, [history]: () => refuse(503, 'down')() },
    });
    await t.click(/^Ask for changes$/);
    await type(t, 'Use ℕ');
    taken(t, { status: 'statement' });
    await submit(t);
    expect(t.text()).toContain('This question is no longer open.');
    expect(t.text()).not.toContain('wasn’t used');
  });

  it('leaves the next proof free while an answer is on its way', async () => {
    const t = await mount(asks(), {
      replies: {
        [`POST ${decide}`]: () => new Response(new ReadableStream({})),
        'GET /api/proofs/p2': () => ({ ...t.state.proof, id: 'p2', title: 'Another' }),
      },
    });
    void t.click(/^Approve statement$/);
    await vi.waitFor(() => expect(t.button(/^Stop$/)!.props.disabled).toBe(true));
    t.id.value = 'p2';
    await vi.waitFor(() => expect(t.text()).toContain('Another'));
    expect(t.button(/^Approve statement$/)!.props.disabled).toBe(false);
  });

  it('has one way to change a statement that waits for approval', async () => {
    const t = await mount(asks());
    expect(t.button(/^Change the statement$/)).toBeUndefined();
    const other = {
      status: 'waiting',
      open_decision: decision({ cause: 'proof_stuck', text: '' }),
    };
    expect((await mount(other)).button(/^Approve statement$/)).toBeUndefined();
  });
});
