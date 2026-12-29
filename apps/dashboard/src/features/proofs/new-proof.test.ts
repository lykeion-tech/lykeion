import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { h, nextTick, ssrContextKey } from 'vue';
import { createMemoryHistory, createRouter } from 'vue-router';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { all, createTreeApp, node, textOf } from '../../../../../tests/daemon-tree';
import { keys } from '../../api/keys';
import { workspaceId } from '../../api/session';
import NewProof from './NewProof.vue';

vi.mock('../coresearch/Aristotle.vue', () => ({ default: { render: () => null } }));
const upload = vi.hoisted(() => vi.fn());
vi.mock('../../api/queries', async (original) => ({
  ...(await original<object>()),
  uploadAttachment: upload,
}));

const commit = (c: string) => c.repeat(40);
const version = (n: string, extra = {}) => ({
  lean_version: `leanprover/lean4:v${n}`,
  mathlib_revision: `v${n}`,
  mathlib_commit: commit('a'),
  default: false,
  ready: true,
  ...extra,
});
const versions = [version('4.37.1', { default: true, ready: false }), version('4.36.0')];
const team = (id: string, name: string, stage: string, extra = {}) => ({
  id,
  name,
  stage,
  source: 'shipped',
  added: false,
  ...extra,
});
const agent = (id: string, name: string, stage: string, extra = {}) => ({
  id,
  name,
  stage,
  visibility: 'workspace',
  owner_id: 'ana',
  archived_at: null,
  ...extra,
});

let saved: Map<string, string>;
let offered: unknown[];
let refuse: (() => Response) | undefined;
let served: Record<string, unknown>;
let posts: { body: Record<string, unknown>; workspace: string }[];
const cleanup: (() => void)[] = [];

beforeEach(() => {
  saved = new Map();
  offered = versions;
  refuse = undefined;
  served = {};
  posts = [];
  upload.mockReset();
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => saved.get(key) ?? null,
    setItem: (key: string, value: string) => void saved.set(key, value),
  });
  vi.stubGlobal('Document', class {});
  vi.stubGlobal('ShadowRoot', class {});
  vi.stubGlobal('window', { innerWidth: 1512, addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal('document', { addEventListener() {}, removeEventListener() {} });
  vi.stubGlobal('fetch', async (path: string, init: RequestInit) => {
    if (init.method === 'POST') {
      posts.push({
        body: JSON.parse(String(init.body)),
        workspace: (init.headers as Record<string, string>)['X-Workspace-ID']!,
      });
      return refuse?.() ?? Response.json({ id: 'p1' }, { status: 201 });
    }
    return Response.json(
      path === '/api/proofs/versions' ? offered : (served[path.split('?')[0]!] ?? []),
    );
  });
});
afterEach(() => {
  cleanup.splice(0).forEach((fn) => fn());
  workspaceId.value = '';
  vi.unstubAllGlobals();
});

async function open(
  props: Record<string, unknown> = {},
  {
    ws = 'w',
    me = 'ana',
    teams = [
      team('t', 'Proof Team', 'proof'),
      team('g', 'Grounding Team', 'grounding'),
    ] as unknown[],
    agents = [
      agent('a', 'Algebra agent', 'proof'),
      agent('s', 'Study agent', 'grounding'),
    ] as unknown[],
  } = {},
) {
  workspaceId.value = ws;
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  client.setQueryData(keys.me, { id: me });
  client.setQueryData(keys.workspace(ws), { name: 'Smith Lab' });
  client.setQueryData(keys.runtimes(ws), []);
  client.setQueryData(keys.teams(ws, '', ''), teams);
  client.setQueryData(keys.agents(ws), agents);
  client.setQueryData(keys.researches(ws), [{ id: 'r', name: 'Number theory' }]);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:p(.*)*', component: { render: () => null } }],
  });
  const closed = vi.fn();
  const app = createTreeApp({ render: () => h(NewProof, { ...props, onClose: closed }) });
  app.use(VueQueryPlugin, { queryClient: client });
  app.use(router);
  app.provide(ssrContextKey, {});
  const root = node('root');
  app.mount(root);
  let up = true;
  const close = () => {
    if (!up) return;
    up = false;
    app.unmount();
    client.clear();
  };
  cleanup.push(close);
  const find = (label: string | RegExp) =>
    all(root).find(
      (n) =>
        n.tag !== 'dialog' &&
        (n.props['aria-label'] === label ||
          (label instanceof RegExp && n.tag === 'button' && label.test(textOf(n).trim()))),
    );
  const click = async (label: string | RegExp, on: unknown = { focus() {}, closest() {} }) => {
    const target = find(label);
    expect(target, textOf(root)).toBeTruthy();
    (target!.props.onClick as (event: unknown) => void)({ currentTarget: on });
    await nextTick();
  };
  const write = async (text: string) => {
    const area = all(root).find((n) => n.tag === 'textarea')!;
    (area.props['onUpdate:modelValue'] as (text: string) => void)(text);
    await nextTick();
  };
  const form = () => all(root).find((n) => n.tag === 'form')!;
  const submit = async () => {
    await (form().props.onSubmit as (event: unknown) => Promise<void>)({ preventDefault() {} });
    await nextTick();
  };
  const attach = async (name: string) => {
    const input = all(root).find((n) => n.props.id === 'composer-files-input')!;
    void (input.props.onChange as (event: unknown) => void)({
      target: { files: [{ name, size: 3 }], value: name },
    });
    await nextTick();
  };
  await vi.waitFor(() => expect(textOf(root)).toContain('Lean 4.'));
  return {
    client,
    closed,
    close,
    find,
    click,
    write,
    submit,
    attach,
    form,
    area: () => all(root).find((n) => n.tag === 'textarea')!,
    create: () => find(/^Create proof/)!,
    text: () => textOf(root).replace(/\s+/g, ' '),
  };
}

