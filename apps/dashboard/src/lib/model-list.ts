import type { RuntimeModel } from '../api/types';

/** Whether to offer the OpenRouter key beside a CLI's models. OpenCode alone is
 * given the key; a server too old to keep one says nothing of it. */
export const offersOpenRouterKey = (
  cli: string,
  keySaved: boolean | undefined,
  models: readonly { value: string }[],
) =>
  cli === 'opencode' &&
  keySaved === false &&
  !models.some((model) => model.value.startsWith('openrouter/'));

/** A list longer than this gets a search field; a shorter one is a plain menu. */
export const LONG_MODEL_LIST = 12;

type Facts = [open: number, context: number, input: number, output: number];
export type ModelCatalog = { date: string; providers: Record<string, Record<string, Facts>> };

let loading: Promise<ModelCatalog | undefined> | undefined;
/** What models.dev says about the models, loaded the first time a long list opens. Without it, rows show names only. */
export function loadModelCatalog(): Promise<ModelCatalog | undefined> {
  return (loading ??= import('../../../../packages/model-catalog/catalog.json').then(
    (module) => module.default as unknown as ModelCatalog,
    () => {
      loading = undefined; // offline, or a new version was deployed: the next opening tries again
      return undefined;
    },
  ));
}

const MAKERS: Record<string, string> = {
  'meta-llama': 'Meta Llama',
  'x-ai': 'xAI',
  'z-ai': 'Z.ai',
  ai21: 'AI21',
  bytedance: 'ByteDance',
  'bytedance-seed': 'ByteDance Seed',
  deepseek: 'DeepSeek',
  google: 'Google',
  'ibm-granite': 'IBM Granite',
  minimax: 'MiniMax',
  mistralai: 'Mistral',
  moonshotai: 'Moonshot AI',
  nousresearch: 'Nous Research',
  nvidia: 'NVIDIA',
  openai: 'OpenAI',
  openrouter: 'OpenRouter',
};
const makerName = (id: string) =>
  MAKERS[id] ??
  id
    .split('-')
    .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
    .join(' ');

/**
 * OpenCode names a model "Provider/Model" and gives it the value "provider/model" or, through a router,
 * "provider/maker/model". Any other CLI's label is the model's name as it stands.
 */
function parts({ value, label }: RuntimeModel) {
  const slash = label.indexOf('/');
  const ids = value.split('/');
  if (slash < 1 || ids.length < 2) return { name: label || value, provider: '', maker: '' };
  return {
    name: label.slice(slash + 1),
    provider: label.slice(0, slash),
    maker: ids.length > 2 ? makerName(ids[1]!.replace(/^~/, '')) : '',
  };
}
export const modelName = (model: RuntimeModel) => parts(model).name;

const contextSize = (tokens: number) =>
  tokens >= 999_500
    ? `${Number((tokens / 1e6).toFixed(1))}M`
    : tokens >= 1000
      ? `${Math.round(tokens / 1000)}K`
      : String(tokens);
// Two decimals, or three where a price under ten cents needs them.
const price = (usd: number) => `$${usd < 0.1 ? usd.toFixed(3).replace(/0$/, '') : usd.toFixed(2)}`;
// A side the catalog does not know is left out, never shown as free.
const prices = (input: number, output: number) =>
  input && output
    ? `${price(input)} / ${price(output)}`
    : input
      ? `${price(input)} input`
      : output
        ? `${price(output)} output`
        : '';

export interface ListedModel {
  value: string;
  name: string;
  detail: string;
  open: boolean;
  priced: boolean;
  disabled: boolean;
  group: string;
  search: string;
}
export function listModels(
  models: readonly (RuntimeModel & { disabled?: boolean })[],
  catalog?: ModelCatalog,
): ListedModel[] {
  const split = models.map(parts);
  const providers = new Set(split.map((p) => p.provider).filter(Boolean));
  return models.map((model, i) => {
    const { name, provider, maker } = split[i]!;
    const slash = model.value.indexOf('/');
    const known = catalog?.providers[model.value.slice(0, slash)];
    const id = model.value.slice(slash + 1);
    const [open, context, input, output] =
      known && Object.hasOwn(known, id) ? known[id]! : [0, 0, 0, 0];
    const facts = [
      context ? `${contextSize(context)} context` : '',
      prices(input, output),
      model.description ?? '',
    ].filter(Boolean);
    return {
      value: model.value,
      name,
      detail: facts.join(' · '),
      open: !!open,
      priced: input > 0 || output > 0,
      disabled: !!model.disabled,
      // The provider is worth naming only where there are several.
      group: maker && providers.size > 1 ? `${provider} · ${maker}` : maker || provider,
      search: `${name} ${provider} ${maker} ${model.value}`.toLowerCase(),
    };
  });
}

/** The models that hold every word typed, whatever their order. */
export function searchModels(models: readonly ListedModel[], query: string): ListedModel[] {
  const words = query
    .toLowerCase()
    .split(/[\s-]+/)
    .filter(Boolean);
  return models.filter((model) => words.every((word) => model.search.includes(word)));
}

/** Consecutive rows under one heading each; a group's models stay together wherever the CLI listed them. */
export function groupModels(models: readonly ListedModel[]) {
  const groups = new Map<string, ListedModel[]>();
  for (const model of models) {
    const group = groups.get(model.group);
    if (group) group.push(model);
    else groups.set(model.group, [model]);
  }
  return [...groups].map(([title, rows]) => ({ title, rows }));
}
