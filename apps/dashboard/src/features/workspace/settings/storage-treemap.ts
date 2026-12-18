import type { StorageItem } from '../../../api/types';

// A tile in the unit square; `group` holds the items folded into one
// "smaller items" tile, whose `item` is null.
export interface Tile {
  item: StorageItem | null;
  group?: StorageItem[];
  x: number;
  y: number;
  w: number;
  h: number;
}

interface Entry {
  item: StorageItem | null;
  group?: StorageItem[];
  share: number;
}

/** Squarified treemap (Bruls, Huizing, van Wijk) of items by size. Items
 * under `minShare` of the total fold into one tile when there are two or more. */
export function layoutTreemap(items: StorageItem[], minShare = 0.03): Tile[] {
  const sized = items.filter((it) => it.bytes > 0).sort((a, b) => b.bytes - a.bytes);
  const total = sized.reduce((sum, it) => sum + it.bytes, 0);
  if (!total) return [];
  const small = sized.filter((it) => it.bytes / total < minShare);
  const entries: Entry[] = (small.length > 1 ? sized.filter((it) => !small.includes(it)) : sized).map(
    (item) => ({ item, share: item.bytes / total }),
  );
  if (small.length > 1) {
    entries.push({ item: null, group: small, share: small.reduce((s, it) => s + it.bytes, 0) / total });
  }
  const tiles: Tile[] = [];
  let x = 0,
    y = 0,
    w = 1,
    h = 1;
  let row: Entry[] = [];
  const worst = (r: Entry[], side: number) => {
    const sum = r.reduce((s, e) => s + e.share, 0);
    const max = Math.max(...r.map((e) => e.share));
    const min = Math.min(...r.map((e) => e.share));
    return Math.max((side * side * max) / (sum * sum), (sum * sum) / (side * side * min));
  };
  const place = (r: Entry[]) => {
    const sum = r.reduce((s, e) => s + e.share, 0);
    if (w >= h) {
      const rw = sum / h;
      let cy = y;
      for (const e of r) {
        const eh = e.share / rw;
        tiles.push({ item: e.item, ...(e.group ? { group: e.group } : {}), x, y: cy, w: rw, h: eh });
        cy += eh;
      }
      x += rw;
      w -= rw;
    } else {
      const rh = sum / w;
      let cx = x;
      for (const e of r) {
        const ew = e.share / rh;
        tiles.push({ item: e.item, ...(e.group ? { group: e.group } : {}), x: cx, y, w: ew, h: rh });
        cx += ew;
      }
      y += rh;
      h -= rh;
    }
  };
  for (const e of entries) {
    const side = Math.min(w, h);
    if (row.length && worst([...row, e], side) > worst(row, side)) {
      place(row);
      row = [];
    }
    row.push(e);
  }
  if (row.length) place(row);
  return tiles;
}

const notes: Partial<Record<StorageItem['kind'], string>> = {
  study: 'Agents reopen this folder when the study runs again.',
  cache: 'Safe to delete: recreated when needed.',
  builds: 'Safe to delete: recreated when needed.',
  environment: 'Used by every study; rebuilt on the next run.',
};

/** What deleting an item of this kind means, or '' when there is nothing to say. */
export function deletionNote(kind: StorageItem['kind']): string {
  return notes[kind] ?? '';
}