const sent = {
  assignee: { type: 'team', teams: { proof: 't' } },
  research_id: null,
  lean_version: 'leanprover/lean4:v4.37.1',
  mathlib_commit: commit('a'),
  attachment_ids: [],
  source_card_id: null,
};

describe('what New proof sends', () => {
  it('sends words to the built-in Proof Team with the default version', async () => {
    const t = await open();
    expect(t.create().props.disabled).toBe(true);
    await t.write('  There are infinitely many primes. ');
    expect(t.create().props.disabled).toBe(false);
    await t.submit();
    expect(posts).toEqual([
      {
        workspace: 'w',
        body: { ...sent, asked: 'There are infinitely many primes.', asked_in: 'words' },
      },
    ]);
    expect(t.closed).toHaveBeenCalledOnce();
  });

  it('sends Lean with the agent, project and version chosen', async () => {
    const t = await open();
    await t.click(/^In Lean$/);
    expect(t.area().props['aria-label']).toBe('Lean statement');
    await t.write('theorem x : True');
    await t.click('Assignee: Proof Team');
    await t.click(/Algebra agent$/);
    await t.click('Project: No project');
    await t.click(/^Number theory$/);
    await t.click('Lean version: Lean 4.37.1');
    await t.click(/^Lean 4\.36\.0/);
    await t.submit();
    expect(posts[0]!.body).toEqual({
      ...sent,
      asked: 'theorem x : True',
      asked_in: 'lean',
      assignee: { type: 'agent', id: 'a' },
      research_id: 'r',
      lean_version: 'leanprover/lean4:v4.36.0',
    });
  });

  it('starts from a study file, its project and its text', async () => {
    const t = await open({ projectId: 'r', lean: 'theorem y : True', sourceStudyId: 'c' });
    expect(t.find(/^In Lean$/)!.props['aria-pressed']).toBe(true);
    await t.submit();
    expect(posts[0]!.body).toMatchObject({
      asked: 'theorem y : True',
      asked_in: 'lean',
      research_id: 'r',
      source_card_id: 'c',
    });
  });
});

