// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest';
import {
  agent,
  allOf,
  button,
  closeLab,
  fill,
  hasButton,
  key,
  one,
  openLab,
  page,
  press,
  sent,
  settle,
  team,
} from '../../../../../tests/lab';

afterEach(closeLab);

const aristotle = agent({
  id: 'ari',
  name: 'Aristotle',
  built_in_key: 'aristotle',
  stage: '',
  source: 'built_in',
});
const formaliser = agent({ id: 'f1', name: 'Formaliser', stage: 'proof' });
const agents = [aristotle, agent(), formaliser];
const answers = {
  'GET /api/agents': agents,
  ...Object.fromEntries(agents.map((a) => [`GET /api/agents/${a.id}`, a])),
  'GET /api/agents/*/work': [],
  'POST /api/coresearch/bootstrap': {
    agent: aristotle,
    conversation: { id: 'w', project_id: 'cp', chat_id: 'ch', agent_id: 'ari', is_welcome: true },
  },
};

describe('starting work from an agent’s page', () => {
  it('offers a study or a chat with the agent in one menu', async () => {
    await openLab('/agents/a1', answers);
    expect(allOf('[role="menuitem"]')).toHaveLength(0);
    await press('Start new');
    expect(button('Start new').getAttribute('aria-expanded')).toBe('true');
    const [study, chat] = allOf('[role="menuitem"]');
    expect(document.activeElement).toBe(study);
    await key(study!, 'ArrowDown');
    expect(document.activeElement).toBe(chat);
    await key(chat!, 'ArrowDown');
    expect(document.activeElement).toBe(study);
    await key(study!, 'ArrowUp');
    expect(document.activeElement).toBe(chat);
    await key(chat!, 'Escape');
    expect(allOf('[role="menuitem"]')).toHaveLength(0);
    expect(document.activeElement).toBe(button('Start new'));

    await press('Start new');
    await press(one('[role="menuitem"]', 'New study'));
    one('dialog button', 'Assignee: Reader');
  });

  it('starts nothing with an agent of a Team that is turned off', async () => {
    const off = [agent({ turned_off: true }), { ...formaliser, turned_off: true }];
    await openLab('/agents/a1', { ...answers, 'GET /api/agents': [aristotle, ...off] });
    expect(page()).toContain('Reader');
    expect(hasButton('Start new')).toBe(false);
    closeLab();
    await openLab('/agents/f1', { ...answers, 'GET /api/agents': [aristotle, ...off] });
    expect(page()).toContain('Formaliser');
    expect(hasButton('New proof')).toBe(false);
  });

  it('opens a new Coresearch chat with the agent chosen, and sends its id', async () => {
    const { router } = await openLab('/agents/a1', {
      ...answers,
      'POST /api/coresearch/conversations': () => new Response('{"error":"busy"}', { status: 503 }),
    });
    await press('Start new');
    await press(one('[role="menuitem"]', 'New chat'));
    expect(router.currentRoute.value.fullPath).toBe('/coresearch/new?agent=a1');
    expect(page()).toContain('Chat with Reader');
    await press(one('.starter-stack button'));
    expect(sent('POST', '/api/coresearch/conversations')[0]!.body.agent_id).toBe('a1');

    // A plain new chat is Aristotle's again.
    await router.push('/coresearch/new');
    await settle();
    expect(page()).toContain('Chat with Aristotle');
  });

  it('falls back to Aristotle when the linked agent is gone', async () => {
    await openLab('/coresearch/new?agent=gone', answers);
    expect(page()).toContain('Chat with Aristotle');
  });

  it('starts a proof with the proof agent, over the draft’s assignee', async () => {
    await openLab('/agents/f1', {
      ...answers,
      'GET /api/teams': [team({ id: 'pt', name: 'Proof Team', stage: 'proof', source: 'shipped' })],
      'GET /api/proofs/versions': [
        {
          lean_version: 'leanprover/lean4:v4.37.1',
          mathlib_revision: 'v4.37.1',
          mathlib_commit: 'a'.repeat(40),
          default: true,
          ready: true,
        },
      ],
      'POST /api/proofs': { id: 'p1' },
    });
    expect(hasButton('Start new')).toBe(false);
    await press('New proof');
    one('dialog button', 'Assignee: Formaliser');
    await fill('What do you want to prove?', 'There are infinitely many primes.');
    await press(/^Create proof/);
    expect(sent('POST', '/api/proofs')[0]!.body.assignee).toEqual({ type: 'agent', id: 'f1' });
  });

  it.each([
    ['archived', agent({ archived_at: '2026-12-02T09:00:00Z' })],
    ['private to someone else', agent({ visibility: 'private', owner_id: 'u2' })],
    ['an archived proof agent', { ...formaliser, id: 'a1', archived_at: '2026-12-02T09:00:00Z' }],
  ])('starts nothing with an agent that is %s', async (_, hidden) => {
    await openLab('/agents/a1', { ...answers, 'GET /api/agents/a1': hidden });
    expect(hasButton('Start new')).toBe(false);
    expect(hasButton('New proof')).toBe(false);
  });
});
