import { describe, expect, it } from 'vitest';
import { legacyMachinesTarget, machinesPath } from '../../lib/machines-link';

describe('machinesPath', () => {
  it('points at the Machines page, with the machine when there is one', () => {
    expect(machinesPath()).toBe('/machines');
    expect(machinesPath('m1')).toBe('/machines/m1');
    expect(machinesPath('local:placeholder')).toBe('/machines/local%3Aplaceholder');
  });
});

describe('legacyMachinesTarget', () => {
  it('redirects the old Settings tab and keeps the machine and desktop profile', () => {
    expect(legacyMachinesTarget('profile', { tab: 'machines' })).toEqual({
      path: '/machines',
      query: {},
    });
    expect(legacyMachinesTarget(undefined, { tab: 'machines', machine: 'm1' })).toEqual({
      path: '/machines/m1',
      query: {},
    });
    expect(legacyMachinesTarget('machines', { machine: 'm1', desktopProfile: '1' })).toEqual({
      path: '/machines/m1',
      query: { desktopProfile: '1' },
    });
  });
  it('leaves every other settings link alone', () => {
    expect(legacyMachinesTarget('skills', {})).toBeNull();
    expect(legacyMachinesTarget(undefined, { tab: 'communication' })).toBeNull();
  });
});
