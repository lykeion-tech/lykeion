import { describe, expect, it } from 'vitest';
import {
  groupModels,
  listModels,
  loadModelCatalog,
  modelName,
  searchModels,
  type ModelCatalog,
} from './model-list';

const catalog: ModelCatalog = {
  date: '2026-12-29',
  providers: {
    openrouter: {
      'z-ai/glm-5.3': [1, 1048576, 0.45, 2],
      'openai/gpt-6.2-sol': [0, 1050000, 2, 10],
      'qwen/tiny': [1, 512, 0.075, 0.06],
      'nobody/unpriced': [0, 131072, 0, 0],
      'nobody/half': [0, 1000000, 0.04, 0],
      'nobody/other': [0, 0, 0, 3],
    },
  },
};
const model = (value: string, label: string, description?: string) => ({
  value,
  label,
  description,
});
const list = [
  model('', 'Default'),
  model('openrouter/z-ai/glm-5.3', 'OpenRouter/GLM-5.3'),
  model('openrouter/openai/gpt-6.2-sol', 'OpenRouter/GPT-6.2 Sol'),
  model('openrouter/~z-ai/glm-latest', 'OpenRouter/GLM Latest'),
  model('openrouter/qwen/tiny', 'OpenRouter/Tiny'),
  model('openrouter/nobody/unpriced', 'OpenRouter/Unpriced'),
  model('openrouter/nobody/half', 'OpenRouter/Half'),
  model('openrouter/nobody/other', 'OpenRouter/Other'),
];

describe('model lists', () => {
  it('shows what models.dev says, and nothing it does not', () => {
    const rows = listModels(list, catalog);
    expect(rows.map((m) => [m.name, m.detail, m.open])).toEqual([
      ['Default', '', false],
      ['GLM-5.3', '1M context · $0.45 / $2.00', true],
      ['GPT-6.2 Sol', '1.1M context · $2.00 / $10.00', false],
      ['GLM Latest', '', false],
      ['Tiny', '512 context · $0.075 / $0.06', true],
      ['Unpriced', '131K context', false],
      ['Half', '1M context · $0.04 input', false],
      ['Other', '$3.00 output', false],
    ]);
    expect(listModels(list).every((m) => !m.open && !m.detail)).toBe(true);
    // An id that is also a property of every object is not a known model.
    expect(listModels([model('openrouter/constructor', 'OpenRouter/X')], catalog)[0]!.detail).toBe(
      '',
    );
    expect(listModels([model('toString/x', 'Y/X')], catalog)[0]!.detail).toBe('');
  });

  it("keeps the CLI's own description, and names from other CLIs, as they are", () => {
    const [row] = listModels(
      [model('openrouter/z-ai/glm-5.3', 'OpenRouter/GLM-5.3', 'Fast')],
      catalog,
    );
    expect([row!.detail, row!.priced]).toEqual(['1M context · $0.45 / $2.00 · Fast', true]);
    expect(modelName(model('gpt-5.5', 'GPT/5.5'))).toBe('GPT/5.5');
    expect(modelName(model('a/b', 'Plain'))).toBe('Plain');
    expect(modelName(model('m', ''))).toBe('m');
  });

  it('groups by maker, with the provider where there are several', () => {
    const titles = (models: typeof list) =>
      groupModels(listModels(models)).map((g) => [g.title, g.rows.length]);
    expect(titles(list.slice(1))).toEqual([
      ['Z.ai', 2],
      ['OpenAI', 1],
      ['Qwen', 1],
      ['Nobody', 3],
    ]);
    expect(titles([list[1]!, model('groq/llama', 'Groq/Llama')])).toEqual([
      ['OpenRouter · Z.ai', 1],
      ['Groq', 1],
    ]);
  });

  it('finds every word typed, in the name, the maker or the id', () => {
    const find = (q: string) => searchModels(listModels(list), q).map((m) => m.name);
    expect(find('GLM 5.3')).toEqual(['GLM-5.3']);
    expect(find('z.ai')).toEqual(['GLM-5.3', 'GLM Latest']);
    expect(find('sol openai')).toEqual(['GPT-6.2 Sol']);
    expect(find('  ')).toHaveLength(list.length);
    expect(find('claude')).toEqual([]);
  });

  it('loads the shipped catalog', async () => {
    const shipped = await loadModelCatalog();
    expect(shipped!.providers.openrouter!['z-ai/glm-5.3']![0]).toBe(1);
  });
});
