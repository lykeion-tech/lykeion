// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createApp, h, nextTick, ref, type App } from 'vue';
import {
  button,
  fill,
  field,
  hasButton,
  key,
  page,
  press,
  settle,
} from '../../../../../../tests/lab';
import ModelSwitcher from './ModelSwitcher.vue';

const fillers = Array.from({ length: 12 }, (_, i) => ({
  value: `openrouter/acme/model-${i}`,
  label: `OpenRouter/Acme ${i}`,
}));
const models = [
  { value: '', label: 'Default' },
  { value: 'openrouter/z-ai/glm-5.3', label: 'OpenRouter/GLM-5.3' },
  { value: 'openrouter/anthropic/claude-opus-5.6', label: 'OpenRouter/Claude Opus 5.6' },
  ...fillers,
];

let app: App | undefined;
const chosen = ref('');
let submitted = 0;
async function open(props: Record<string, unknown> = {}) {
  chosen.value = '';
  submitted = 0;
  const host = document.body.appendChild(document.createElement('form'));
  host.addEventListener('submit', (e) => {
    e.preventDefault();
    submitted++;
  });
  app = createApp({
    render: () =>
      h(ModelSwitcher, {
        models,
        modelValue: chosen.value,
        'onUpdate:modelValue': (value: string) => (chosen.value = value),
        ...props,
      }),
  });
  app.mount(host);
  await press(document.querySelector<HTMLButtonElement>('.cli-pill')!);
  await settle();
}
afterEach(() => {
  app?.unmount();
  document.body.innerHTML = '';
});
const options = () =>
  [...document.querySelectorAll('[role="option"] .model-browser-name')].map((n) => n.textContent);
const search = () => field('Search models');

describe('a long model list', () => {
  it('opens on its search field and shows what each model is', async () => {
    await open();
    expect(document.activeElement).toBe(search());
    expect(options()).toHaveLength(models.length);
    expect(page()).toContain('14 models');
    // The catalog loads after the list opens.
    await vi.waitFor(() =>
      expect(page()).toMatch(/GLM-5\.3\s*1M context · \$\d+\.\d\d \/ \$\d+\.\d\d\s*Open-weight/),
    );
    expect(page()).toContain('List prices per million tokens');
  });

  it('chooses with the keyboard without submitting the form around it', async () => {
    await open();
    await key(search(), 'Enter');
    expect(submitted).toBe(0);
    await fill(search(), 'claude');
    expect(options()).toEqual(['Claude Opus 5.6']);
    await key(search(), 'Enter');
    expect(chosen.value).toBe('openrouter/anthropic/claude-opus-5.6');
    expect(document.querySelector('.model-browser')).toBeNull();
    expect(document.activeElement).toBe(button('Model: OpenRouter/Claude Opus 5.6'));
    expect(button('Model: OpenRouter/Claude Opus 5.6').textContent).toBe('Claude Opus 5.6');
    expect(submitted).toBe(0);
  });

  it('moves with the arrows and stops at both ends', async () => {
    await open();
    const active = () =>
      document.getElementById(search().getAttribute('aria-activedescendant') ?? '')?.textContent;
    expect(active()).toBeUndefined();
    await key(search(), 'ArrowDown');
    await key(search(), 'ArrowDown');
    expect(active()).toContain('GLM-5.3');
    await key(search(), 'ArrowUp');
    await key(search(), 'ArrowUp');
    expect(active()).toContain('Default');
    await key(search(), 'a');
    expect(active()).toContain('Default');
  });

  it('filters to open-weight models, and offers the way back when none match', async () => {
    await open();
    await press('Open-weight');
    expect(options()).toEqual(['Default', 'GLM-5.3']);
    expect(page()).toContain('1 model');
    await fill(search(), 'claude');
    expect(page()).toContain('No open-weight model matches');
    await press('Show 1 in All');
    expect(options()).toEqual(['Claude Opus 5.6']);
    await fill(search(), 'nothing');
    expect(page()).toContain('No model matches “nothing”');
    await press('Clear search');
    expect(options()).toHaveLength(models.length);
  });

  it('skips a model that is not available', async () => {
    await open({ models: [models[0], { ...models[1], disabled: true }, ...models.slice(2)] });
    await key(search(), 'ArrowDown');
    await key(search(), 'ArrowDown');
    await key(search(), 'Enter');
    expect(chosen.value).toBe('openrouter/anthropic/claude-opus-5.6');
  });

  it('offers no open-weight filter where nothing is known to be', async () => {
    await open({ models: fillers.concat({ value: 'x', label: 'X' }) });
    expect(hasButton('Open-weight')).toBe(false);
    expect(page()).not.toContain('List prices');
  });

  it('shows the list under the CLIs, and closes on Escape', async () => {
    await open({ cli: 'opencode', clis: ['claude', 'opencode'] });
    button('Claude Code');
    await key(search(), 'Escape');
    await nextTick();
    expect(document.querySelector('.cli-menu')).toBeNull();
  });

  it('names the default when the record holds no value', async () => {
    await open({ models: models.slice(0, 3), modelValue: undefined });
    expect(document.querySelector('.cli-pill')!.textContent).toContain('Default');
  });

  it('leaves a short list, and lists of other things, as plain menus', async () => {
    await open({ models: models.slice(0, 3) });
    expect(document.querySelector('.model-browser')).toBeNull();
    app!.unmount();
    await open({ label: 'Project' });
    expect(document.querySelector('.model-browser')).toBeNull();
  });
});
