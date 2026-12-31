import type { DecisionItem } from '../../api/types';

// Matches the server's window for reopening a machine-offline notice.
export const machineOfflineHistoryWindow = 60 * 60 * 1000;

const collapsible = (item: DecisionItem): boolean =>
  item.kind === 'machine_offline' &&
  !!item.runtime_id &&
  !!item.resolved_at &&
  item.status === 'dismissed' &&
  !item.archived_at;

// History is newest first. Resolved notices of one runtime that follow each
// other within an hour are shown as the newest one, with all of them kept as
// members. Other runtimes' and other kinds of entries do not break an episode.
export function collapseOfflineHistory(history: DecisionItem[]): {
  items: DecisionItem[];
  groups: Map<string, DecisionItem[]>;
} {
  const items: DecisionItem[] = [];
  const groups = new Map<string, DecisionItem[]>();
  const episodes = new Map<string, DecisionItem[]>();
  for (const item of history) {
    const key =
      item.kind === 'machine_offline' && item.runtime_id
        ? JSON.stringify([item.workspace_id, item.user_id, item.runtime_id])
        : null;
    if (!key || !collapsible(item)) {
      if (key) episodes.delete(key);
      items.push(item);
      continue;
    }
    const episode = episodes.get(key);
    const newer = episode?.[episode.length - 1];
    if (
      episode &&
      newer &&
      Date.parse(newer.created_at) - Date.parse(item.resolved_at!) <= machineOfflineHistoryWindow
    ) {
      episode.push(item);
      groups.set(episode[0]!.id, episode);
      continue;
    }
    episodes.set(key, [item]);
    items.push(item);
  }
  return { items, groups };
}