describe('what New proof offers', () => {
  it('says which part of a study’s file to keep', async () => {
    const said = 'If the file has several theorems, keep the one to prove and what it uses.';
    const t = await open({ lean: 'theorem y : True', sourceStudyId: 'c' });
    expect(t.text()).toContain(said);
    await t.click(/^In words$/);
    expect(t.text()).not.toContain(said);
    t.close();
    const own = await open();
    await own.click(/^In Lean$/);
    expect(own.text()).not.toContain(said);
  });

  it('offers only Teams and agents that work proofs', async () => {
    const t = await open();
    await t.click('Assignee: Proof Team');
    expect(t.text()).toContain('Algebra agent');
    expect(t.text()).not.toContain('Grounding Team');
    expect(t.text()).not.toContain('Study agent');
    expect(t.text()).not.toContain('Team sets');
    expect(t.text()).not.toContain('Stages');
  });

  it('chooses nobody while the built-in Proof Team is off', async () => {
    const off = team('t', 'Proof Team', 'proof', { turned_off: true });
    const t = await open({}, { teams: [off], agents: [agent('a', 'Algebra agent', 'proof')] });
    await t.write('A theorem');
    expect(t.find('Assignee: Proof Team')).toBeUndefined();
    expect(t.create().props.disabled).toBe(true);
    await t.click('Assignee');
    expect(t.text()).not.toContain('Proof Team');
    await t.click(/Algebra agent/);
    expect(t.create().props.disabled).toBe(false);
    const none = await open({}, { teams: [off], agents: [] });
    expect(none.text()).toContain('No Team or agent works on proofs yet.');
  });

  it('says what to do when nobody works proofs', async () => {
    const t = await open({}, { teams: [team('g', 'Grounding Team', 'grounding')], agents: [] });
    await t.write('A theorem');
    expect(t.text()).toContain('No Team or agent works on proofs yet.');
    expect(t.find('Assignee')).toBeTruthy();
    expect(t.create().props.disabled).toBe(true);
  });

  it('marks the default version and says which need setup', async () => {
    const t = await open();
    await t.click('Lean version: Lean 4.37.1');
    const options = t.text();
    expect(options).toContain('Lean 4.37.1, Mathlib 4.37.1Default. Needs setup, up to 30 minutes');
    expect(options).toContain('Lean 4.36.0, Mathlib 4.36.0Ready');
  });
});

describe('a version that changed', () => {
  it('reloads the versions, says what changed and keeps the draft', async () => {
    const t = await open();
    await t.write('A theorem');
    offered = [{ ...versions[0]!, mathlib_revision: 'v4.37.2', mathlib_commit: commit('b') }];
    refuse = () =>
      Response.json({ error: 'The Mathlib for this Lean version has changed.' }, { status: 409 });
    await t.submit();
    expect(t.text()).toContain(
      'Lean 4.37.1 now comes with Mathlib 4.37.2 instead of Mathlib 4.37.1. Create the proof again to use it.',
    );
    expect(t.closed).not.toHaveBeenCalled();
    refuse = undefined;
    await t.submit();
    expect(posts[1]!.body).toMatchObject({ asked: 'A theorem', mathlib_commit: commit('b') });
  });

  it('never replaces a chosen version that is gone', async () => {
    const t = await open();
    await t.write('A theorem');
    await t.click('Lean version: Lean 4.37.1');
    await t.click(/^Lean 4\.36\.0/);
    offered = [versions[0]];
    refuse = () =>
      Response.json({ error: 'none of your machines has this Lean version' }, { status: 400 });
    await t.submit();
    expect(t.text()).toContain(
      'Lean 4.36.0 is no longer on a machine you can use. Choose another version.',
    );
    expect(t.create().props.disabled).toBe(true);
  });

  it('shows any other refusal as the server words it', async () => {
    const t = await open();
    await t.write('A theorem');
    refuse = () =>
      Response.json({ error: 'An attached file is no longer available' }, { status: 409 });
    await t.submit();
    expect(t.text()).toContain('An attached file is no longer available');
  });
});

describe('a choice that is gone', () => {
  it('says so when the drafted agent no longer exists', async () => {
    const t = await open();
    await t.write('A theorem');
    await t.click('Assignee: Proof Team');
    await t.click(/Algebra agent$/);
    t.close();
    const back = await open({}, { agents: [] });
    expect(back.text()).toContain(
      'The Team or agent you chose is no longer available. Choose another.',
    );
    expect(back.create().props.disabled).toBe(true);
  });

  it('reloads what was chosen after a 404', async () => {
    const t = await open();
    await t.write('A theorem');
    await t.click('Project: No project');
    await t.click(/^Number theory$/);
    await t.click('Assignee: Proof Team');
    await t.click(/Algebra agent$/);
    served = { '/api/teams': [team('t', 'Proof Team', 'proof')] };
    refuse = () => Response.json({ error: 'not found' }, { status: 404 });
    await t.submit();
    expect(t.text()).toContain('The Team or agent you chose is no longer available.');
    expect(t.text()).toContain('The project you chose is no longer available.');
    expect(t.find('Project: No project')).toBeTruthy();
    expect(t.create().props.disabled).toBe(true);
  });

  it('hides no other cause of a 404 behind a project that is gone too', async () => {
    const t = await open({ lean: 'theorem y : True', sourceStudyId: 'c' });
    await t.click('Project: No project');
    await t.click(/^Number theory$/);
    served = { '/api/researches': [] };
    refuse = () => Response.json({ error: 'not found' }, { status: 404 });
    await t.submit();
    expect(t.text()).toContain('The project you chose is no longer available.');
    expect(t.text()).toContain(
      'The assignee, project, study or a file is no longer available. Choose them again.',
    );
  });

  it('still says what a 404 means when the project was already gone', async () => {
    const t = await open({ projectId: 'gone', lean: 'theorem y : True', sourceStudyId: 'c' });
    expect(t.text()).toContain('The project you chose is no longer available.');
    served = { '/api/teams': [team('t', 'Proof Team', 'proof')] };
    refuse = () => Response.json({ error: 'not found' }, { status: 404 });
    await t.submit();
    expect(posts[0]!.body).toMatchObject({ research_id: null });
    expect(t.text()).toContain(
      'The assignee, project, study or a file is no longer available. Choose them again.',
    );
  });
});

