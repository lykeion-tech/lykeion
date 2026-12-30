export type ModelCatalog = {
  date: string;
  providers: Record<string, Record<string, [number, number, number, number]>>;
};
export const PROVIDERS: string[];
export function buildCatalog(api: unknown, date: string): ModelCatalog;
export function printCatalog(catalog: ModelCatalog): string;
