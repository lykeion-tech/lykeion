import type { QueryClient } from '@tanstack/vue-query';
import { api } from './client';
import { keys } from './keys';
import type { StoreTeam } from './types';

// Turns the named built-in Teams off or on, and returns once the lists that
// follow from it are read again.
export async function saveBuiltInTeams(
  client: QueryClient,
  workspace: string,
  turnedOff: Record<string, boolean>,
): Promise<void> {
  await api('PATCH', `/api/workspaces/${workspace}/built-in-teams`, { turned_off: turnedOff });
  // Saved, even if reading the lists again fails.
  client.setQueryData<StoreTeam[]>(keys.teams(workspace, '', ''), (rows) =>
    rows?.map((row) => (row.id in turnedOff ? { ...row, turned_off: turnedOff[row.id] } : row)),
  );
  await Promise.all(
    [keys.packs(workspace), keys.agents(workspace), keys.labChart(workspace)].map((queryKey) =>
      client.invalidateQueries({ queryKey }),
    ),
  );
}
