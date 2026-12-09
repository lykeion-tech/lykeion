// ISO dates (YYYY-MM-DD) shown as "Dec 9, 2026", in UTC so the build machine's zone can't shift the day.
export function displayDate(iso: string) {
  return new Date(`${iso}T00:00:00Z`).toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric', timeZone: 'UTC' });
}
