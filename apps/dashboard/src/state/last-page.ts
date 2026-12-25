import type { RouteLocationNormalized, Router } from 'vue-router';
import { workspaceId } from '../api/session';
import { movedPath } from '../lib/moved-path';
import { readJSON, writeJSON } from '../storage';

// The one owner of 'lykeion.last-page': the last page opened in each workspace,
// so reopening Lykeion returns there. A workspace with none starts in Coresearch.
const key = 'lykeion.last-page';
const skipped = /^\/(?:onboarding|signin|invite)(?:[/?#]|$)/;

function saved(): Record<string, string> {
  const value = readJSON<unknown>(key, {});
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, string>)
    : {};
}

export function lastPage(workspace = workspaceId.value): string {
  const path = workspace ? saved()[workspace] : undefined;
  return typeof path === 'string' && path.startsWith('/') && !path.startsWith('//') && path !== '/'
    ? movedPath(path)
    : '/coresearch';
}

export function rememberPage(to: RouteLocationNormalized, workspace = workspaceId.value) {
  if (!workspace || to.meta.bare || to.meta.public || skipped.test(to.path)) return;
  // Without the hash: sign-in checks it landed on the path, and a hash only scrolls.
  const path = to.fullPath.split('#')[0]!;
  const all = saved();
  if (all[workspace] === path) return;
  writeJSON(key, { ...all, [workspace]: path });
}

export function registerLastPage(router: Pick<Router, 'afterEach'>) {
  router.afterEach((to, _from, failure) => {
    if (!failure) rememberPage(to);
  });
}
