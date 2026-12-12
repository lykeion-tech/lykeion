export const KINDS: readonly ['native', 'oauth', 'key', 'local', 'cli-guided'];
export const CATEGORIES: Record<string, string>;
export function validateApp(app: unknown, fileSlug: string): string[];
export function validateCatalog(
  catalog: unknown,
  appSlugs: string[],
  known: { teams: string[]; skills: string[]; connectors: string[]; apps: string[] },
): string[];
