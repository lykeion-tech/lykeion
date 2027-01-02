import { providers } from '../../../../packages/providers';

export { providers };
export type Harness = string;

export const backends = providers.map((p) => ({ id: p.key, label: p.name }));

// An unknown key (a newer server) shows as itself.
export function backendLabel(harness: string): string {
  return backends.find((backend) => backend.id === harness)?.label ?? harness;
}

// Whether a shared machine runs this CLI for colleagues, as agent.GuestCapable
// decides on the server: only one that works with an API key.
export const lendsKey = (harness: string) => harness === 'hermes';

// Registry providers a machine reported, in registry order; keep stays listed so
// a saved value never vanishes. Nothing reported lists them all.
export function reportedBackends(reported: readonly string[], keep = '') {
  const seen = new Set(reported);
  const some = backends.filter((b) => seen.has(b.id) || b.id === keep);
  return seen.size ? some : backends;
}
