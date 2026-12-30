// Builds packages/model-catalog/catalog.json, the open-weight flag, context size and list price the model
// picker shows, from models.dev (MIT), and server/internal/pricing/openrouter.gen.json, the prices the server
// charges for OpenRouter's models when a CLI reports no cost.
//   node scripts/sync-model-catalog.mjs                     download https://models.dev/api.json
//   node scripts/sync-model-catalog.mjs <api.json> <date>   read a copy published on that date (YYYY-MM-DD)
import { readFile, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SOURCE = 'https://models.dev/api.json';
// Providers a person can connect in OpenCode that serve many models, open-weight ones above all.
export const PROVIDERS = [
  'openrouter',
  'opencode',
  'amazon-bedrock',
  'deepinfra',
  'fireworks-ai',
  'github-copilot',
  'groq',
  'huggingface',
  'ollama-cloud',
  'togetherai',
];
// Sold by subscription: a list price per token is not what a person pays.
const SUBSCRIPTION = new Set(['github-copilot', 'ollama-cloud']);

/** Each model as [open-weight 0 or 1, context tokens, dollars per million input tokens, and output]; 0 is unknown. */
export function buildCatalog(api, date) {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(date)) throw new Error('date must be YYYY-MM-DD');
  const providers = {};
  for (const key of PROVIDERS) {
    const models = api[key]?.models;
    if (!models || !Object.keys(models).length)
      throw new Error(`models.dev has no models for ${key}`);
    providers[key] = Object.fromEntries(
      Object.keys(models)
        .sort()
        .map((id) => {
          const { open_weights, limit, cost } = models[id];
          const price = SUBSCRIPTION.has(key) ? undefined : cost;
          return [
            id,
            [open_weights ? 1 : 0, limit?.context || 0, price?.input || 0, price?.output || 0],
          ];
        }),
    );
  }
  return { date, providers };
}

/**
 * OpenRouter's prices in dollars per million tokens: [input, output, cache read, cache write], then for each
 * long-prompt band [prompt tokens above which it applies, the same four]. A model without both an input and an
 * output price is left out, unless its name says it is free; an unknown cache price is the input price.
 */
export function buildPrices(api) {
  const four = ({ input, output, cache_read, cache_write }) => [
    input,
    output,
    cache_read || input,
    cache_write || input,
  ];
  const known = (price) => price?.input > 0 && price.output > 0;
  const prices = {};
  for (const id of Object.keys(api.openrouter.models).sort()) {
    const { cost } = api.openrouter.models[id];
    if (id.endsWith(':free') || id === 'openrouter/free') prices[id] = [[0, 0, 0, 0]];
    else if (known(cost)) {
      const bands = (cost.tiers ?? []).filter((t) => t.tier?.type === 'context' && known(t));
      bands.sort((a, b) => a.tier.size - b.tier.size);
      prices[id] = [four(cost), ...bands.map((t) => [t.tier.size, ...four(t)])];
    }
  }
  return prices;
}

export function printPrices(prices) {
  const rows = Object.entries(prices).map(
    ([id, bands]) => `  ${JSON.stringify(id)}: ${JSON.stringify(bands)}`,
  );
  return `{\n${rows.join(',\n')}\n}\n`;
}

/** One model a line, so a sync's diff can be read. */
export function printCatalog({ date, providers }) {
  const blocks = Object.entries(providers).map(([key, models]) => {
    const rows = Object.entries(models).map(
      ([id, facts]) => `      ${JSON.stringify(id)}: ${JSON.stringify(facts)}`,
    );
    return `    ${JSON.stringify(key)}: {\n${rows.join(',\n')}\n    }`;
  });
  return `{\n  "date": ${JSON.stringify(date)},\n  "providers": {\n${blocks.join(',\n')}\n  }\n}\n`;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const [file, date] = process.argv.slice(2);
  let api;
  if (file) api = JSON.parse(await readFile(file, 'utf8'));
  else {
    const response = await fetch(SOURCE);
    if (!response.ok) throw new Error(`${SOURCE} answered ${response.status}`);
    api = await response.json();
  }
  const catalog = buildCatalog(api, file ? (date ?? '') : new Date().toISOString().slice(0, 10));
  const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
  await writeFile(path.join(root, 'packages/model-catalog/catalog.json'), printCatalog(catalog));
  await writeFile(
    path.join(root, 'server/internal/pricing/openrouter.gen.json'),
    printPrices(buildPrices(api)),
  );
}
