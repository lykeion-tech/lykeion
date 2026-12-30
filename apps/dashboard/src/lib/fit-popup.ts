// Keeps the menu open under a pill inside the window and the row of its form.
// A fixed menu, which a scrolling pane can't cut off, is placed in the window
// instead, above the pill where there is little room below.
export function fitPopup(anchor: HTMLElement) {
  const popup = anchor.querySelector<HTMLElement>('.composer-menu, .composer-calendar');
  if (!popup) return;
  const bounds = anchor.getBoundingClientRect();
  popup.style.boxSizing = 'border-box';
  const fixed = getComputedStyle(popup).position === 'fixed';
  // The pill may be scrolled out of the window, with its fixed menu still open.
  const seen = (y: number) => (fixed ? Math.min(Math.max(y, 2), window.innerHeight - 2) : y);
  const below = Math.max(0, window.innerHeight - seen(bounds.bottom) - 14);
  const above = seen(bounds.top) - 14;
  const up = fixed && below < 280 && above > below;
  popup.style.maxHeight = `${up ? above : below}px`;
  popup.style.top = !fixed ? '' : up ? 'auto' : `${seen(bounds.bottom) + 6}px`;
  popup.style.bottom = !fixed ? '' : up ? `${window.innerHeight - seen(bounds.top) + 6}px` : 'auto';
  popup.style.maxWidth = `${Math.max(0, window.innerWidth - 16)}px`;
  popup.style.overflowY = 'auto';
  popup.style.left = '0px';
  const row = anchor.closest('.property-line')?.getBoundingClientRect();
  const edge = Math.min(window.innerWidth - 8, row?.right ?? Infinity);
  const left = Math.min(bounds.left, edge - popup.getBoundingClientRect().width);
  popup.style.left = `${Math.max(8, left) - (fixed ? 0 : bounds.left)}px`;
}

export async function fitPropertyMenu(event: MouseEvent) {
  const anchor = (event.target as HTMLElement).closest<HTMLElement>('.property-anchor');
  if (!anchor) return;
  await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
  fitPopup(anchor);
}
