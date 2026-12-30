import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { buildCatalog, printCatalog, PROVIDERS } from '../scripts/sync-model-catalog.mjs';

const model = { open_weights: true, limit: { context: 1000 }, cost: { input: 0.5, output: 2 } };
const api = () =>
  Object.fromEntries(PROVIDERS.map((key) => [key, { models: { 'b/two': model, 'a/one': {} } }]));

describe('the model catalog', () => {
  it('keeps what the picker shows, and nothing for what models.dev does not say', () => {
    const { date, providers } = buildCatalog(api(), '2026-12-29');
    expect(date).toBe('2026-12-29');
    expect(Object.entries(providers.openrouter!)).toEqual([
      ['a/one', [0, 0, 0, 0]],
      ['b/two', [1, 1000, 0.5, 2]],
    ]);
    // A subscription's list price is not what the person pays.
    expect(providers['github-copilot']!['b/two']).toEqual([1, 1000, 0, 0]);
  });

  it('refuses a missing provider or date rather than publish a partial catalog', () => {
    expect(() => buildCatalog({ ...api(), openrouter: { models: {} } }, '2026-12-29')).toThrow(
      'openrouter',
    );
    expect(() => buildCatalog(api(), '')).toThrow('date');
  });

  it('is committed as the script prints it', () => {
    const file = readFileSync('packages/model-catalog/catalog.json', 'utf8');
    const catalog = JSON.parse(file);
    expect(printCatalog(catalog)).toBe(file);
    expect(Object.keys(catalog.providers)).toEqual(PROVIDERS);
  });
});
