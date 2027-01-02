// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import {
  allOf,
  answer,
  button,
  closeLab,
  field,
  fill,
  hasButton,
  key,
  one,
  openLab,
  page,
  press,
  refuse,
  runtime,
  sent,
} from '../../../../../tests/lab';

afterEach(closeLab);
const linux = (over = {}) => runtime({ os: 'linux', ...over });
const rename = async (name: string) => {
  await press('Rename');
  await fill(one('input', 'Name'), name);
  await press('Save');
};

it('lists machines, the reachable ones first', async () => {
  await openLab('/machines', {
    'GET /api/runtimes': [
      runtime({ id: 'r2', daemon_id: 'd2', device_name: 'Attic', status: 'offline' }),
      runtime({ active_runs: 2 }),
      runtime({ id: 'r3', harness: 'codex' }),
    ],
  });
  const rows = allOf('.machine-row').map((row) => row.textContent!.replace(/\s+/g, ' '));
  expect(rows).toHaveLength(2);
  expect(rows[0]).toMatch(/Lab Mac.*Online.*2 runtimes.*2 runs/);
  expect(rows[1]).toMatch(/Attic.*Offline.*1 runtime/);
});

it('gives the commands for another computer, per platform', async () => {
  await openLab('/machines', { 'GET /api/runtimes': [] });
  expect(page()).toContain('No computers connected');
  await press('Add a machine');
  const shown = () => one('#machine-commands').textContent;
  expect(shown()).toContain('./lyk');
  await key(one('[aria-label="Computer platform"]'), 'ArrowRight');
  expect(shown()).toContain('lyk.exe');
  expect(document.activeElement?.textContent).toContain('Windows');
});

it('renames every runtime of a machine, and says why it could not', async () => {
  await openLab('/machines/d1', {
    'GET /api/runtimes': [runtime(), runtime({ id: 'r3', harness: 'codex' })],
    'PATCH /api/runtimes/*': undefined,
  });
  await rename(' Bench ');
  expect(sent('PATCH', '/api/runtimes/r1')[0]!.body).toEqual({ custom_name: 'Bench' });
  expect(sent('PATCH', '/api/runtimes/r3')).toHaveLength(1);
  expect(allOf('input', 'Name')).toHaveLength(0);
  answer({ 'PATCH /api/runtimes/*': refuse(404, 'not found') });
  await rename('Bench 2');
  expect(one('[role="alert"]').textContent).toBe('Only the machine’s owner can rename it.');
});

it('removes only a machine that is offline, and only when confirmed', async () => {
  const { router } = await openLab('/machines/d1', { 'DELETE /api/runtimes/*': undefined });
  expect(hasButton('Remove')).toBe(false);
  closeLab();
  await openLab('/machines/d1', {
    'GET /api/runtimes': [runtime({ status: 'offline' })],
    'DELETE /api/runtimes/*': refuse(500, 'Try later'),
  });
  vi.stubGlobal('confirm', () => false);
  await press('Remove');
  expect(sent('DELETE', '/api/runtimes/r1')).toHaveLength(0);
  vi.stubGlobal('confirm', () => true);
  await press('Remove');
  expect(page()).toContain('Try later');
  answer({ 'DELETE /api/runtimes/*': undefined });
  await press('Remove');
  expect(router.currentRoute.value.path).not.toContain('d1');
});

it('says what stops a machine from running agents', async () => {
  await openLab('/machines/d1', {
    'GET /api/runtimes': [
      runtime({
        unhealthy_reason: 'sign_in',
        bases: {
          sandbox: 'failed: bubblewrap is missing',
          r: 'failed: bounded scientific environment setup is unavailable on this machine: install Docker',
        },
      } as never),
    ],
  });
  expect(page()).toContain("Can't run agents: bubblewrap is missing");
  expect(page()).toContain('Needs attention: Agent CLI needs sign-in');
  expect(page()).toMatch(/scientific setup for R is unavailable.*install Docker/);
});

it('leaves a colleague’s machine to its owner', async () => {
  await openLab('/machines/d1', { 'GET /api/runtimes': [linux({ owner_id: 'u2' })] });
  expect(page()).toContain('Ben');
  expect(button(/Sharing details/).disabled).toBe(true);
});

it('shares a CLI with chosen colleagues', async () => {
  await openLab('/machines/d1', {
    'GET /api/runtimes': [linux({ harness: 'hermes' })],
    'PUT /api/runtimes/*/sharing': undefined,
  });
  await press(/Sharing details/);
  await press(field(/^Share Hermes/));
  await press(field('Share with Ben'));
  expect(page()).toContain("Colleagues' agents can read the API key Hermes Agent uses");
  await press('Save sharing');
  expect(sent('PUT', '/api/runtimes/r1/sharing')[0]!.body).toEqual({
    visibility: 'private',
    shared_with: ['u2'],
  });
});

it('names the runs that stop with sharing before it stops them', async () => {
  await openLab('/machines/d1', {
    'GET /api/runtimes': [linux({ visibility: 'workspace' })],
    'PUT /api/runtimes/*/sharing': ({ body }: { body: { confirm?: string[] } }) =>
      body.confirm
        ? undefined
        : refuse(409, 'busy', {
            affected: [{ run_id: 'x1', study_title: 'Sleep and memory', colleague: 'Ben' }],
          }),
  });
  await press(/Sharing details/);
  await press('Stop sharing');
  expect(page()).toContain('Sleep and memory · Ben');
  await press('Cancel');
  expect(sent('PUT', '/api/runtimes/r1/sharing')).toHaveLength(1);
  await press('Stop sharing');
  await press('Confirm stop sharing');
  expect(sent('PUT', '/api/runtimes/r1/sharing').at(-1)!.body).toEqual({
    visibility: 'private',
    shared_with: [],
    confirm: ['x1'],
  });
});
