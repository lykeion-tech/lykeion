import { afterEach, expect, it, vi } from 'vitest';
import { h, nextTick } from 'vue';
import { all, createTreeApp, node, textOf } from '../../../../../../tests/daemon-tree';
import ModelSwitcher from './ModelSwitcher.vue';

afterEach(() => vi.unstubAllGlobals());

async function pill(label: string) {
  vi.stubGlobal('document', { addEventListener() {}, removeEventListener() {} });
  const app = createTreeApp({
    render: () => h(ModelSwitcher, { cli: 'hermes', models: [{ value: 'm', label }], modelValue: 'm' }),
  });
  const root = node('root');
  app.mount(root);
  await nextTick();
  const name = all(root).find((n) => n.props.class === 'cli-pill-name')!;
  app.unmount();
  return textOf(name);
}

it('shows only the model name in the pill', async () => {
  expect(await pill('OpenRouter · anthropic/claude-fable-5.2')).toBe('claude-fable-5.2');
  expect(await pill('gpt-5.5 (high)')).toBe('gpt-5.5 (high)');
});
