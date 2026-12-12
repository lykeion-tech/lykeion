export type LegacyQuery = Record<string, unknown>;

// Where a machine lives: the sidebar page, not a Settings section.
export function machinesPath(id?: string): string {
  return id ? '/machines/' + encodeURIComponent(id) : '/machines';
}

// Old links pointed at /settings?tab=machines&machine=<id> (and /settings/machines). Returns the new location, or
// null when the settings link is not about machines.
export function legacyMachinesTarget(
  section: string | undefined,
  query: LegacyQuery,
): { path: string; query: Record<string, string> } | null {
  if (section !== 'machines' && query.tab !== 'machines') return null;
  const machine = typeof query.machine === 'string' && query.machine ? query.machine : undefined;
  return {
    path: machinesPath(machine),
    query: query.desktopProfile === '1' ? { desktopProfile: '1' } : {},
  };
}
