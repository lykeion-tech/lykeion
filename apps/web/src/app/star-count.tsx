'use client';

import { createContext, useContext } from 'react';

const units: [number, string][] = [[1_000_000, 'M'], [1000, 'k']];

// 1234 → 1.2k, 12345 → 12k, 999_500 → 1M. A count that would round to 1000 of one unit moves to the next, so it never reads 1000k.
export function formatStars(count: number) {
  for (const [size, unit] of units) {
    if (count < size - size / 2000) continue;
    const value = count / size;
    return `${value.toFixed(value >= 9.95 ? 0 : 1).replace(/\.0$/, '')}${unit}`;
  }
  return String(count);
}

// The star count is read once at build time (see github-stars.ts) and handed down from the root layout, so
// visitors' browsers never call GitHub. null means it was unavailable and the button shows a plain "Star".
const StarCount = createContext<number | null>(null);
export const StarCountProvider = StarCount.Provider;
export const useStarCount = () => useContext(StarCount);
