export type ModelCatalog = {
  date: string;
  providers: Record<string, Record<string, [number, number, number, number]>>;
};
export const PROVIDERS: string[];
export function buildCatalog(api: unknown, date: string): ModelCatalog;
export function printCatalog(catalog: ModelCatalog): string;
export type Prices = Record<string, number[][]>;
export function buildPrices(api: unknown): Prices;
export function printPrices(prices: Prices): string;
