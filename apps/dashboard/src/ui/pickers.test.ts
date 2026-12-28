// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest';
import { defineComponent, h, ref } from 'vue';
import { allOf, closeLab, key, one, press, settle, show } from '../../../../tests/lab';
import SelectPicker from './SelectPicker.vue';
import CompactSelect from './CompactSelect.vue';
import TimeZonePicker from './TimeZonePicker.vue';

afterEach(closeLab);
const colour = ref('red');
const Colours = defineComponent({
  setup: () => () =>
    h(SelectPicker, null, () =>
      h(
        'select',
        {
          'aria-label': 'Colour',
          value: colour.value,
          onChange: (e: Event) => (colour.value = (e.target as HTMLSelectElement).value),
        },
        [
          h('option', { value: 'red' }, 'Red'),
          h('option', { value: 'grey', disabled: true }, 'Grey'),
          h('optgroup', { label: 'Cool' }, [
            h('option', { value: 'blue' }, 'Blue'),
            h('option', { value: 'green' }, 'Green'),
          ]),
        ],
      ),
    ),
});
const trigger = () => one('button', 'Colour');
const active = () => {
  const id =
    trigger().getAttribute('aria-activedescendant') ??
    document.querySelector('[aria-activedescendant]')?.getAttribute('aria-activedescendant');
  return id ? document.getElementById(id)?.textContent?.trim() : undefined;
};

it('works a styled select from the keyboard, skipping what cannot be chosen', async () => {
  colour.value = 'red';
  await show(Colours);
  await key(trigger(), 'ArrowDown');
  expect(allOf('[role="option"]').map((o) => o.textContent!.trim())).toEqual([
    'Red',
    'Grey',
    'Blue',
    'Green',
  ]);
  expect(active()).toBe('Red');
  await key(trigger(), 'ArrowDown');
  expect(active()).toBe('Blue');
  await key(trigger(), 'End');
  expect(active()).toBe('Green');
  await key(trigger(), 'ArrowDown');
  expect(active()).toBe('Red');
  await key(trigger(), 'g');
  expect(active()).toBe('Green');
  await key(trigger(), 'Enter');
  expect(colour.value).toBe('green');
  expect(allOf('[role="option"]')).toHaveLength(0);
  expect(document.activeElement).toBe(trigger());
});

it('closes a styled select on Escape or a press elsewhere without choosing', async () => {
  colour.value = 'red';
  await show(Colours);
  await press(trigger());
  await key(trigger(), 'Escape');
  expect(allOf('[role="option"]')).toHaveLength(0);
  await press(trigger());
  window.dispatchEvent(new Event('resize'));
  document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }));
  await settle();
  expect(allOf('[role="option"]')).toHaveLength(0);
  expect(colour.value).toBe('red');
});

it('follows its select when the choices change underneath', async () => {
  const names = ref(['One', 'Two']);
  await show(
    defineComponent({
      setup: () => () =>
        h(SelectPicker, null, () =>
          h(
            'select',
            { 'aria-label': 'Colour' },
            names.value.map((n) => h('option', { value: n }, n)),
          ),
        ),
    }),
  );
  names.value = ['Three'];
  await settle();
  await press(trigger());
  expect(allOf('[role="option"]').map((o) => o.textContent!.trim())).toEqual(['Three']);
});

it('chooses from a compact select by typing', async () => {
  const update = vi.fn();
  await show(CompactSelect, {
    modelValue: 'a',
    label: 'Stage',
    'onUpdate:modelValue': update,
    options: [
      { value: 'a', label: 'Grounding' },
      { value: 'b', label: 'Hypotheses', disabled: true },
      { value: 'c', label: 'Validation' },
    ],
  });
  const box = one('[role="combobox"]', 'Stage');
  await key(box, 'Enter');
  expect(document.activeElement?.textContent).toContain('Grounding');
  await key(document.activeElement as HTMLElement, 'ArrowDown');
  expect(document.activeElement?.textContent).toContain('Validation');
  await key(document.activeElement as HTMLElement, 'Home');
  await key(document.activeElement as HTMLElement, 'v');
  (document.activeElement as HTMLElement).click();
  await settle();
  expect(update).toHaveBeenCalledWith('c');
  expect(document.activeElement).toBe(box);
  await press(box);
  await key(document.activeElement as HTMLElement, 'Escape');
  expect(allOf('[role="listbox"]')).toHaveLength(0);
});

it("keeps to the browser's time zone until another is chosen", async () => {
  const zone = vi.fn(),
    automatic = vi.fn();
  await show(TimeZonePicker, {
    modelValue: 'Mars/Base',
    automatic: true,
    'onUpdate:modelValue': zone,
    'onUpdate:automatic': automatic,
  });
  expect(zone).toHaveBeenCalledWith(Intl.DateTimeFormat().resolvedOptions().timeZone);
  await key(one('button', 'Time zone'), 'ArrowDown');
  await press(one('[role="option"]', /America\/New.York/));
  expect(automatic).toHaveBeenLastCalledWith(false);
  expect(zone).toHaveBeenLastCalledWith('America/New_York');
});
