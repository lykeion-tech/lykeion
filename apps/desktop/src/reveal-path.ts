import { realpathSync } from 'node:fs';
import path from 'node:path';

const real = (candidate: string) => {
  try {
    return realpathSync.native(candidate);
  } catch {
    return null;
  }
};

// The renderer names the folder to reveal, so only Lykeion's own folders pass:
// symlinks are resolved first, so a link inside a root cannot point elsewhere.
export function allowedRevealPath(candidate: string, roots: string[]): string | null {
  if (!candidate || !path.isAbsolute(candidate)) return null;
  const target = real(path.resolve(candidate));
  if (!target) return null;
  for (const root of roots) {
    const base = real(root);
    if (base && (target === base || target.startsWith(base + path.sep))) return target;
  }
  return null;
}