describe('a version that changes while the window is open', () => {
  const news =
    'Lean 4.37.1 now comes with Mathlib 4.37.2 instead of Mathlib 4.37.1. Create the proof again to use it.';
  it('is announced before anything is sent, until a version is chosen', async () => {
    const t = await open();
    await t.write('A theorem');
    offered = [
      { ...versions[0]!, mathlib_revision: 'v4.37.2', mathlib_commit: commit('b') },
      versions[1],
    ];
    await t.client.invalidateQueries({ queryKey: keys.proofs('w') });
    await vi.waitFor(() => expect(t.text()).toContain(news));
    await t.click('Lean version: Lean 4.37.1');
    await t.click(/^Lean 4\.36\.0/);
    expect(t.text()).not.toContain(news);
    expect(t.text()).not.toContain('The default version is now');
  });

  it('says nothing when only its readiness changes', async () => {
    const t = await open();
    offered = [{ ...versions[0]!, ready: true }, versions[1]];
    await t.client.invalidateQueries({ queryKey: keys.proofs('w') });
    await t.click('Lean version: Lean 4.37.1');
    await vi.waitFor(() => expect(t.text()).toContain('Default. Ready'));
    expect(t.text()).not.toContain('Create the proof again');
  });
});

describe('the files of a draft', () => {
  const day = 24 * 3600 * 1000;
  afterEach(() => void vi.useRealTimers());

  it('come back when they were uploaded', async () => {
    upload.mockResolvedValue({ id: 'f1', name: 'notes.pdf', size_bytes: 3 });
    const t = await open();
    await t.write('A theorem');
    await t.attach('notes.pdf');
    await vi.waitFor(() => expect(t.create().props.disabled).toBe(false));
    t.close();
    const back = await open();
    await back.submit();
    expect(posts[0]!.body).toMatchObject({ attachment_ids: ['f1'] });
  });

  it('are not lost when the window closes during the upload', async () => {
    upload.mockReturnValue(new Promise(() => {}));
    const t = await open();
    await t.write('A theorem');
    await t.attach('notes.pdf');
    t.close();
    const back = await open();
    expect(back.text()).toContain("notes.pdf: The upload didn't finish. Attach it again.");
    expect(back.create().props.disabled).toBe(true);
    await back.submit();
    expect(posts).toEqual([]);
    await back.click('Remove notes.pdf');
    expect(back.create().props.disabled).toBe(false);
  });

  it('must be attached again once the server has deleted them', async () => {
    upload.mockResolvedValue({ id: 'f1', name: 'notes.pdf', size_bytes: 3 });
    const t = await open();
    await t.write('A theorem');
    await t.attach('notes.pdf');
    await vi.waitFor(() => expect(t.create().props.disabled).toBe(false));
    t.close();
    vi.useFakeTimers({ toFake: ['Date'], now: Date.now() + day });
    const back = await open();
    expect(back.text()).toContain('notes.pdf: The upload has expired. Attach it again.');
    expect(back.create().props.disabled).toBe(true);
  });
});

