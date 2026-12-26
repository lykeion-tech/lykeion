import { describe, expect, it, vi } from 'vitest';
import { h } from 'vue';
import { all, textOf } from '../../../../../tests/daemon-tree';
import {
  agentRun,
  approval,
  check,
  mount,
  type Page,
  proving,
  recheck,
  step,
} from '../../../../../tests/proof-page';

vi.mock('../runs/HighlightedSource.vue', () => ({
  default: { props: ['code'], render: (c: { code: string }) => h('pre', c.code) },
}));

const steps = [
  step('a', { done: true, used: true }),
  step('b', { done: true, used: true }),
  step('c', { done: true }),
];
const over = { ...proving, stage: 'done' as const, steps };
const block = (t: Page) =>
  all(t.root).find((n) => n.tag === 'section' && n.props['aria-label'] === 'Result')!;
const said = (t: Page) => textOf(block(t)).replace(/\s+/g, ' ').trim();

describe('a result', () => {
  it('proved: says what was rechecked, with which versions, and which steps count', async () => {
    const t = await mount({ ...over, status: 'proved', recheck });
    expect(textOf(all(block(t)).find((n) => n.tag === 'h2')!)).toBe('Proved');
    expect(
      all(block(t))
        .filter((n) => n.tag === 'li')
        .map((n) => textOf(n).trim()),
    ).toEqual([
      'Rechecked from scratch in a clean environment',
      'Same statement and definitions you approved',
      'Nothing in the final proof is left unfinished',
      'Uses only Lean’s standard axioms',
      'Lean 4.37.1, Mathlib 4.37.1',
    ]);
    expect(t.text()).toContain('The final proof uses 2 of the 3 steps.');
    expect(t.text()).toContain('The other step is in the Lean files.');
    expect(t.text()).toContain(
      'The final theorem was compared with the statement you approved. The steps are shown as the agent wrote them.',
    );
    expect(t.text()).toContain('Checked by Lean');
    const classes = all(t.root).map((n) => String(n.props.class ?? '').split(' '));
    expect(classes.filter((c) => c.includes('proved')).length).toBeGreaterThan(1);
    expect(t.text()).not.toContain('Words of c.');
  });

  it('disproved: says the statement is false, and is no error', async () => {
    const t = await mount({ ...over, status: 'disproved', recheck }, { me: 'ben' });
    expect(said(t)).toContain('Disproved');
    expect(said(t)).toContain('Lean checked a proof that the approved statement is false.');
    expect(said(t)).toContain('Same statement and definitions Ana approved');
    expect(t.text()).toContain('compared with the statement Ana approved');
    expect(all(block(t)).some((n) => n.props.role === 'alert')).toBe(false);
  });

  it.each([null, { ...recheck, verdict: 'rejected' }, { ...recheck, verdict: 'later' }])(
    'claims no check of Lean’s without an accepted recheck',
    async (without) => {
      const t = await mount({ ...over, status: 'proved', recheck: without });
      expect(t.text()).not.toContain('Checked by Lean');
      expect(t.text()).not.toContain('Rechecked from scratch');
      expect(t.text()).not.toContain('Lean checked');
      expect(t.button(/^Download Lean files$/)).toBeUndefined();
      expect(t.text()).not.toContain('Rechecked');
      const classes = all(t.root).map((n) => String(n.props.class ?? '').split(' '));
      expect(classes.some((c) => c.includes('chip-done') || c.includes('proved'))).toBe(false);
    },
  );

  it('not settled: brings an agent’s last words as theirs, as plain text', async () => {
    const answer = 'I found <b>no</b> proof. [See](https://x.test)';
    const run = {
      ...agentRun('completed'),
      board_column: 'experimentation',
      role: 'leader',
      answer,
    };
    const t = await mount(
      { ...over, status: 'not_settled' },
      { replies: { 'GET /api/cards/p1/runs': () => [run] } },
    );
    await vi.waitFor(() => expect(said(t)).toContain(answer));
    expect(said(t)).toContain('Not settled');
    expect(said(t)).toContain('neither proved nor disproved');
    expect(said(t)).toContain('An agent wrote this. Lean didn’t check it.');
    expect(t.links()).not.toContain('https://x.test');
    expect(t.text()).not.toMatch(/Checked by Lean|Builds in Lean|Lean checked/);
    expect(t.button(/^Download Lean files$/)).toBeUndefined();
    expect(t.button(/^Download summary$/)).toBeDefined();
  });

  it('stopped: nothing to download', async () => {
    const t = await mount({ ...over, status: 'stopped' });
    expect(said(t)).toContain('Stopped');
    expect(said(t)).toContain('stopped before it had a result');
    expect(t.button(/^Download/)).toBeUndefined();
  });

  it('offers no download before a result', async () => {
    for (const status of ['background', 'statement', 'proving', 'rechecking', 'parked'])
      expect((await mount({ ...proving, status })).button(/^Download/)).toBeUndefined();
  });
});

