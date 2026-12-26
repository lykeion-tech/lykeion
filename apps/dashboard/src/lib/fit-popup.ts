// Keeps the menu open under a pill inside the window.
export function fitPopup(anchor: HTMLElement) {
  const popup = anchor.querySelector<HTMLElement>('.composer-menu, .composer-calendar');
  if (!popup) return;
  const bounds = anchor.getBoundingClientRect();
  popup.style.boxSizing = 'border-box';
  popup.style.maxHeight = `${Math.max(0, window.innerHeight - bounds.bottom - 14)}px`;
  popup.style.maxWidth = `${Math.max(0, window.innerWidth - 16)}px`;
  popup.style.overflowY = 'auto';
  popup.style.left = '0px';
  const right = popup.getBoundingClientRect().right;
  if (right > window.innerWidth - 8) popup.style.left = `${window.innerWidth - 8 - right}px`;
}

export async function fitPropertyMenu(event: MouseEvent) {
  const anchor = (event.target as HTMLElement).closest<HTMLElement>('.property-anchor');
  if (!anchor) return;
  await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
  fitPopup(anchor);
}
