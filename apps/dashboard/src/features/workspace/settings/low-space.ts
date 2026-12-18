import { computed } from 'vue';
import { useStorage } from '../../../api/queries';
import type { StorageReport } from '../../../api/types';

export const lowSpaceMachines = (report: StorageReport | undefined) =>
  (report?.machines ?? [])
    .filter((machine) => machine.low_space)
    .map((machine) => ({ daemonId: machine.daemon_id, name: machine.name }));

export function useLowSpaceMachines() {
  const storage = useStorage({ poll: false });
  return computed(() => lowSpaceMachines(storage.data.value));
}
