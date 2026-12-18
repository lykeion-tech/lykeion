import { describe, expect, it } from 'vitest';
import { lowSpaceMachines } from './low-space';
import type { StorageReport } from '../../../api/types';

const machine = (daemon_id: string, name: string, low_space?: boolean) =>
  ({
    daemon_id,
    name,
    online: true,
    low_space,
    snapshot: null,
  }) as StorageReport['machines'][number];

describe('lowSpaceMachines', () => {
  it('lists only machines whose disk is nearly full, in report order', () => {
    const report = {
      machines: [
        machine('a', 'Lab Mac', true),
        machine('b', 'Laptop', false),
        machine('c', 'Old'),
        machine('d', 'Server', true),
      ],
    } as StorageReport;
    expect(lowSpaceMachines(report)).toEqual([
      { daemonId: 'a', name: 'Lab Mac' },
      { daemonId: 'd', name: 'Server' },
    ]);
  });

  it('is empty before the report loads', () => {
    expect(lowSpaceMachines(undefined)).toEqual([]);
  });
});
