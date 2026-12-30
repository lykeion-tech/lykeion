// @vitest-environment happy-dom
import { afterEach, beforeEach, expect, it } from 'vitest';
import { fitPopup } from './fit-popup';

const height = 480;
let anchor: HTMLElement;
let menu: HTMLElement;
beforeEach(() => {
  Object.assign(window, { innerWidth: 1280, innerHeight: height });
  document.body.innerHTML = '<div><div class="composer-menu"></div></div>';
  anchor = document.body.firstElementChild as HTMLElement;
  menu = anchor.firstElementChild as HTMLElement;
});
afterEach(() => (document.body.innerHTML = ''));

function fitAt(top: number, position: string) {
  menu.style.position = position;
  anchor.getBoundingClientRect = () => new DOMRect(900, top, 120, 28);
  fitPopup(anchor);
  return menu.style;
}

it('keeps a fixed menu in the window wherever its button scrolls to', () => {
  for (const top of [-198, -20, 10, 200, 400, 470, 900]) {
    const style = fitAt(top, 'fixed');
    const edge = parseFloat(style.top === 'auto' ? style.bottom : style.top);
    expect(edge, `at ${top}`).toBeGreaterThanOrEqual(8);
    expect(edge + parseFloat(style.maxHeight), `at ${top}`).toBeLessThanOrEqual(height - 8);
    expect(parseFloat(style.maxHeight), `at ${top}`).toBeGreaterThan(180);
  }
});

it('leaves a menu that is no longer fixed to its own place', () => {
  fitAt(100, 'fixed');
  const style = fitAt(100, 'absolute');
  expect([style.top, style.bottom]).toEqual(['', '']);
});
