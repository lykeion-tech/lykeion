import { readText, writeText } from '../storage';

const key = 'lykeion.returnlink';
const kept = /^\/(slack\/link\?|settings\?tab=plan(&|$)|shared\/[\w-]+$)/;
// A Slack link, a Plan link or a shared chat link survives sign-in and onboarding
// (tab session only). Nothing else is kept.
export function rememberReturnLink(fullPath: string) {
  if (kept.test(fullPath)) writeText(key, fullPath, 'session');
}
export function takeReturnLink(): string {
  const saved = readText(key, 'session');
  if (!saved || !kept.test(saved)) return '';
  writeText(key, '', 'session');
  return saved;
}
// Whether navigation reached target; a target may carry a query that route.path never has.
export const landedOn = (route: { path: string }, target: string) =>
  route.path === target.split('?')[0];
