// Calendar days are counted in the viewer's chosen time zone, not UTC.
function dayNumber(at: Date, timeZone: string): number {
  const [y, m, d] = new Intl.DateTimeFormat('en-CA', {
    timeZone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  })
    .format(at)
    .split('-')
    .map(Number);
  return Date.UTC(y, m - 1, d) / 86_400_000;
}
function daysAgo(at: Date, timeZone: string, now: Date): number {
  return dayNumber(now, timeZone) - dayNumber(at, timeZone);
}
const clock = (at: Date, timeZone: string) =>
  at.toLocaleTimeString(undefined, { timeZone, hour: '2-digit', minute: '2-digit' });

/** A message's time today, or its date and time on an earlier day. */
export function messageTime(iso: string, timeZone: string, now = new Date()): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return '';
  if (daysAgo(at, timeZone, now) <= 0) return clock(at, timeZone);
  const sameYear =
    at.toLocaleDateString('en', { timeZone, year: 'numeric' }) ===
    now.toLocaleDateString('en', { timeZone, year: 'numeric' });
  const date = at.toLocaleDateString(undefined, {
    timeZone,
    day: 'numeric',
    month: 'short',
    ...(sameYear ? {} : { year: 'numeric' }),
  });
  return `${date}, ${clock(at, timeZone)}`;
}

/** A chat's last activity in the sidebar: its time today, else whole days ago ("2d"). */
export function chatAge(iso: string, timeZone: string, now = new Date()): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return '';
  const days = daysAgo(at, timeZone, now);
  return days <= 0 ? clock(at, timeZone) : `${days}d`;
}
