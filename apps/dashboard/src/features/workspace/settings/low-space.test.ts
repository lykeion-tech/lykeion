import { describe, expect, it } from 'vitest';
import { createApp, effectScope } from 'vue';
import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { keys } from '../../../api/keys';
import { workspaceId } from '../../../api/session';
import { lowSpaceMachines, useLowSpaceMachines } from './low-space';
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

describe('useLowSpaceMachines', () => {
  it('reads the storage report without polling it from every page', () => {
    workspaceId.value = 'w';
    const client = new QueryClient();
    client.setQueryData(keys.me, { id: 'owner' });
    const app = createApp({});
    app.use(VueQueryPlugin, { queryClient: client });
    const scope = effectScope();
    try {
      app.runWithContext(() => scope.run(() => useLowSpaceMachines()));
      const query = client.getQueryCache().find({ queryKey: [...keys.storage('w'), 'owner'] });
      expect(query?.observers).toHaveLength(1);
      expect(query?.observers[0]?.options.refetchInterval).toBeFalsy();
    } finally {
      scope.stop();
      client.clear();
      workspaceId.value = '';
    }
  });
});
