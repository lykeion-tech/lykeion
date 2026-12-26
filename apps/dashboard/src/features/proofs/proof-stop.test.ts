import { describe, expect, it, vi } from 'vitest';
import { agentRun, mount, proving } from '../../../../../tests/proof-page';

vi.mock('../runs/AgentRunCard.vue', () => ({ default: { render: () => null } }));
vi.mock('../runs/HighlightedSource.vue', () => ({ default: { render: () => null } }));

const misleading = 'Send a message in Activity to go on.';
const cancelledLead = {
  ...agentRun('cancelled'),
  role: 'leader',
  board_column: 'experimentation',
  cancel_reason: null,
};

describe('stopping a proof', () => {
  it('shows Stopped at once, even when the proof read still answers as before', async () => {
    let stopped = false;
    const t = await mount(proving, {
      replies: {
        'POST /api/cards/p1/stop': () => {
          stopped = true;
          return Response.json({ id: 'p1', state: 'stopped' });
        },
        // The read that follows the stop still describes the proof as running.
        'GET /api/proofs/p1': () =>
          Response.json({
            ...proving,
            id: 'p1',
            number: 4,
            title: 'Infinitely many primes',
            owner_id: 'ana',
            owner_name: 'Ana',
            may_approve: true,
            steps: [],
            waiting: '',
          }),
        'GET /api/cards/p1/runs': () => [
          stopped
            ? cancelledLead
            : { ...agentRun('running'), role: 'leader', board_column: 'experimentation' },
        ],
      },
    });
    vi.stubGlobal('confirm', () => true);
    await vi.waitFor(() => expect(t.text()).toContain('Agents are working on the proof.'));
    await t.click(/^Stop$/);
    await vi.waitFor(() =>
      expect(t.text()).toContain('This proof was stopped before it had a result.'),
    );
    expect(t.text()).toContain('Stopped');
    expect(t.text()).not.toContain(misleading);
    expect(t.text()).not.toContain('Looking for background');
    expect(t.button(/^Stop$/)).toBeUndefined();
    expect(stopped).toBe(true);
  });

  it('keeps the proof as it was when the stop is refused', async () => {
    const t = await mount(proving, {
      replies: {
        'POST /api/cards/p1/stop': () => Response.json({ error: 'stop failed' }, { status: 503 }),
      },
    });
    vi.stubGlobal('confirm', () => true);
    await t.click(/^Stop$/);
    await vi.waitFor(() => expect(t.text()).toContain('stop failed'));
    expect(t.button(/^Stop$/)).toBeDefined();
    expect(t.text()).not.toContain('This proof was stopped before it had a result.');
  });
});

describe('a stop that fails after another proof is opened', () => {
  it("leaves the newly opened proof's error untouched", async () => {
    let reject!: () => void;
    const t = await mount(proving, {
      replies: {
        'POST /api/cards/p1/stop': () =>
          new Promise<Response>((resolve) => {
            reject = () => resolve(Response.json({ error: 'stop failed' }, { status: 503 }));
          }),
        'GET /api/proofs/p2': () =>
          Response.json({
            ...proving,
            id: 'p2',
            number: 5,
            title: 'Every prime above 2 is odd',
            owner_id: 'ana',
            owner_name: 'Ana',
            may_approve: true,
            steps: [],
            waiting: '',
          }),
      },
    });
    vi.stubGlobal('confirm', () => true);
    // The click is not awaited: the stop stays in flight until it is answered.
    void (t.button(/^Stop$/)!.props.onClick as () => unknown)();
    await vi.waitFor(() => expect(reject).toBeTypeOf('function'));
    // Another proof is opened while the stop is still on its way.
    t.id.value = 'p2';
    await vi.waitFor(() => expect(t.text()).toContain('Every prime above 2 is odd'));
    reject();
    await new Promise((r) => setTimeout(r, 100));
    expect(t.text()).not.toContain('stop failed');
    expect(t.button(/^Stop$/)).toBeDefined();
  });
});
