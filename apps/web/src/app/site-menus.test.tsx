// @vitest-environment happy-dom
import { act, type ReactNode } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import DownloadMenu from './download-menu';
import SiteHeader from './site-header';

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let root: Root;
const show = (what: ReactNode) => act(async () => root.render(what));
const get = <T extends HTMLElement>(selector: string) => document.querySelector<T>(selector)!;
const key = (target: Element, name: string) =>
  act(async () => {
    target.dispatchEvent(
      new KeyboardEvent('keydown', { key: name, bubbles: true, cancelable: true }),
    );
  });
const click = (target: Element, detail = 0) =>
  act(async () => {
    target.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, detail }));
  });
beforeEach(() => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => new Response('[]', { status: 500 })),
  );
  document.body.innerHTML = '<div id="root"></div><button id="elsewhere">x</button>';
  root = createRoot(get('#root'));
});
afterEach(async () => {
  await act(async () => root.unmount());
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

it('chooses a download from the keyboard and returns focus on Escape', async () => {
  await show(<DownloadMenu />);
  const trigger = get('.download-menu-trigger');
  trigger.focus();
  await key(trigger, 'ArrowUp');
  const items = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')];
  expect(document.activeElement).toBe(items.at(-1));
  await key(document.activeElement!, 'ArrowDown');
  expect(document.activeElement).toBe(items[0]);
  await key(document.activeElement!, 'End');
  await key(document.activeElement!, 'ArrowUp');
  expect(document.activeElement).toBe(items.at(-2));
  await key(document.activeElement!, 'Escape');
  expect(get('[role="menu"]')).toBeNull();
  expect(document.activeElement).toBe(trigger);
});

it('sends people to the download page until it knows the release, and closes on a press elsewhere', async () => {
  await show(<DownloadMenu />);
  await key(get('.download-menu-trigger'), 'ArrowDown');
  expect(
    [...document.querySelectorAll('a[role="menuitem"]')].map((a) => a.getAttribute('href')),
  ).toEqual(Array(4).fill('/download/'));
  await act(async () => {
    get('#elsewhere').dispatchEvent(new Event('pointerdown', { bubbles: true }));
  });
  expect(get('[role="menu"]')).toBeNull();
});

it('opens one navigation panel at a time and keeps closed ones out of reach', async () => {
  await show(<SiteHeader starCount={1234} />);
  const trigger = get('[aria-controls="site-nav-guides"]');
  const panel = get('#site-nav-guides');
  expect(panel.hasAttribute('inert')).toBe(true);
  await click(trigger);
  expect(trigger.getAttribute('aria-expanded')).toBe('true');
  expect(panel.hasAttribute('inert')).toBe(false);
  panel.querySelector('a')!.focus();
  await key(document.activeElement!, 'Escape');
  expect(trigger.getAttribute('aria-expanded')).toBe('false');
  expect(document.activeElement).toBe(trigger);
  await click(trigger);
  await act(async () => get('[aria-controls="site-nav-compare"]').focus());
  expect(trigger.getAttribute('aria-expanded')).toBe('false');
});

it('opens on hover only after a pause, and only for a mouse', async () => {
  vi.useFakeTimers();
  await show(<SiteHeader starCount={null} />);
  const item = get('.site-nav-item');
  const hover = (pointerType: string) =>
    act(async () => {
      item.dispatchEvent(new PointerEvent('pointerover', { bubbles: true, pointerType }));
    });
  const open = () => item.dataset.open === 'true';
  await hover('touch');
  await act(async () => {
    vi.advanceTimersByTime(500);
  });
  expect(open()).toBe(false);
  await act(async () => {
    item.dispatchEvent(new PointerEvent('pointerout', { bubbles: true, pointerType: 'mouse' }));
  });
  await hover('mouse');
  await act(async () => {
    vi.advanceTimersByTime(50);
  });
  expect(open()).toBe(false);
  await act(async () => {
    vi.advanceTimersByTime(50);
  });
  expect(open()).toBe(true);
  expect(get('.nav-star').getAttribute('aria-label')).toBe('Star Lykeion on GitHub');
});
