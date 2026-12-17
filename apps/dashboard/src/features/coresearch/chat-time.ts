// Building an Intl formatter costs far more than formatting with one, and these
// run for every message on every render: keep one set per time zone.
const formatters = new Map<string, ReturnType<typeof makeFormatters>>();
function makeFormatters(timeZone: string) {
  return {
    day: new Intl.DateTimeFormat('en-CA', {
      timeZone,
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
    }),
    clock: new Intl.DateTimeFormat(undefined, { timeZone, hour: '2-digit', minute: '2-digit' }),
    date: new Intl.DateTimeFormat(undefined, { timeZone, day: 'numeric', month: 'short' }),
    dateYear: new Intl.DateTimeFormat(undefined, {
      timeZone,
      day: 'numeric',
      month: 'short',
      year: 'numeric',
    }),
  };
}
function formattersFor(timeZone: string) {
  let f = formatters.get(timeZone);
  if (!f) formatters.set(timeZone, (f = makeFormatters(timeZone)));
  return f;
}

// Calendar days are counted in the viewer's chosen time zone, not UTC.
function calendarDay(at: Date, timeZone: string): { year: number; day: number } {
  const [y, m, d] = formattersFor(timeZone).day.format(at).split('-').map(Number);
  return { year: y, day: Date.UTC(y, m - 1, d) / 86_400_000 };
}

/** A message's time today, or its date and time on an earlier day. */
export function messageTime(iso: string, timeZone: string, now = new Date()): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return '';
  const f = formattersFor(timeZone);
  const then = calendarDay(at, timeZone),
    today = calendarDay(now, timeZone);
  if (today.day - then.day <= 0) return f.clock.format(at);
  const date = (then.year === today.year ? f.date : f.dateYear).format(at);
  return `${date}, ${f.clock.format(at)}`;
}

/** A chat's last activity in the sidebar: its time today, else whole days ago ("2d"). */
export function chatAge(iso: string, timeZone: string, now = new Date()): string {
  const at = new Date(iso);
  if (Number.isNaN(at.getTime())) return '';
  const days = calendarDay(now, timeZone).day - calendarDay(at, timeZone).day;
  return days <= 0 ? formattersFor(timeZone).clock.format(at) : `${days}d`;
}
