// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createApp, h, nextTick, reactive, ref, type App } from 'vue';
import {
  button,
  fill,
  field,
  hasButton,
  key,
  one,
  page,
  press,
  settle,
} from '../../../../../../tests/lab';
import ModelBrowser from './ModelBrowser.vue';
import ModelSwitcher from './ModelSwitcher.vue';

const catalog = vi.hoisted(() => ({ lost: false, arrives: Promise.resolve() }));
vi.mock('../../../lib/model-list', async (original) => {
  const real = await original<typeof import('../../../lib/model-list')>();
  return {
    ...real,
    loadModelCatalog: async () => {
      await catalog.arrives;
      return catalog.lost ? undefined : real.loadModelCatalog();
    },
  };
});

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
  catalog.lost = false;
  catalog.arrives = Promise.resolve();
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
      expect(page()).toMatch(
        /GLM-5\.3\s*1M context · \$\d+\.\d{2,} \/ \$\d+\.\d{2,}\s*Open-weight/,
      ),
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

  it('keeps its place when the same models are read again', async () => {
    const props = reactive({ models });
    await open(props);
    const active = () => search().getAttribute('aria-activedescendant');
    await key(search(), 'ArrowDown');
    await key(search(), 'ArrowDown');
    const before = active();
    expect(before).toBeTruthy();
    props.models = models.map((m) => ({ ...m }));
    await settle();
    expect(active()).toBe(before);
    props.models = models.slice(0, -1);
    await settle();
    expect(active()).toBeNull();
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

describe('a model list that starts on open-weight models', () => {
  async function browse(props: Record<string, unknown> = {}) {
    app = createApp({
      render: () => h(ModelBrowser, { models, modelValue: '', openFirst: true, ...props }),
    });
    app.mount(document.body.appendChild(document.createElement('div')));
    await settle();
  }
  const pressed = (name: string) => button(name).getAttribute('aria-pressed');

  it('lists them and the default, and can show the rest', async () => {
    await browse();
    await vi.waitFor(() => expect(options()).toEqual(['Default', 'GLM-5.3']));
    expect(pressed('Open-weight')).toBe('true');
    await press('All');
    expect(options()).toHaveLength(models.length);
    expect(pressed('All')).toBe('true');
  });

  it('lists every model where none is known to be open-weight', async () => {
    await browse({ models: [models[0], models[2], ...fillers] });
    // The catalog is in: it knows the price of one of them.
    await vi.waitFor(() => expect(page()).toContain('List prices per million tokens'));
    expect(options()).toHaveLength(models.length - 1);
    expect(hasButton('Open-weight')).toBe(false);
  });

  it('lists every model when the catalog cannot load', async () => {
    catalog.lost = true;
    await browse();
    expect(options()).toHaveLength(models.length);
    expect(hasButton('Open-weight')).toBe(false);
  });

  it('starts its highlight again when the catalog shortens the list', async () => {
    let arrive = () => {};
    catalog.arrives = new Promise<void>((resolve) => (arrive = resolve));
    let picked = '';
    await browse({ onChoose: (value: string) => (picked = value) });
    for (let i = 0; i < 10; i++) await key(search(), 'ArrowDown');
    expect(search().getAttribute('aria-activedescendant')).toBeTruthy();
    arrive();
    await vi.waitFor(() => expect(options()).toEqual(['Default', 'GLM-5.3']));
    expect(search().getAttribute('aria-activedescendant')).toBeNull();
    await key(search(), 'ArrowDown');
    await key(search(), 'ArrowDown');
    await key(search(), 'Enter');
    expect(picked).toBe('openrouter/z-ai/glm-5.3');
  });

  it('starts on All when the chosen model is not open-weight', async () => {
    await browse({ modelValue: 'openrouter/anthropic/claude-opus-5.6' });
    await vi.waitFor(() => expect(pressed('All')).toBe('true'));
    expect(options()).toHaveLength(models.length);
    expect(one('[role="option"][aria-selected="true"]').textContent).toContain('Claude Opus 5.6');
    await press('Open-weight');
    expect(options()).toEqual(['Default', 'GLM-5.3']);
  });
});
