export type Sources = {
  apps: Map<string, unknown>;
  catalog: { order: string[]; featured: unknown; updatedAt: string };
};
export type Exported = {
  teams: unknown[];
  skills: unknown[];
  connectors: unknown[];
  notice: string;
};

export function readSources(root: string): Sources;
export function svgProblems(svg: string): string[];
export function problems(root: string, sources: Sources, exported: Exported): string[];
export function buildOutputs(
  sources: Sources,
  exported: Exported,
  icons: Record<string, string>,
): Record<string, string>;
export function sync(
  root: string,
  options?: { check?: boolean; exported?: Exported },
): { errors: string[]; stale: string[] };