describe('the draft', () => {
  it('survives closing the window, both ways of stating it', async () => {
    const first = await open();
    await first.write('In my words');
    await first.click(/^In Lean$/);
    await first.write('theorem z : True');
    first.close();
    const again = await open();
    expect(again.find(/^In Lean$/)!.props['aria-pressed']).toBe(true);
    await again.submit();
    expect(posts[0]!.body).toMatchObject({ asked: 'theorem z : True', asked_in: 'lean' });
    again.close();
    // A created proof leaves no draft.
    const last = await open();
    expect(last.create().props.disabled).toBe(true);
  });

  it('never crosses workspaces or accounts', async () => {
    const t = await open();
    await t.write('A secret theorem');
    // Switching while it is open closes it and keeps the text where it was.
    workspaceId.value = 'other';
    expect(t.closed).toHaveBeenCalledOnce();
    t.close();
    for (const where of [{ ws: 'other' }, { ws: 'w', me: 'ben' }]) {
      const elsewhere = await open({}, where);
      expect(elsewhere.create().props.disabled).toBe(true);
      elsewhere.close();
    }
    const back = await open();
    expect(back.create().props.disabled).toBe(false);
  });

  it('is left alone by a proof that starts from a study', async () => {
    const mine = await open();
    await mine.write('Mine');
    mine.close();
    const study = await open({ lean: 'theorem y : True' });
    await study.submit();
    study.close();
    const back = await open();
    await back.submit();
    expect(posts[1]!.body).toMatchObject({ asked: 'Mine', asked_in: 'words' });
  });

  it('is left alone by an empty file of a study', async () => {
    const mine = await open();
    await mine.write('Mine');
    mine.close();
    const study = await open({ lean: '', sourceStudyId: 'c' });
    expect(study.find(/^In Lean$/)!.props['aria-pressed']).toBe(true);
    await study.write('theorem y : True');
    study.close();
    const back = await open();
    await back.submit();
    expect(posts[0]!.body).toMatchObject({ asked: 'Mine', asked_in: 'words' });
  });

  it('ignores a stored draft it cannot read', async () => {
    saved.set('lykeion.proof-draft:ana:w', '{"mode":7,"words":{},"files":"x"}');
    const t = await open();
    expect(t.create().props.disabled).toBe(true);
  });
});

describe('the keyboard', () => {
  const key = (name: string, target: unknown = { closest: () => null }) => ({
    key: name,
    target,
    preventDefault: vi.fn(),
    stopPropagation: vi.fn(),
  });

  it('moves through an open menu with the arrows', async () => {
    const t = await open();
    const items = [0, 1, 2].map(() => ({ focus: vi.fn() }));
    const menu = { querySelectorAll: () => items };
    const press = (name: string, on: unknown) => {
      (globalThis.document as unknown as { activeElement: unknown }).activeElement = on;
      (t.form().props.onKeydown as (event: unknown) => void)(key(name, { closest: () => menu }));
    };
    press('ArrowDown', null);
    expect(items[0]!.focus).toHaveBeenCalledOnce();
    press('ArrowDown', items[2]);
    expect(items[0]!.focus).toHaveBeenCalledTimes(2);
    press('ArrowUp', null);
    expect(items[2]!.focus).toHaveBeenCalledOnce();
  });

  it('opens a menu on the choice in force, not on its first option', async () => {
    const t = await open();
    const focused: string[] = [];
    const option = (name: string) => ({ focus: () => focused.push(name) });
    const pill = (checked: unknown) => ({
      focus() {},
      closest: (selector: string) =>
        selector === '.property-anchor' && {
          querySelector: (what: string) =>
            what === '[aria-checked="true"]' ? checked : option('first'),
        },
    });
    await t.click('Project: No project', pill(option('checked')));
    await nextTick();
    expect(focused).toEqual(['checked']);
    await t.click('Lean version: Lean 4.37.1', pill(null));
    await nextTick();
    expect(focused).toEqual(['checked', 'first']);
  });

  it('keeps one menu open at a time', async () => {
    const t = await open();
    await t.click('Assignee: Proof Team');
    await t.click('Project: No project');
    expect(t.find('Search assignees')).toBeUndefined();
    expect(t.find('Choose project')).toBeTruthy();
    await t.click('Assignee: Proof Team');
    expect(t.find('Search assignees')).toBeTruthy();
    expect(t.find('Choose project')).toBeUndefined();
  });

  it('closes a menu before the window with Escape', async () => {
    const t = await open();
    await t.click('Project: No project');
    const escape = key('Escape');
    (t.form().props.onKeydown as (event: unknown) => void)(escape);
    await nextTick();
    expect(escape.stopPropagation).toHaveBeenCalled();
    expect(t.find(/^Number theory$/)).toBeUndefined();
    // With no menu open Escape is left to the window.
    const second = key('Escape');
    (t.form().props.onKeydown as (event: unknown) => void)(second);
    expect(second.preventDefault).not.toHaveBeenCalled();
  });

  it.each([{ metaKey: true }, { ctrlKey: true }])('submits with %o and Enter', async (modifier) => {
    const t = await open();
    await t.write('A theorem');
    (t.form().props.onKeydown as (event: unknown) => void)({ ...key('Enter'), ...modifier });
    await vi.waitFor(() => expect(posts).toHaveLength(1));
  });
});
