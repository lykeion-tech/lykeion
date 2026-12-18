import { expect, it } from 'vitest';
import type { StorageItem } from '../../../api/types';
import { deletionNote, layoutTreemap } from './storage-treemap';

const GB = 1e9;
const item = (key: string, bytes: number, kind: StorageItem['kind'] = 'study'): StorageItem => ({
  key,
  kind,
  path: `/work/${key}`,
  bytes,
  complete: true,
  in_use: false,
});

it('lays out tiles proportional to size and groups small items', () => {
  const small = [2.2, 1.9, 0.5, 0.4, 0.3, 0.2, 0.1].map((gb, i) => item(`s${i}`, gb * GB));
  const items = [item('a', 12.4 * GB), item('b', 9.1 * GB), item('c', 6.3 * GB), item('d', 4.8 * GB), ...small];
  const total = items.reduce((sum, it) => sum + it.bytes, 0);
  const tiles = layoutTreemap(items, 0.07);
  const area = tiles.reduce((sum, t) => sum + t.w * t.h, 0);
  expect(area).toBeCloseTo(1, 9);
  for (const t of tiles) {
    const bytes = t.item ? t.item.bytes : t.group!.reduce((sum, it) => sum + it.bytes, 0);
    expect(t.w * t.h).toBeCloseTo(bytes / total, 6);
    expect(t.x).toBeGreaterThanOrEqual(-1e-9);
    expect(t.y).toBeGreaterThanOrEqual(-1e-9);
    expect(t.x + t.w).toBeLessThanOrEqual(1 + 1e-9);
    expect(t.y + t.h).toBeLessThanOrEqual(1 + 1e-9);
  }
  const groups = tiles.filter((t) => t.group);
  expect(groups).toHaveLength(1);
  expect(groups[0].item).toBeNull();
  expect(groups[0].group).toHaveLength(7);
});

it('groups items under the default 3% share', () => {
  const tiles = layoutTreemap([item('big', 100), item('tiny1', 1), item('tiny2', 1)]);
  expect(tiles.filter((t) => t.item).map((t) => t.item!.key)).toEqual(['big']);
  expect(tiles.find((t) => t.group)?.group?.map((i) => i.key)).toEqual(['tiny1', 'tiny2']);
});

it('does not group a single small item', () => {
  const tiles = layoutTreemap([item('big', 100), item('tiny', 1)]);
  expect(tiles.map((t) => t.item?.key)).toEqual(['big', 'tiny']);
});

it('handles empty, zero and single inputs without NaN', () => {
  expect(layoutTreemap([])).toEqual([]);
  expect(layoutTreemap([item('z', 0), item('y', 0)])).toEqual([]);
  expect(layoutTreemap([item('one', 5), item('zero', 0)])).toEqual([
    { item: item('one', 5), x: 0, y: 0, w: 1, h: 1 },
  ]);
  for (const t of layoutTreemap([item('a', 3), item('b', 1), item('c', 1e-3)])) {
    for (const v of [t.x, t.y, t.w, t.h]) expect(Number.isFinite(v) && v >= 0).toBe(true);
  }
});

it('explains what deleting each kind means', () => {
  expect(deletionNote('study')).toBe('Agents reopen this folder when the study runs again.');
  expect(deletionNote('cache')).toBe('Safe to delete: recreated when needed.');
  expect(deletionNote('builds')).toBe('Safe to delete: recreated when needed.');
  expect(deletionNote('environment')).toBe('Used by every study; rebuilt on the next run.');
  expect(deletionNote('state')).toBe('');
});