describe('downloads', () => {
  const press = async (t: Page, label: RegExp) => {
    const anchor = { href: '', download: '', click: vi.fn() };
    vi.stubGlobal('document', { activeElement: null, createElement: () => anchor });
    await t.click(label);
    return anchor;
  };
  it('fetches the files the way other files download', async () => {
    const t = await mount({ ...over, status: 'proved', recheck });
    const zip = await press(t, /^Download Lean files$/);
    await vi.waitFor(() => expect(zip.click).toHaveBeenCalledOnce());
    expect(zip.href).toBe('/api/proofs/p1/lean.zip?download=1&workspace=w');
    const summary = await press(t, /^Download summary$/);
    await vi.waitFor(() =>
      expect(summary.href).toBe('/api/proofs/p1/summary.md?download=1&workspace=w'),
    );
  });
  it('says why a download failed', async () => {
    const t = await mount(
      { ...over, status: 'proved', recheck },
      {
        replies: {
          'GET /api/proofs/p1/lean.zip': () =>
            Response.json({ error: 'database unavailable' }, { status: 503 }),
        },
      },
    );
    const anchor = await press(t, /^Download Lean files$/);
    await vi.waitFor(() => expect(said(t)).toContain('database unavailable'));
    expect(anchor.click).not.toHaveBeenCalled();
  });
});

describe('a recheck that said no', () => {
  const no = (reason: string, verdict = 'rejected') => ({
    ...recheck,
    verdict,
    reason,
    messages: 'error: Const does not match',
  });
  it.each([
    ['different_statement', 'It has no final theorem that states exactly what was approved.'],
    ['unfinished', 'A part of it isn’t proved, or doesn’t compile.'],
    ['axiom', 'It rests on an axiom that isn’t allowed.'],
    ['kernel', 'Lean’s checkers didn’t accept it.'],
    ['from_a_later_version', 'Lean’s checkers didn’t accept it.'],
  ])('%s, in plain words with the raw reason', async (reason, words) => {
    for (const status of ['proving', 'parked', 'waiting']) {
      const t = await mount({ ...proving, status, recheck: no(reason) });
      expect(t.text()).toContain(`The last recheck rejected the proof. ${words}`);
      const details = t.find('details').map(textOf).join();
      expect(details).toContain(reason);
      expect(details).toContain('error: Const does not match');
    }
  });

  it('keeps an old verdict off the newer proof that waits for its recheck', async () => {
    const at = { ...proving, stage: 'validation' as const, solution_sha256: 'newer' };
    for (const status of ['waiting', 'parked', 'rechecking'])
      for (const verdict of ['rejected', 'unreplayable', 'timeout']) {
        const t = await mount({ ...at, status, recheck: no('axiom', verdict) });
        expect(t.text()).not.toMatch(/last recheck|earlier version|could not be rechecked/);
        expect(t.text()).not.toContain('Details of the recheck');
        const same = { ...at, status, solution_sha256: 's', recheck: no('axiom', verdict) };
        const said = (await mount(same)).text();
        expect(/last recheck|could not be rechecked/.test(said)).toBe(
          status !== 'rechecking' || verdict === 'timeout',
        );
      }
  });

  it('says that a rejection was of an earlier version once there is a newer one', async () => {
    const t = await mount({ ...proving, solution_sha256: 'newer', recheck: no('axiom') });
    expect(t.text()).toContain(
      'The last recheck rejected an earlier version. It rests on an axiom that isn’t allowed.',
    );
    for (const verdict of ['unreplayable', 'timeout']) {
      const u = await mount({ ...proving, solution_sha256: 'newer', recheck: no('', verdict) });
      expect(u.text()).not.toMatch(/last recheck|could not be rechecked/);
    }
  });

  it('never calls anything else a rejection', async () => {
    const shown = async (verdict: string, status = 'proving') =>
      (await mount({ ...proving, status, recheck: no('', verdict) })).text();
    expect(await shown('timeout')).toContain(
      'ran out of time. That says nothing against the proof.',
    );
    expect(await shown('timeout', 'rechecking')).toContain('ran out of time');
    expect(await shown('unreplayable')).toContain('could not be rechecked');
    for (const verdict of ['timeout', 'unreplayable', 'later', 'accepted'])
      expect(await shown(verdict)).not.toContain('rejected');
    expect(await shown('rejected', 'rechecking')).not.toContain('rejected');
  });
});

it('marks no step before its recheck', async () => {
  const t = await mount({ ...proving, approval, check, steps });
  expect(t.text()).not.toContain('Checked by Lean');
  expect(t.text()).not.toContain('The final proof uses');
});
