import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import {
  buildCatalog,
  buildPrices,
  printCatalog,
  printPrices,
  PROVIDERS,
} from '../scripts/sync-model-catalog.mjs';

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
    const prices = readFileSync('server/internal/pricing/openrouter.gen.json', 'utf8');
    expect(printPrices(JSON.parse(prices))).toBe(prices);
  });

  it('prices only what it knows, and never a cached token below what is known', () => {
    const cost = { input: 1, output: 4 };
    const band = (size: number, more = {}) => ({
      input: 2,
      output: 8,
      tier: { type: 'context', size },
      ...more,
    });
    const models = {
      'b/cached': { cost: { ...cost, cache_read: 0.1, cache_write: 1.25 } },
      'a/plain': { cost: { ...cost, cache_read: 0 } },
      'c/bands': { cost: { ...cost, tiers: [band(400), band(200, { cache_read: 0.2 })] } },
      'd/x:free': {},
      'openrouter/free': { cost: { input: 0, output: 0 } },
      'e/zero': { cost: { input: 0, output: 0 } },
      'f/half': { cost: { input: 1, output: 0 } },
      'g/none': {},
    };
    expect(Object.entries(buildPrices({ openrouter: { models } }))).toEqual([
      ['a/plain', [[1, 4, 1, 1]]],
      ['b/cached', [[1, 4, 0.1, 1.25]]],
      [
        'c/bands',
        [
          [1, 4, 1, 1],
          [200, 2, 8, 0.2, 2],
          [400, 2, 8, 2, 2],
        ],
      ],
      ['d/x:free', [[0, 0, 0, 0]]],
      ['openrouter/free', [[0, 0, 0, 0]]],
    ]);
  });
});
