import type { Build } from '../types';

// A paper compiles once when it opens, so its PDF is current without a click.
// Its live text can be ahead of its saved snapshots, so a finished build is
// not proof the PDF matches; only a build already under way is left alone.
export function shouldAutoBuild(latest: Build | undefined, archived: boolean): boolean {
  if (archived) return false;
  return latest?.status !== 'queued' && latest?.status !== 'running';
}
